// SPDX-License-Identifier: Apache-2.0

package doctor

import (
	"errors"
	"testing"
)

func TestChecks(t *testing.T) {
	tests := []struct {
		name  string
		check string
		setup func(t *testing.T, f *fake)
		want  Status
	}{
		{"os linux", "os", nil, Pass},
		{"os darwin", "os", func(_ *testing.T, f *fake) { f.goos = "darwin" }, Fail},

		{"kernel ok", "kernel.version", nil, Pass},
		{"kernel newer", "kernel.version", func(_ *testing.T, f *fake) { f.release = "6.14.2" }, Pass},
		{"kernel major 7", "kernel.version", func(_ *testing.T, f *fake) { f.release = "7.0.0" }, Pass},
		{"kernel old", "kernel.version", func(_ *testing.T, f *fake) { f.release = "6.5.0-generic" }, Fail},
		{"kernel 5.x", "kernel.version", func(_ *testing.T, f *fake) { f.release = "5.15.0" }, Fail},
		{"kernel garbage", "kernel.version", func(_ *testing.T, f *fake) { f.release = "weird" }, Fail},
		{"kernel uname err", "kernel.version", func(_ *testing.T, f *fake) { f.relErr = errors.New("boom") }, Fail},

		{"docker present", "tool.docker", nil, Pass},
		{"docker missing", "tool.docker", func(_ *testing.T, f *fake) { f.tools["docker"] = false }, Fail},
		{"clab missing", "tool.containerlab", func(_ *testing.T, f *fake) { f.tools["containerlab"] = false }, Warn},

		{"mem 4G", "resources.memory", func(_ *testing.T, f *fake) { f.mem = 4 << 30 }, Fail},
		{"mem just under 7.5G", "resources.memory", func(_ *testing.T, f *fake) { f.mem = 15<<29 - 1 }, Fail},
		{"mem 8G VM reports 7.6G", "resources.memory", func(_ *testing.T, f *fake) { f.mem = 76 << 30 / 10 }, Warn},
		{"mem just under 15G", "resources.memory", func(_ *testing.T, f *fake) { f.mem = 15<<30 - 1 }, Warn},
		{"mem 16G VM reports 15.6G", "resources.memory", func(_ *testing.T, f *fake) { f.mem = 156 << 30 / 10 }, Pass},
		{"mem 16G", "resources.memory", nil, Pass},
		{"mem error", "resources.memory", func(_ *testing.T, f *fake) { f.memErr = errors.New("x") }, Fail},
		{"cpu 2", "resources.cpu", func(_ *testing.T, f *fake) { f.cpus = 2 }, Fail},
		{"cpu 4", "resources.cpu", func(_ *testing.T, f *fake) { f.cpus = 4 }, Warn},
		{"cpu 7", "resources.cpu", func(_ *testing.T, f *fake) { f.cpus = 7 }, Warn},
		{"cpu 8", "resources.cpu", nil, Pass},
	}
	byID := map[string]Check{}
	for _, c := range Checks() {
		byID[c.ID] = c
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := healthy()
			if tc.setup != nil {
				tc.setup(t, f)
			}
			c, ok := byID[tc.check]
			if !ok {
				t.Fatalf("unknown check %s", tc.check)
			}
			got := c.Run(f)
			if got.Status != tc.want {
				t.Errorf("status = %s (%s), want %s", got.Status, got.Detail, tc.want)
			}
			if got.Status != Pass && got.Detail == "" {
				t.Error("non-PASS result needs a detail")
			}
		})
	}
}

func TestRunHealthy(t *testing.T) {
	rep := Run(healthy())
	if rep.Summary.Pass != len(Checks()) {
		t.Errorf("summary = %+v, want all pass", rep.Summary)
	}
}

func TestRunDarwinSkipsRest(t *testing.T) {
	f := newFake()
	f.goos = "darwin"
	rep := Run(f)
	if rep.Checks[0].Status != Fail || rep.Checks[0].Fix != "run labs inside the mira Colima VM: `colima ssh -p mira -- mira doctor`" {
		t.Errorf("os result = %+v", rep.Checks[0])
	}
	want := Summary{Fail: 1, Skip: len(Checks()) - 1}
	if rep.Summary != want {
		t.Errorf("summary = %+v, want %+v", rep.Summary, want)
	}
	for _, r := range rep.Checks[1:] {
		if r.Status != Skip || r.ID == "" || r.Name == "" {
			t.Errorf("result %+v should be SKIP with id/name", r)
		}
	}
}
