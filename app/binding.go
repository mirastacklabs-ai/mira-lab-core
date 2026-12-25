// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/catalog"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/course"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/lab"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/mcp"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/panel"
)

// binding is the one course a panel or MCP server works in, fixed when it starts (C3 adds switching). It refuses to
// go on once that course is no longer the right one for what runs, so no lab is checked against stale definitions.
type binding struct {
	o             Options
	server        string          // "mira panel" or "mira mcp", for the refusal
	course        *catalog.Course // nil = no course
	dockerContext string
	content       fs.FileInfo // the installed course's content directory at start; nil for an embedded course
}

// bind picks the course of a server: the active lab's, else courseID, else the current one.
func bind(o Options, server, dockerContext, courseID string, warn io.Writer) (*binding, error) {
	cat, err := openCatalog(o, os.Getenv)
	if err != nil {
		return nil, err
	}
	ctx, err := dockerContextFor(dockerContext, os.Getenv)
	if err != nil {
		return nil, err
	}
	b := &binding{o: o, server: server, dockerContext: ctx}
	if b.course, err = courseForActive(cat, b.dockerContext); err != nil {
		return nil, err
	}
	switch {
	case b.course != nil:
		if courseID != "" && b.course.ID != courseID {
			_, _ = fmt.Fprintf(warn, "warning: a lab of course %s is active; serving that course, not %s\n", b.course.ID, courseID)
		}
	case courseID != "":
		b.course, err = namedCourse(cat, courseID)
	default:
		b.course, err = currentCourse(cat)
	}
	if err == nil {
		err = usable(b.course)
	}
	if err != nil {
		return nil, err
	}
	if b.course != nil && !b.course.Embedded {
		if b.content, err = os.Stat(cat.Layout.Content(b.course.ID)); err != nil {
			return nil, err
		}
	}
	return b, nil
}

func (b *binding) courseID() (id, title string) {
	if b.course == nil {
		return "", ""
	}
	return b.course.ID, b.course.Title
}

// tutor is what the bound course adds to the MCP server.
func (b *binding) tutor() mcp.Tutor {
	if b.course == nil {
		return mcp.Tutor{}
	}
	return mcp.Tutor{Title: b.course.Title, Instructions: b.course.Teacher, Allowlist: b.course.Allowlist}
}

// refuse is an error for the learner that asks for a restart.
func (b *binding) refuse(format string, args ...any) error {
	return &lab.LearnerError{Msg: fmt.Sprintf(format, args...) + "; restart " + b.server}
}

// check fails once another course's lab is active, the bound course was upgraded or removed, or a server without a
// course could now have one.
func (b *binding) check() error {
	layout, err := homeLayout(os.Getenv)
	if err != nil {
		return err
	}
	st, err := lab.Store{Path: layout.State()}.Load()
	if err != nil {
		return err
	}
	a := st.ActiveIn(b.dockerContext)
	if b.course == nil {
		cat, err := openCatalog(b.o, os.Getenv)
		if err != nil {
			return err
		}
		// A current course that is broken counts too: the restart reports it.
		if c, err := currentCourse(cat); err != nil || c != nil || a != nil && a.Course != "" {
			return b.refuse("a course is now available")
		}
		return nil
	}
	id := b.course.ID
	if a != nil && a.Course != "" && a.Course != id {
		return b.refuse("lab %s/%s is active, which is not of the course this server shows", a.Course, a.Lab)
	}
	if b.content == nil {
		return nil
	}
	// An upgrade swaps the directory, so it is not the same file any more.
	now, err := os.Stat(layout.Content(id))
	if err != nil || !os.SameFile(now, b.content) || !now.ModTime().Equal(b.content.ModTime()) {
		return b.refuse("course %s was upgraded or removed since this server started", id)
	}
	return nil
}

// boundPanel is the panel backend of one course.
type boundPanel struct {
	panel.EngineBackend
	check func() error
}

// panelBackend binds `mira lab panel` to a course.
func panelBackend(o Options, st streams, dockerContext string, color bool) (panel.Backend, error) {
	b, err := bind(o, "mira panel", dockerContext, "", st.err)
	if err != nil {
		return nil, err
	}
	e, err := newEngine(o, b.course, st, dockerContext, color)
	if err != nil {
		return nil, err
	}
	_, title := b.courseID()
	return boundPanel{panel.EngineBackend{E: e, Title: title}, b.check}, nil
}

func (p boundPanel) StatusDoc() (*lab.StatusDoc, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	return p.EngineBackend.StatusDoc()
}

func (p boundPanel) Check(ctx context.Context, task string) ([]lab.Result, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	return p.EngineBackend.Check(ctx, task)
}

func (p boundPanel) HintText(ctx context.Context, id string) (string, error) {
	if err := p.check(); err != nil {
		return "", err
	}
	return p.EngineBackend.HintText(ctx, id)
}

func (p boundPanel) Course() (*course.Map, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	return p.EngineBackend.Course()
}

func (p boundPanel) Resume(ctx context.Context, labID string) (string, error) {
	if err := p.check(); err != nil {
		return "", err
	}
	return p.EngineBackend.Resume(ctx, labID)
}
