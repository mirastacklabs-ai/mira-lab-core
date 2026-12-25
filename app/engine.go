// SPDX-License-Identifier: Apache-2.0

package app

import (
	"os"
	"time"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/catalog"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/course"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/lab"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/runner"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/telemetry"
	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

// newEngine builds the lab engine of course c (nil = no course), shared by `mira lab`, `mira course` and `mira mcp`.
// Flags and the environment are read when it is called, so build it per command run. It asks docker for the default
// context, so a command that only works on the learner's files uses engineOn instead.
func newEngine(o Options, c *catalog.Course, st streams, dockerContext string, color bool) (*lab.Engine, error) {
	ctx, err := dockerContextFor(dockerContext, os.Getenv)
	if err != nil {
		return nil, err
	}
	return engineOn(o, c, st, ctx, color)
}

// engineOn is newEngine on the docker context ctx, which it takes as it is.
func engineOn(o Options, c *catalog.Course, st streams, ctx string, color bool) (*lab.Engine, error) {
	layout, err := homeLayout(os.Getenv)
	if err != nil {
		return nil, err
	}
	var id string
	var labs []*labspec.Lab
	var progress *course.File
	var images map[string]string // an installed course pins its refs in its topology files
	tel := lab.TelemetryConfig{Getenv: os.Getenv,
		HostImage: telemetry.HostExporterImage(coreVersion(o.Build.withDefaults(), readBuildInfo), os.Getenv)}
	var fresh func() ([]*labspec.Lab, error)
	if c != nil {
		id, labs, tel.Dashboards, tel.Exporters = c.ID, c.Labs, c.Dashboards, c.Exporters
		progress = &course.File{Path: layout.Progress(c.ID)}
		if c.Embedded {
			images = o.Course.Images
		}
		fresh = func() ([]*labspec.Lab, error) {
			cat, err := openCatalog(o, os.Getenv)
			if err != nil {
				return nil, err
			}
			now, err := namedCourse(cat, id)
			if err != nil {
				return nil, err
			}
			return now.Labs, nil
		}
	}
	d := &runner.Docker{Context: ctx, ClabImage: runner.ClabImage(os.Getenv),
		Images: runner.Images(images, o.Build.withDefaults().Version, os.Getenv), PortSpeed: runner.PortSpeed(ctx, os.Getenv),
		TimeScale: runner.TimeScale(ctx, os.Getenv), StallMs: runner.StallMs(ctx, os.Getenv)}
	return &lab.Engine{
		Labs: labs, Course: id, Fresh: fresh, Exec: d, Clab: d, Store: lab.Store{Path: layout.State()}, Progress: progress,
		Home: layout.Root, Context: ctx, Telemetry: tel, Out: st.out, Err: st.err, Color: color,
		Now: time.Now, Sleep: time.Sleep, Rand: randSuffix, Confirm: st.confirm,
	}, nil
}
