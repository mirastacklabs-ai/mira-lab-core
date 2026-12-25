// SPDX-License-Identifier: Apache-2.0

package labspec

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/allowlist"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/semver"
)

// CourseFile is the manifest at the root of a course.
const CourseFile = "course.yaml"

// CourseManifest is course.yaml; unknown keys are ignored. The fields from Teacher on are optional and validated only
// when present: absent, a course behaves as on v0.2.0.
type CourseManifest struct {
	ID      string `yaml:"id"`
	Title   string `yaml:"title"`
	Version string `yaml:"version"`
	// Core is a constraint on the mira-lab-core version ("" = any).
	Core string `yaml:"core"`
	// Requires is advisory and only shown.
	Requires []string `yaml:"requires"`
	// Teacher is the path of the course's tutor text ("" = none).
	Teacher string `yaml:"teacher"`
	// ShowAllowlist are the tutor's `show` patterns (package allowlist); nil = core built-ins only.
	ShowAllowlist []string `yaml:"show_allowlist"`
	// VM are the needs of the lab VM (nil = none).
	VM *VMNeeds `yaml:"vm"`
	// Telemetry selects exporters and dashboards (nil = the telemetry of v0.2.0).
	Telemetry *CourseTelemetry `yaml:"telemetry"`
}

// VMNeeds is what a course needs of the lab VM.
type VMNeeds struct {
	Profile   string   `yaml:"profile"`
	MemoryGiB int      `yaml:"memory_gib"` // 0 = the profile's
	SwapGiB   int      `yaml:"swap_gib"`
	Modules   []string `yaml:"modules"` // kernel modules to load
}

// CourseTelemetry is the telemetry of a course.
type CourseTelemetry struct {
	Exporters  []string `yaml:"exporters"`
	Dashboards string   `yaml:"dashboards"` // directory of Grafana dashboard *.json files ("" = none)
}

// VMProfiles are the VM profiles core ships.
var VMProfiles = []string{"default"}

// exporters are the values of telemetry.exporters.
var exporters = []string{"host", "swd"}

// Exporters returns the course's exporters, nil for the legacy telemetry.
func (m *CourseManifest) Exporters() []string {
	if m.Telemetry == nil {
		return nil
	}
	return m.Telemetry.Exporters
}

// FieldError wraps the problems of the optional fields. A course for a newer core may hold values this one does not
// know, so the core: constraint is checked before such an error is reported.
type FieldError struct{ Err error }

func (e *FieldError) Error() string { return e.Err.Error() }

// Unwrap returns the problems.
func (e *FieldError) Unwrap() error { return e.Err }

