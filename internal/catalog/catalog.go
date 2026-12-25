// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/allowlist"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/lab"
	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

// Embedded is the course compiled into the binary.
type Embedded struct {
	ID, Title string
	Labs      fs.FS
	Content   fs.FS // optional course root (course.yaml, teacher/, dashboards/); nil = labs only
}

// Course is one usable or broken course.
type Course struct {
	ID, Title, Version string
	Embedded           bool
	Manifest           *labspec.CourseManifest // nil for an embedded course
	Labs               []*labspec.Lab
	Dashboards         fs.FS  // the course's telemetry.dashboards; else, when embedded, app.Course.Dashboards
	Source             string // where an installed course came from (content/source.json)
	Err                error  // broken install: listed, never resolved

	// From course.yaml; the zero values are the behaviour of v0.2.0.
	Teacher       string         // the teacher text
	Allowlist     allowlist.List // course `show` patterns (the built-ins are added by the tutor)
	Exporters     []string       // nil = legacy telemetry
	VM            *labspec.VMNeeds
	NumDashboards int // dashboards in telemetry.dashboards
}

// Catalog is the courses of one home: the embedded one first, then the installed ones by id.
type Catalog struct {
	Layout  Layout
	Courses []*Course
}

// ErrNoCourse means that no course is current: none is usable, or several are and none was selected.
var ErrNoCourse = errors.New("no course installed")

// Open reads the courses below l. It writes nothing. A broken installed course is listed with Err set; coreVersion
// ("" or "dev" = unknown) lets it say that the course needs a newer core rather than name a field of it.
func Open(l Layout, emb *Embedded, coreVersion string) (*Catalog, error) {
	c := &Catalog{Layout: l}
	if emb != nil {
		labs, err := labspec.LoadCourse(emb.Labs, emb.ID)
		if err == nil {
			err = checkNames(emb.ID, labs)
		}
		if err != nil {
			return nil, fmt.Errorf("embedded labs are invalid: %w", err)
		}
		co := &Course{ID: emb.ID, Title: emb.Title, Embedded: true, Labs: labs}
		if emb.Content != nil {
			if err := loadEmbeddedContent(co, emb.Content); err != nil {
				return nil, fmt.Errorf("app.Course.Content: %w", err)
			}
		}
		if co.Title == "" {
			co.Title = emb.ID
		}
		c.Courses = append(c.Courses, co)
	}
	entries, err := os.ReadDir(l.courses()) // sorted by name
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		id := e.Name()
		// Only course ids: this leaves out staging directories. The embedded course's directory holds its progress only.
		if !e.IsDir() || labspec.ValidCourseID(id) != nil || (emb != nil && id == emb.ID) {
			continue
		}
		if _, err := os.Lstat(l.Content(id)); errors.Is(err, fs.ErrNotExist) {
			continue // a removed course: only its progress is left
		}
		c.Courses = append(c.Courses, loadInstalled(l, id, coreVersion))
	}
	return c, nil
}

// loadEmbeddedContent fills the embedded course co from the course.yaml of its content.
func loadEmbeddedContent(co *Course, content fs.FS) error {
	m, err := labspec.LoadCourseManifest(content)
	if err != nil {
		return err
	}
	if m.ID != co.ID {
		return fmt.Errorf("id %q does not match %q", m.ID, co.ID)
	}
	if co.Title == "" {
		co.Title = m.Title
	}
	return co.readFiles(m, content, func(dir string) (fs.FS, error) { return fs.Sub(content, dir) })
}

// loadInstalled reads courses/<id>/content.
func loadInstalled(l Layout, id, coreVersion string) *Course {
	return loadContent(l.Content(id), id, coreVersion)
}

// loadContent reads the course tree at content.
func loadContent(content, id, coreVersion string) *Course {
	co := &Course{ID: id, Title: id, Source: readSource(content).Source}
	fsys := os.DirFS(content)
	m, err := labspec.LoadCourseManifest(fsys)
	if m != nil { // also set when only the optional fields are wrong: doctor reads core:
		co.Manifest, co.Title, co.Version = m, m.Title, m.Version
	}
	if err != nil {
		var fields *labspec.FieldError
		if m != nil && errors.As(err, &fields) {
			// Never a warning here: an unknown version just leaves the field error.
			if cerr := (Installer{CoreVersion: coreVersion}).checkCore(m); cerr != nil {
				err = cerr
			}
		}
		co.Err = err
		return co
	}
	if m.ID != id {
		co.Err = fmt.Errorf("course.yaml id %q does not match the directory %q", m.ID, id)
		return co
	}
	dir := func(d string) (fs.FS, error) { return os.DirFS(filepath.Join(content, filepath.FromSlash(d))), nil }
	if co.Err = co.readFiles(m, fsys, dir); co.Err != nil {
		return co
	}
	co.Labs, co.Err = loadLabs(content, id)
	return co
}

