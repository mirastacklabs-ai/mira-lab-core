// SPDX-License-Identifier: Apache-2.0

package lab

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

func telemetryHarness(t *testing.T, enabled bool) (*harness, *[]string) {
	t.Helper()
	h := newHarness(t)
	var probed []string
	h.e.Context = "colima-mira"
	h.e.Telemetry = TelemetryConfig{Enabled: enabled, Getenv: func(string) string { return "" },
		Dashboards: fstest.MapFS{"fabric.json": {Data: []byte("{}")}},
		Health:     func(_ context.Context, url string) error { probed = append(probed, url); return nil }}
	return h, &probed
}

func hasTelemetryNodes(topo string) bool {
	return strings.Contains(topo, "\n    vm:\n") && strings.Contains(topo, "\n    grafana:\n")
}

func TestStartWithTelemetry(t *testing.T) {
	h, probed := telemetryHarness(t, true)
	ctx := context.Background()
	if err := h.e.Start(ctx, "t0", ""); err != nil {
		t.Fatal(err)
	}
	if !hasTelemetryNodes(h.clab.topos[0]) || !strings.Contains(h.clab.topos[0], "127.0.0.1:13000:3000") {
		t.Fatalf("topology lacks telemetry nodes:\n%s", h.clab.topos[0])
	}
	if len(*probed) != 1 || (*probed)[0] != "http://127.0.0.1:13000" || !strings.Contains(h.out.String(), "Grafana: http://127.0.0.1:13000") {
		t.Fatalf("probed %v out %q", *probed, h.out.String())
	}
	st, _ := h.e.Store.Load()
	a := st.Active["colima-mira"]
	if !a.Telemetry || a.GrafanaURL != "http://127.0.0.1:13000" {
		t.Fatalf("state %+v", a)
	}
	dir := h.e.activeDir(a)
	for _, f := range []string{"telemetry/scrape.yml", "telemetry/grafana/dashboards/fabric.json"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Error(err)
		}
	}
	// reset keeps telemetry; stop removes everything.
	if err := h.e.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	if !hasTelemetryNodes(h.clab.topos[len(h.clab.topos)-1]) {
		t.Error("reset dropped the telemetry nodes")
	}
	if err := h.e.Stop(ctx, false); err != nil {
		t.Fatal(err)
	}
	if ents, err := os.ReadDir(h.e.dir(a.Name)); err != nil || len(ents) != 0 {
		t.Errorf("lab dir must be emptied: %v %v", ents, err)
	}
}

func TestStartNoTelemetry(t *testing.T) {
	h, probed := telemetryHarness(t, false)
	if err := h.e.Start(context.Background(), "t0", ""); err != nil {
		t.Fatal(err)
	}
	if hasTelemetryNodes(h.clab.topos[0]) || len(*probed) != 0 || strings.Contains(h.out.String(), "Grafana") {
		t.Fatalf("telemetry leaked into a --no-telemetry start:\n%s", h.clab.topos[0])
	}
	st, _ := h.e.Store.Load()
	if a := st.Active["colima-mira"]; a.Telemetry || a.GrafanaURL != "" {
		t.Fatalf("state %+v", a)
	}
}

func TestVerifyNeverAddsTelemetry(t *testing.T) {
	h, probed := telemetryHarness(t, true) // even with Enabled set, verify must not inject (D66)
	if err := h.e.Verify(context.Background(), h.e.Labs[0]); err != nil {
		t.Fatal(err)
	}
	if len(h.clab.topos) != 1 || strings.Contains(h.clab.topos[0], "vm:") || strings.Contains(h.clab.topos[0], "grafana") || len(*probed) != 0 {
		t.Fatalf("verify topology has telemetry:\n%v", h.clab.topos)
	}
}

func TestGrafanaWarningNeverFailsStart(t *testing.T) {
	h, _ := telemetryHarness(t, true)
	h.e.Telemetry.Health = func(context.Context, string) error { return errors.New("refused") }
	if err := h.e.Start(context.Background(), "t0", ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.out.String(), "warning: Grafana did not answer") {
		t.Fatalf("out %q", h.out.String())
	}
}

