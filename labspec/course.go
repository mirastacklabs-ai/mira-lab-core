// SPDX-License-Identifier: Apache-2.0

package labspec

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"

	"gopkg.in/yaml.v3"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/semver"
)

// CourseFile is the manifest at the root of a course.
const CourseFile = "course.yaml"

// CourseManifest is the C1 subset of course.yaml; other keys are ignored until C2 makes the parse strict.
type CourseManifest struct {
	ID      string `yaml:"id"`
	Title   string `yaml:"title"`
	Version string `yaml:"version"`
	// Core is a constraint on the mira-lab-core version ("" = any).
	Core string `yaml:"core"`
	// Requires is advisory and only shown.
	Requires []string `yaml:"requires"`
}

var courseID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,14}[a-z0-9]$`)

// ValidCourseID reports whether id can name a course (it becomes a directory and part of container names).
func ValidCourseID(id string) error {
	if !courseID.MatchString(id) {
		return fmt.Errorf("invalid course id %q (2-16 characters: a-z, 0-9 and '-', starting with a letter, not ending in '-')", id)
	}
	return nil
}

// LoadCourseManifest reads and validates course.yaml from the root of fsys.
func LoadCourseManifest(fsys fs.FS) (*CourseManifest, error) {
	m, err := parseCourseManifest(fsys)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", CourseFile, err)
	}
	return m, nil
}

func parseCourseManifest(fsys fs.FS) (*CourseManifest, error) {
	data, err := fs.ReadFile(fsys, CourseFile)
	if err != nil {
		return nil, err
	}
	m := &CourseManifest{}
	if err := yaml.Unmarshal(data, m); err != nil {
		return nil, err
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
	return m, errors.Join(errs...)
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