// readFiles resolves what the validated manifest m names in fsys; sub opens a directory of it.
func (c *Course) readFiles(m *labspec.CourseManifest, fsys fs.FS, sub func(dir string) (fs.FS, error)) error {
	if m.Teacher != "" {
		data, err := labspec.ReadTeacher(fsys, m.Teacher)
		if err != nil {
			return err
		}
		c.Teacher = string(data)
	}
	list, err := allowlist.Parse(m.ShowAllowlist)
	if err != nil {
		return err
	}
	c.Allowlist, c.Exporters, c.VM = list, m.Exporters(), m.VM
	if m.Telemetry == nil || m.Telemetry.Dashboards == "" {
		return nil
	}
	if c.Dashboards, err = sub(m.Telemetry.Dashboards); err != nil {
		return err
	}
	return fs.WalkDir(c.Dashboards, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".json") {
			c.NumDashboards++
		}
		return err
	})
}

// loadLabs reads the labs of the course tree at dir and checks that their container names are usable.
func loadLabs(dir, id string) ([]*labspec.Lab, error) {
	labs, err := labspec.LoadCourse(os.DirFS(filepath.Join(dir, "labs")), id)
	if err != nil {
		return nil, fmt.Errorf("labs: %w", err)
	}
	if err := checkNames(id, labs); err != nil {
		return nil, err
	}
	return labs, nil
}

// checkNames fails on a lab whose default container name in course id is not usable.
func checkNames(id string, labs []*labspec.Lab) error {
	for _, l := range labs {
		if err := lab.ValidName("mira-" + id + "-" + l.ID); err != nil {
			return fmt.Errorf("lab %s: %w", l.ID, err)
		}
	}
	return nil
}

// sourceInfo is content/source.json, written at install.
type sourceInfo struct {
	Source    string `json:"source"`
	Version   string `json:"version"`
	Installed string `json:"installed"`
}

const sourceFile = "source.json"

// readSource is best effort: the file only describes where a course came from.
func readSource(content string) sourceInfo {
	var s sourceInfo
	if data, err := os.ReadFile(filepath.Join(content, sourceFile)); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

// ids lists every course id, broken ones included.
func (c *Catalog) ids() []string {
	var out []string
	for _, co := range c.Courses {
		out = append(out, co.ID)
	}
	return out
}

func (c *Catalog) find(id string) *Course {
	for _, co := range c.Courses {
		if co.ID == id {
			return co
		}
	}
	return nil
}

// Get returns the course with id (case-insensitive). The course may be broken (Err).
func (c *Catalog) Get(id string) (*Course, error) {
	if co := c.find(strings.ToLower(id)); co != nil {
		return co, nil
	}
	installed := strings.Join(c.ids(), ", ")
	if installed == "" {
		installed = "none"
	}
	return nil, fmt.Errorf("unknown course %q (installed: %s)", id, installed)
}

// selected returns the course named by the current file, nil if there is none. A broken one is an error: falling back
// would silently act on another course.
func (c *Catalog) selected() (*Course, error) {
	data, err := os.ReadFile(c.Layout.Current())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	co := c.find(strings.TrimSpace(string(data)))
	if co != nil && co.Err != nil {
		return nil, fmt.Errorf("current course %s is broken: %w; reinstall it with mira course add, or name the lab as <course>/<lab>", co.ID, co.Err)
	}
	return co, nil
}

// Current returns the course named by the current file, else the embedded course, else the only usable course. A
// current file naming a broken course is an error.
func (c *Catalog) Current() (*Course, error) {
	if co, err := c.selected(); err != nil || co != nil {
		return co, err
	}
	var usable []*Course
	for _, co := range c.Courses {
		if co.Err == nil {
			if co.Embedded {
				return co, nil
			}
			usable = append(usable, co)
		}
	}
	if len(usable) == 1 {
		return usable[0], nil
	}
	return nil, ErrNoCourse
}

// SetCurrent selects a usable course. It takes the home lock, so the caller must not hold it.
func (c *Catalog) SetCurrent(id string) error {
	co, err := c.Get(id)
	if err != nil {
		return err
	}
	if co.Err != nil {
		return fmt.Errorf("course %s is broken: %w", co.ID, co.Err)
	}
	unlock, err := lockHome(context.Background(), c.Layout.Root)
	if err != nil {
		return err
	}
	defer unlock()
	tmp, err := os.CreateTemp(c.Layout.Root, ".current-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op after a successful rename
	_, err = tmp.WriteString(co.ID + "\n")
	if err := errors.Join(err, tmp.Chmod(0o644), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), c.Layout.Current())
}

// lockHome refuses rdma's home, then takes the home lock; every write below the home goes through it.
func lockHome(ctx context.Context, root string) (func(), error) {
	if err := lab.GuardHome(root); err != nil {
		return nil, err
	}
	return lab.LockHome(ctx, root, 0)
}