func TestOldStateStillLoads(t *testing.T) {
	h := newHarness(t)
	old := `{"active":{"ctx":{"lab":"t0","name":"mira-t0","context":"ctx","started":"2026-01-01T00:00:00Z"}}}`
	if err := os.WriteFile(h.e.Store.Path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := h.e.Store.Load()
	if err != nil || st.Active["ctx"].Telemetry {
		t.Fatalf("%v %+v", err, st)
	}
}

func TestTelemetryFailureDoesNotKillStartOrReset(t *testing.T) {
	h, _ := telemetryHarness(t, true)
	ctx := context.Background()
	h.e.Telemetry.Generate = func([]byte) (map[string][]byte, error) { return nil, errors.New("boom") }
	if err := h.e.Start(ctx, "t0", ""); err != nil {
		t.Fatalf("start: %v", err)
	}
	if hasTelemetryNodes(h.clab.topos[0]) || !strings.Contains(h.out.String(), "continuing without telemetry") {
		t.Fatalf("expected a plain lab and a warning: %q\n%s", h.out.String(), h.clab.topos[0])
	}
	if st, _ := h.e.Store.Load(); st.Active["colima-mira"].Telemetry {
		t.Fatal("state says telemetry is on")
	}

	// Reset of a telemetry lab whose injection now fails still brings the lab back, with telemetry off.
	if err := h.e.Stop(ctx, false); err != nil {
		t.Fatal(err)
	}
	h.e.Telemetry.Generate = nil
	if err := h.e.Start(ctx, "t0", ""); err != nil {
		t.Fatal(err)
	}
	h.e.Telemetry.Generate = func([]byte) (map[string][]byte, error) { return nil, errors.New("boom") }
	n := len(h.clab.topos)
	if err := h.e.Reset(ctx); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if len(h.clab.topos) != n+1 || hasTelemetryNodes(h.clab.topos[n]) {
		t.Fatalf("reset must redeploy without telemetry")
	}
	if st, _ := h.e.Store.Load(); st.Active["colima-mira"].Telemetry || st.Active["colima-mira"].GrafanaURL != "" {
		t.Fatal("state not updated after fallback")
	}
}

func TestResetUsesNewInjectURL(t *testing.T) {
	h, _ := telemetryHarness(t, true)
	ctx := context.Background()
	if err := h.e.Start(ctx, "t0", ""); err != nil {
		t.Fatal(err)
	}
	h.e.Telemetry.Getenv = func(k string) string {
		if k == "MIRA_GRAFANA_PORT" {
			return "14444"
		}
		return ""
	}
	if err := h.e.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := h.e.Store.Load(); st.Active["colima-mira"].GrafanaURL != "http://127.0.0.1:14444" {
		t.Fatalf("url %q", st.Active["colima-mira"].GrafanaURL)
	}
}

func TestStartLabOptsOutOfTelemetry(t *testing.T) {
	h, probed := telemetryHarness(t, true)
	off := false
	h.e.Labs[0].Telemetry = &off
	defer func() { h.e.Labs[0].Telemetry = nil }()
	if err := h.e.Start(context.Background(), "t0", ""); err != nil {
		t.Fatal(err)
	}
	if hasTelemetryNodes(h.clab.topos[0]) || len(*probed) != 0 || strings.Contains(h.out.String(), "Grafana") {
		t.Fatalf("telemetry injected into a lab with telemetry: false:\n%s", h.clab.topos[0])
	}
	st, _ := h.e.Store.Load()
	if a := st.Active["colima-mira"]; a.Telemetry || a.GrafanaURL != "" {
		t.Fatalf("state %+v", a)
	}
}

// courseHarness is telemetryHarness over the labs of a test course.
func courseHarness(t *testing.T, id string, exporters []string) *harness {
	t.Helper()
	h, _ := telemetryHarness(t, true)
	ls, err := labspec.LoadCourse(os.DirFS("../../testdata/courses/"+id+"/labs"), id)
	if err != nil {
		t.Fatal(err)
	}
	h.e.Labs, h.e.Course = ls, id
	h.e.Telemetry.Exporters, h.e.Telemetry.HostImage = exporters, "r/x:1"
	return h
}

func TestStartHostOnlyInjectsExporter(t *testing.T) {
	h := courseHarness(t, "hostonly", []string{"host"})
	if err := h.e.Start(context.Background(), "m1-observe", ""); err != nil {
		t.Fatal(err)
	}
	topo := h.clab.topos[0]
	if !hasTelemetryNodes(topo) || !strings.Contains(topo, "\n    mira-host-exporter:\n") || !strings.Contains(topo, "image: r/x:1") {
		t.Fatalf("topology lacks the exporter:\n%s\n%s", topo, h.out.String())
	}
	st, _ := h.e.Store.Load()
	dir := h.e.activeDir(st.Active["colima-mira"])
	if _, err := os.Stat(filepath.Join(dir, "telemetry/grafana/dashboards/topology.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("topology dashboard without swd: %v", err)
	}
}

func TestStartSwdKeepsTopologyDashboard(t *testing.T) {
	for _, exporters := range [][]string{nil, {"host", "swd"}} {
		h := courseHarness(t, "hostonly", exporters)
		if err := h.e.Start(context.Background(), "m1-observe", ""); err != nil {
			t.Fatal(err)
		}
		st, _ := h.e.Store.Load()
		dir := h.e.activeDir(st.Active["colima-mira"])
		if _, err := os.Stat(filepath.Join(dir, "telemetry/grafana/dashboards/topology.json")); err != nil {
			t.Errorf("%v: %v\n%s", exporters, err, h.out.String())
		}
		if got := strings.Contains(h.clab.topos[0], "mira-host-exporter"); got != (exporters != nil) {
			t.Errorf("%v: exporter node %v", exporters, got)
		}
	}
}

func TestStartV020TopologyUnchanged(t *testing.T) {
	h := courseHarness(t, "v020", nil)
	if err := h.e.Start(context.Background(), "m1-hello", ""); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("../../testdata/courses/v020/labs/m1-hello/m1-hello.clab.yml")
	if err != nil {
		t.Fatal(err)
	}
	// Extraction only renames the lab; telemetry: false means nothing else is touched.
	if h.clab.topos[0] != strings.Replace(string(src), "name: m1-hello", "name: mira-v020-m1-hello", 1) {
		t.Fatalf("topology changed:\n%s", h.clab.topos[0])
	}
}
