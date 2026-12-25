// SPDX-License-Identifier: Apache-2.0

package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/course"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/lab"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/runner"
)

// newEngine builds the lab engine shared by `mira lab`, `mira course` and `mira mcp`. Flags and the environment are
// read when it is called, so build it per command run.
func newEngine(o Options, out io.Writer, dockerContext string, color bool) (*lab.Engine, error) {
	all, err := o.loadLabs()
	if err != nil {
		return nil, fmt.Errorf("embedded labs are invalid: %w", err)
	}
	version := o.Build.withDefaults().Version
	home, err := lab.ResolveHome(os.Getenv, runtime.GOOS)
	if err != nil {
		return nil, err
	}
	if err := lab.GuardHome(home); err != nil {
		return nil, err
	}
	ctx := runner.ResolveContext(dockerContext, os.Getenv, runtime.GOOS)
	d := &runner.Docker{Context: ctx, ClabImage: runner.ClabImage(os.Getenv), HostImage: runner.HostImage(version, os.Getenv),
		SwitchImage: runner.SwitchImage(version, os.Getenv), IbsimImage: runner.IbsimImage(version, os.Getenv), PortSpeed: runner.PortSpeed(ctx, os.Getenv),
		TimeScale: runner.TimeScale(ctx, os.Getenv), StallMs: runner.StallMs(ctx, os.Getenv)}
	// A top-level progress.json marks rdma's home (GuardHome), so core's progress lives below courses/. "_embedded"
	// is not a valid course id.
	progress := &course.File{Path: filepath.Join(home, "courses", "_embedded", "progress.json")}
	return &lab.Engine{
		Labs: all, Exec: d, Clab: d, Store: lab.Store{Path: filepath.Join(home, "state.json")}, Progress: progress, Home: home, Context: ctx,
		Telemetry: lab.TelemetryConfig{Getenv: os.Getenv, Dashboards: o.Course.Dashboards},
		Out:       out, Color: color,
		Now: time.Now, Sleep: time.Sleep, Rand: randSuffix, Confirm: confirm,
	}, nil
}
