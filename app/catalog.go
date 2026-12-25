// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/catalog"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/lab"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/runner"
	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

// coreModule is the module path of mira-lab-core.
const coreModule = "github.com/mirastacklabs-ai/mira-lab-core"

// readBuildInfo is replaced by tests: a test binary is not a release.
var readBuildInfo = debug.ReadBuildInfo

// noCourseError says that there is no course to act on, and what to do about it.
type noCourseError struct{ msg string }

func (e noCourseError) Error() string { return e.msg }

func noCourse(cat *catalog.Catalog) error {
	if len(cat.Courses) == 0 {
		return noCourseError{"No course installed. Add one with: mira course add <dir|file.tar.gz|https-url|name>"}
	}
	var ids []string
	for _, c := range cat.Courses {
		ids = append(ids, c.ID)
	}
	return noCourseError{fmt.Sprintf("No course selected (installed: %s). Pick one: mira course use <id>", strings.Join(ids, ", "))}
}

// homeLayout resolves core's home and refuses clab-mira-rdma's.
func homeLayout(getenv func(string) string) (catalog.Layout, error) {
	home, err := lab.ResolveHome(getenv, runtime.GOOS)
	if err != nil {
		return catalog.Layout{}, err
	}
	if err := lab.GuardHome(home); err != nil {
		return catalog.Layout{}, err
	}
	return catalog.Layout{Root: home}, nil
}

// openCatalog reads the courses of the home: the embedded one, if the binary has one, and the installed ones.
func openCatalog(o Options, getenv func(string) string) (*catalog.Catalog, error) {
	layout, err := homeLayout(getenv)
	if err != nil {
		return nil, err
	}
	var emb *catalog.Embedded
	if o.Course.Labs != nil {
		emb = &catalog.Embedded{ID: o.Course.ID, Title: o.Course.Title, Labs: o.Course.Labs, Content: o.Course.Content}
	}
	cat, err := catalog.Open(layout, emb)
	if err != nil {
		return nil, err
	}
	if emb != nil && cat.Courses[0].Dashboards == nil { // the embedded course is listed first
		cat.Courses[0].Dashboards = o.Course.Dashboards
	}
	return cat, nil
}

// courseForActive returns the course of the active lab of the docker context, nil if there is no active lab. A course
// that is not installed any more is returned with Err set.
func courseForActive(cat *catalog.Catalog, dockerContext string) (*catalog.Course, error) {
	st, err := lab.Store{Path: cat.Layout.State()}.Load()
	if err != nil {
		return nil, err
	}
	a := st.ActiveIn(dockerContext)
	if a == nil || a.Course == "" {
		return nil, nil
	}
	c, err := cat.Get(a.Course)
	if err != nil {
		return &catalog.Course{ID: a.Course, Err: errors.New("it is not installed; `mira lab stop --force` clears the lab's state")}, nil
	}
	return c, nil
}

// activeOrCurrent is the course that commands on a running lab act in: the active lab's, else the current one, else
// nil (no course).
func activeOrCurrent(cat *catalog.Catalog, dockerContext string) (*catalog.Course, error) {
	if c, err := courseForActive(cat, dockerContext); err != nil || c != nil {
		return c, err
	}
	return currentCourse(cat)
}

// currentCourse is the current course, or nil if none is.
func currentCourse(cat *catalog.Catalog) (*catalog.Course, error) {
	c, err := cat.Current()
	if errors.Is(err, catalog.ErrNoCourse) {
		return nil, nil
	}
	return c, err
}

// usable fails for a broken course. nil (no course) is fine.
func usable(c *catalog.Course) error {
	if c != nil && c.Err != nil {
		return fmt.Errorf("course %s cannot be used: %w", c.ID, c.Err)
	}
	return nil
}

// namedCourse is the usable course with id.
func namedCourse(cat *catalog.Catalog, id string) (*catalog.Course, error) {
	c, err := cat.Get(id)
	if err != nil {
		return nil, err
	}
	return c, usable(c)
}

// resolveLab finds the lab name means. Without any course it says how to add one.
func resolveLab(cat *catalog.Catalog, name string) (*catalog.Course, *labspec.Lab, error) {
	if len(cat.Courses) == 0 {
		return nil, nil, noCourse(cat)
	}
	return cat.Resolve(name)
}

// qualify is the lab name to resolve when --course is courseID ("" = not given): a bare name is taken from that
// course; a qualified one must agree with it.
func qualify(courseID, name string) (string, error) {
	if courseID == "" {
		return name, nil
	}
	id, _, qualified := strings.Cut(name, "/")
	switch {
	case !qualified:
		return courseID + "/" + name, nil
	case !strings.EqualFold(id, courseID):
		return "", fmt.Errorf("--course %s disagrees with %s", courseID, name)
	}
	return name, nil
}

// dockerContextFor is the docker context commands use: the flag, else the environment's.
func dockerContextFor(flag string, getenv func(string) string) string {
	return runner.ResolveContext(flag, getenv, runtime.GOOS, dockerContextExists)
}

// dockerContextExists reports whether the docker CLI knows the context name.
func dockerContextExists(name string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "docker", "context", "inspect", name).Run() == nil
}

// coreVersion is the version of mira-lab-core in this binary, without "v", or "dev" when it is not a release: core's
// own build (mira) or the dependency of a course binary.
func coreVersion(b Build, info func() (*debug.BuildInfo, bool)) string {
	bi, ok := info()
	if !ok {
		return "dev"
	}
	version := ""
	if bi.Main.Path == coreModule {
		version = b.Version
	} else {
		for _, d := range bi.Deps {
			if d.Path == coreModule && d.Replace == nil {
				version = d.Version
			}
		}
	}
	if tag := runner.ReleaseTag(version); tag != "" {
		return tag
	}
	return "dev"
}