var courseID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,14}[a-z0-9]$`)

// ValidCourseID reports whether id can name a course (it becomes a directory and part of container names).
func ValidCourseID(id string) error {
	if !courseID.MatchString(id) {
		return fmt.Errorf("invalid course id %q (2-16 characters: a-z, 0-9 and '-', starting with a letter, not ending in '-')", id)
	}
	return nil
}

// LoadCourseManifest reads and validates course.yaml, and the files it names, from the root of fsys. When only the
// optional fields are at fault it returns the manifest together with a *FieldError.
func LoadCourseManifest(fsys fs.FS) (*CourseManifest, error) {
	m, err := parseCourseManifest(fsys)
	if err != nil {
		err = fmt.Errorf("%s: %w", CourseFile, err)
	}
	return m, err
}

func parseCourseManifest(fsys fs.FS) (*CourseManifest, error) {
	data, err := fs.ReadFile(fsys, CourseFile)
	if err != nil {
		return nil, err
	}
	m := &CourseManifest{}
	decodeErr := yaml.Unmarshal(data, m)
	if decodeErr != nil {
		// Is it one of the optional fields? Then the fields of v0.2.0 still decode alone.
		var c1 struct {
			ID, Title, Version, Core string
			Requires                 []string
		}
		if err := yaml.Unmarshal(data, &c1); err != nil {
			return nil, err
		}
		m = &CourseManifest{ID: c1.ID, Title: c1.Title, Version: c1.Version, Core: c1.Core, Requires: c1.Requires}
	}
	var errs []error
	if err := ValidCourseID(m.ID); err != nil {
		errs = append(errs, fmt.Errorf("id: %w", err))
	}
	if m.Title == "" {
		errs = append(errs, errors.New("title is required"))
	}
	if _, err := semver.Parse(m.Version); err != nil {
		errs = append(errs, fmt.Errorf("version: %w", err))
	}
	if _, err := semver.ParseConstraint(m.Core); err != nil {
		errs = append(errs, fmt.Errorf("core: %w", err))
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	if decodeErr == nil {
		decodeErr = m.validateOptional(fsys)
	}
	if decodeErr != nil {
		return m, &FieldError{decodeErr}
	}
	return m, nil
}

const (
	maxTeacherBytes   = 64 << 10
	maxDashboards     = 64
	maxDashboardBytes = 1 << 20
	minMemoryGiB      = 2
	maxMemoryGiB      = 64
	maxSwapGiB        = 16
)

var moduleName = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// validateOptional checks the fields that are present and cleans their paths.
func (m *CourseManifest) validateOptional(fsys fs.FS) error {
	var errs []error
	if m.Teacher != "" {
		p, err := checkTeacher(fsys, m.Teacher)
		if err != nil {
			errs = append(errs, fmt.Errorf("teacher: %w", err))
		}
		m.Teacher = p
	}
	if _, err := allowlist.Parse(m.ShowAllowlist); err != nil {
		errs = append(errs, err)
	}
	if v := m.VM; v != nil {
		errs = append(errs, v.validate()...)
	}
	if t := m.Telemetry; t != nil {
		if len(t.Exporters) == 0 {
			errs = append(errs, fmt.Errorf("telemetry.exporters: name at least one of %s", strings.Join(exporters, ", ")))
		}
		for i, e := range t.Exporters {
			switch {
			case !slices.Contains(exporters, e):
				errs = append(errs, fmt.Errorf("telemetry.exporters: unknown %q (want %s)", e, strings.Join(exporters, ", ")))
			case slices.Contains(t.Exporters[:i], e):
				errs = append(errs, fmt.Errorf("telemetry.exporters: %q is listed twice", e))
			}
		}
		if t.Dashboards != "" {
			// With swd, mira generates topology.json itself and would overwrite the course's.
			reserved := ""
			if slices.Contains(t.Exporters, "swd") {
				reserved = "topology.json"
			}
			p, err := checkDashboards(fsys, t.Dashboards, reserved)
			if err != nil {
				errs = append(errs, fmt.Errorf("telemetry.dashboards: %w", err))
			}
			t.Dashboards = p
		}
	}
	return errors.Join(errs...)
}

func (v *VMNeeds) validate() []error {
	var errs []error
	if v.Profile != "" && !slices.Contains(VMProfiles, v.Profile) {
		errs = append(errs, fmt.Errorf("vm.profile: unknown %q (want %s)", v.Profile, strings.Join(VMProfiles, ", ")))
	}
	if v.MemoryGiB != 0 && (v.MemoryGiB < minMemoryGiB || v.MemoryGiB > maxMemoryGiB) {
		errs = append(errs, fmt.Errorf("vm.memory_gib: %d is not 0 or %d-%d", v.MemoryGiB, minMemoryGiB, maxMemoryGiB))
	}
	if v.SwapGiB < 0 || v.SwapGiB > maxSwapGiB {
		errs = append(errs, fmt.Errorf("vm.swap_gib: %d is not 0-%d", v.SwapGiB, maxSwapGiB))
	}
	for _, mod := range v.Modules {
		if !moduleName.MatchString(mod) {
			errs = append(errs, fmt.Errorf("vm.modules: %q is not a kernel module name", mod))
		}
	}
	return errs
}

// coursePath cleans the course-relative path p and refuses one that leaves the course or passes through a symlink.
func coursePath(fsys fs.FS, p string) (string, fs.FileInfo, error) {
	clean := path.Clean(p)
	if path.IsAbs(p) || clean == "." || !fs.ValidPath(clean) {
		return "", nil, fmt.Errorf("%q must be a relative path inside the course", p)
	}
	var info fs.FileInfo
	for i, part := 0, strings.Split(clean, "/"); i < len(part); i++ {
		var err error
		if info, err = fs.Lstat(fsys, strings.Join(part[:i+1], "/")); err != nil {
			return "", nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return "", nil, fmt.Errorf("%q passes through a symlink", p)
		}
	}
	return clean, info, nil
}

func checkTeacher(fsys fs.FS, p string) (string, error) {
	clean, info, err := coursePath(fsys, p)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > maxTeacherBytes {
		return "", fmt.Errorf("%q must be a regular file of at most %d KiB", p, maxTeacherBytes>>10)
	}
	data, err := ReadTeacher(fsys, clean)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("%q is not UTF-8", p)
	}
	return clean, nil
}

// ReadTeacher reads a course's teacher file, never more than the size limit whatever the file system says of it.
func ReadTeacher(fsys fs.FS, name string) ([]byte, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxTeacherBytes+1))
	if err == nil && len(data) > maxTeacherBytes {
		err = fmt.Errorf("%q is larger than %d KiB", name, maxTeacherBytes>>10)
	}
	return data, err
}

// checkDashboards checks every *.json file at or below dir, which is what telemetry copies. Other files are not used.
func checkDashboards(fsys fs.FS, dir, reserved string) (string, error) {
	clean, info, err := coursePath(fsys, dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", dir)
	}
	seen := map[string]bool{}
	err = fs.WalkDir(fsys, clean, func(name string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			return nil
		case !d.Type().IsRegular():
			return fmt.Errorf("%q is a link or special file", name)
		case !strings.HasSuffix(name, ".json"):
			return nil
		case d.Name() == reserved:
			return fmt.Errorf("%q: the name %s is reserved with the swd exporter", name, reserved)
		case seen[d.Name()]:
			return fmt.Errorf("%q: two dashboards have this file name", name)
		}
		if seen[d.Name()] = true; len(seen) > maxDashboards {
			return fmt.Errorf("more than %d dashboards", maxDashboards)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > maxDashboardBytes {
			return fmt.Errorf("%q is larger than %d bytes", name, maxDashboardBytes)
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		if !json.Valid(data) {
			return fmt.Errorf("%q is not valid JSON", name)
		}
		return nil
	})
	return clean, err
}

// LoadCourse is Load for the labs of one course: a lab without `course:` takes courseID, another value is an error.
func LoadCourse(fsys fs.FS, courseID string) ([]*Lab, error) {
	labs, err := Load(fsys)
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, l := range labs {
		switch l.Course {
		case "":
			l.Course = courseID
		case courseID:
		default:
			errs = append(errs, fmt.Errorf("%s: course %q does not match course %q", l.ID, l.Course, courseID))
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return labs, nil
}

// QualifiedID returns "<course>/<id>".
func (l *Lab) QualifiedID() string { return l.Course + "/" + l.ID }

// QualifiedAlias returns "<course>/<alias>", e.g. "compute/m1".
func (l *Lab) QualifiedAlias() string { return l.Course + "/" + l.Alias() }
