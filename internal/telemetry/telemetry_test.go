// SPDX-License-Identifier: Apache-2.0

package telemetry

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"

	"gopkg.in/yaml.v3"
)

var update = flag.Bool("update", false, "rewrite the golden files")

const labsDir = "testdata/labs"

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(got) {
		t.Errorf("%s differs from golden (run with -update):\n%s", name, got)
	}
}

func TestGolden(t *testing.T) {
	for _, id := range []string{"m3-pfc-lossless", "m5-ecn-dcqcn"} {
		t.Run(id, func(t *testing.T) {
			src, err := os.ReadFile(filepath.Join(labsDir, id, id+".clab.yml"))
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, id+".clab.yml"), src, 0o644); err != nil {
				t.Fatal(err)
			}
			dash := fstest.MapFS{"fabric.json": {Data: []byte(`{"uid":"fabric"}`)}, "notes.txt": {Data: []byte("skip")}}
			res, err := Inject(Options{Dir: dir, Topology: id + ".clab.yml", Lab: "mira-" + id, Context: "colima-mira",
				Dashboards: dash, Generate: func([]byte) (map[string][]byte, error) {
					return map[string][]byte{"topology.json": []byte(`{"uid":"topology"}`)}, nil
				}})
			if err != nil {
				t.Fatal(err)
			}
			if res.URL != "http://127.0.0.1:13000" {
				t.Errorf("url %s", res.URL)
			}
			for rel, g := range map[string]string{
				id + ".clab.yml":       id + "/topology.golden",
				"telemetry/scrape.yml": id + "/scrape.golden",
				"telemetry/grafana/provisioning/datasources/mira-vm.yml": id + "/datasource.golden",
				"telemetry/grafana/provisioning/dashboards/mira.yml":     id + "/provider.golden",
			} {
				b, err := os.ReadFile(filepath.Join(dir, rel))
				if err != nil {
					t.Fatal(err)
				}
				golden(t, g, b)
			}
			for _, rel := range []string{"fabric.json", "topology.json"} {
				fi, err := os.Stat(filepath.Join(dir, "telemetry/grafana/dashboards", rel))
				if err != nil {
					t.Fatal(err)
				}
				if fi.Mode().Perm()&0o044 != 0o044 {
					t.Errorf("%s not world-readable: %v", rel, fi.Mode())
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "telemetry/grafana/dashboards/notes.txt")); err == nil {
				t.Error("non-json file copied")
			}
		})
	}
}

func TestPort(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for _, c := range []struct {
		ctx  string
		env  map[string]string
		want int
		err  bool
	}{
		{"colima-mira", nil, 13000, false},
		{"colima-mira-amd64", nil, 13001, false},
		{"colima-mira-lab", nil, 13010, false},
		{"colima-mira-lab-amd64", nil, 13011, false},
		{"", nil, 13002, false},
		{"other", nil, 13002, false},
		{"colima-mira", map[string]string{"MIRA_GRAFANA_PORT": "14000"}, 14000, false},
		{"colima-mira", map[string]string{"MIRA_GRAFANA_PORT": "x"}, 0, true},
		{"colima-mira", map[string]string{"MIRA_GRAFANA_PORT": "70000"}, 0, true},
	} {
		got, err := Port(c.ctx, env(c.env))
		if (err != nil) != c.err || got != c.want {
			t.Errorf("Port(%q,%v) = %d, %v", c.ctx, c.env, got, err)
		}
	}
}

func TestAppendNodesRejectsClash(t *testing.T) {
	_, _, err := AppendNodes([]byte("name: x\ntopology:\n  nodes:\n    vm:\n      image: a\n"), 13000)
	if err == nil || !strings.Contains(err.Error(), "already has a node") {
		t.Fatalf("err = %v", err)
	}
}

func TestResolveImageClabWay(t *testing.T) {
	topo := `name: x
topology:
  defaults:
    kind: linux
  kinds:
    linux:
      image: mira-host:dev
  groups:
    sw:
      image: ghcr.io/x/mira-switch:1
  nodes:
    h1: {}
    s1: {group: sw}
    s2: {image: mira-switch:2}
    o1: {image: other:1}
`
	_, targets, err := AppendNodes([]byte(topo), 13000)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, tg := range targets {
		got[tg.Node] = tg.Port
	}
	want := map[string]int{"h1": HostPort, "s1": SwitchPort, "s2": SwitchPort}
	if len(got) != len(want) {
		t.Fatalf("targets %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: port %d, want %d", k, got[k], v)
		}
	}
}

func TestPrefixRejected(t *testing.T) {
	for _, p := range []string{`prefix: ""`, `prefix: foo`} {
		topo := "name: x\n" + p + "\ntopology:\n  nodes:\n    h1: {image: mira-host}\n"
		if _, _, err := AppendNodes([]byte(topo), 13000); err == nil || !strings.Contains(err.Error(), "prefix") {
			t.Errorf("%s: err %v", p, err)
		}
	}
	topo := "name: x\nprefix: clab\ntopology:\n  nodes:\n    h1: {image: mira-host}\n"
	if _, _, err := AppendNodes([]byte(topo), 13000); err != nil {
		t.Errorf("prefix clab: %v", err)
	}
}

func TestInjectWarnsWithoutTargetsAndSurvivesUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "t.clab.yml"), []byte("name: x\ntopology:\n  nodes:\n    a: {image: alpine}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Inject(Options{Dir: dir, Topology: "t.clab.yml", Lab: "x", Context: "c"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 1 {
		t.Errorf("warnings %v", res.Warnings)
	}
	for _, rel := range []string{"telemetry", "telemetry/grafana/provisioning/datasources", "telemetry/scrape.yml", "t.clab.yml"} {
		fi, err := os.Stat(filepath.Join(dir, rel))
		if err != nil {
			t.Fatal(err)
		}
		want := os.FileMode(0o644)
		if fi.IsDir() {
			want = 0o755
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s mode %v, want %v", rel, fi.Mode().Perm(), want)
		}
	}
}

// injectFile copies the topology at src into a temp dir, injects it and returns the dir and the result.
func injectFile(t *testing.T, src string, o Options) (string, Result) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	o.Dir, o.Topology = t.TempDir(), filepath.Base(src)
	if err := os.WriteFile(filepath.Join(o.Dir, o.Topology), data, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Inject(o)
	if err != nil {
		t.Fatal(err)
	}
	return o.Dir, res
}

func read(t *testing.T, p ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(p...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInjectLegacyUnchanged(t *testing.T) {
	id := "m3-pfc-lossless"
	dir, res := injectFile(t, filepath.Join(labsDir, id, id+".clab.yml"),
		Options{Lab: "mira-" + id, Context: "colima-mira", Exporters: nil, HostImage: "r/x:1"})
	if len(res.Warnings) != 0 {
		t.Errorf("warnings %v", res.Warnings)
	}
	for rel, g := range map[string]string{
		id + ".clab.yml":       id + "/topology.golden",
		"telemetry/scrape.yml": id + "/scrape.golden",
		"telemetry/grafana/provisioning/datasources/mira-vm.yml": id + "/datasource.golden",
		"telemetry/grafana/provisioning/dashboards/mira.yml":     id + "/provider.golden",
	} {
		if got, want := read(t, dir, rel), read(t, "testdata", g); got != want {
			t.Errorf("%s differs from %s:\n%s", rel, g, got)
		}
	}
}

const hostOnly = "../../testdata/courses/hostonly"

func hostOnlyOptions(exporters ...string) Options {
	return Options{Lab: "mira-hostonly-m1-observe", Context: "colima-mira-lab", Exporters: exporters, HostImage: "r/x:1",
		Dashboards: os.DirFS(hostOnly + "/dashboards"), PortSpeed: "200"}
}

func TestInjectHost(t *testing.T) {
	o := hostOnlyOptions("host")
	o.Dashboards = fstest.MapFS{
		"cpu-overview.json": {Data: []byte(read(t, hostOnly, "dashboards", "cpu-overview.json"))},
		"rate.json":         {Data: []byte(`{"expr":"x / 1000000000","max":1000}`)},
	}
	dir, res := injectFile(t, hostOnly+"/labs/m1-observe/m1-observe.clab.yml", o)
	if len(res.Warnings) != 0 || res.Port != 13010 {
		t.Errorf("result %+v", res)
	}
	topo := read(t, dir, "m1-observe.clab.yml")
	var doc struct {
		Topology struct {
			Nodes map[string]struct {
				Kind  string
				Image string
				Binds []string
			}
		}
	}
	if err := yaml.Unmarshal([]byte(topo), &doc); err != nil {
		t.Fatal(err)
	}
	n := doc.Topology.Nodes[HostNode]
	if n.Image != "r/x:1" || !slices.Equal(n.Binds, []string{"/proc:/host/proc:ro", "/sys:/host/sys:ro"}) {
		t.Errorf("exporter node %+v\n%s", n, topo)
	}
	// containerlab rejects a node without a kind, and this topology has no defaults.kind.
	for _, name := range []string{HostNode, "vm", "grafana"} {
		if k := doc.Topology.Nodes[name].Kind; k != "linux" {
			t.Errorf("node %s: kind %q", name, k)
		}
	}
	if strings.Contains(topo, "ports:\n") && strings.Contains(topo, "9102:") {
		t.Errorf("the exporter port must not be published:\n%s", topo)
	}
	scrape := read(t, dir, "telemetry/scrape.yml")
	for _, want := range []string{"job_name: host\n", `targets: ["clab-mira-hostonly-m1-observe-mira-host-exporter:9102"]`} {
		if !strings.Contains(scrape, want) {
			t.Errorf("scrape.yml lacks %q:\n%s", want, scrape)
		}
	}
	if strings.Contains(scrape, "job_name: mira-") {
		t.Errorf("legacy job without swd:\n%s", scrape)
	}
	dash := filepath.Join(dir, "telemetry/grafana/dashboards")
	for name, f := range o.Dashboards.(fstest.MapFS) {
		if got := read(t, dash, name); got != string(f.Data) {
			t.Errorf("%s rewritten:\n%s", name, got)
		}
	}
	if _, err := os.Stat(filepath.Join(dash, "topology.json")); err == nil {
		t.Error("topology.json written")
	}
}

func TestInjectHostAndSwd(t *testing.T) {
	dir, res := injectFile(t, filepath.Join(labsDir, "m3-pfc-lossless", "m3-pfc-lossless.clab.yml"),
		Options{Lab: "x", Context: "c", Exporters: []string{"host", "swd"}, HostImage: "r/x:1"})
	if len(res.Warnings) != 0 {
		t.Errorf("warnings %v", res.Warnings)
	}
	scrape := read(t, dir, "telemetry/scrape.yml")
	for _, want := range []string{"job_name: mira-switch\n", "job_name: mira-host\n", "job_name: host\n"} {
		if !strings.Contains(scrape, want) {
			t.Errorf("scrape.yml lacks %q:\n%s", want, scrape)
		}
	}
}

func TestInjectHostRejectsClash(t *testing.T) {
	dir := t.TempDir()
	topo := "name: x\ntopology:\n  nodes:\n    " + HostNode + ": {image: alpine}\n"
	if err := os.WriteFile(filepath.Join(dir, "t.clab.yml"), []byte(topo), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Inject(Options{Dir: dir, Topology: "t.clab.yml", Lab: "x", Exporters: []string{"host"}, HostImage: "r/x:1"})
	if err == nil || !strings.Contains(err.Error(), "already has a node") {
		t.Fatalf("err = %v", err)
	}
}

func TestHostExporterImage(t *testing.T) {
	const repo = "ghcr.io/mirastacklabs-ai/mira-host-exporter:"
	for _, c := range []struct{ version, env, want string }{
		{"v0.3.0", "r/x:1", "r/x:1"},
		{"v0.3.0", "", repo + "0.3.0"},
		{"0.3.0", "", repo + "0.3.0"},
		{"dev", "", repo + "latest"},
		{"v0.3.0-2-gabc", "", repo + "latest"},
		{"0.3.1-SNAPSHOT-deb60c9", "", repo + "latest"},
	} {
		got := HostExporterImage(c.version, func(k string) string {
			if k == "MIRA_HOST_EXPORTER_IMAGE" {
				return c.env
			}
			return ""
		})
		if got != c.want {
			t.Errorf("HostExporterImage(%q, %q) = %q, want %q", c.version, c.env, got, c.want)
		}
	}
}

func TestLegacyNodeKindOnlyWithoutDefault(t *testing.T) {
	for topo, want := range map[string]int{
		"name: x\ntopology:\n  nodes:\n    a: {kind: linux, image: alpine}\n":                              2,
		"name: x\ntopology:\n  defaults: {kind: linux}\n  nodes:\n    a: {image: alpine}\n":                0,
		"name: x\ntopology:\n  defaults: {image: alpine}\n  nodes:\n    a: {kind: linux, image: alpine}\n": 2,
	} {
		out, _, err := AppendNodes([]byte(topo), 13000)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Topology struct {
				Nodes map[string]struct{ Kind string }
			}
		}
		if err := yaml.Unmarshal(out, &doc); err != nil {
			t.Fatal(err)
		}
		got := 0
		for _, n := range []string{"vm", "grafana"} {
			if doc.Topology.Nodes[n].Kind == "linux" {
				got++
			}
		}
		if got != want {
			t.Errorf("%d nodes with a kind, want %d:\n%s", got, want, out)
		}
	}
}

func TestHostSidecarIsolation(t *testing.T) {
	inject := func(t *testing.T, head string) (string, error) {
		t.Helper()
		dir := t.TempDir()
		topo := "name: x\ntopology:\n" + head + "  nodes:\n    a: {kind: linux, image: alpine}\n"
		if err := os.WriteFile(filepath.Join(dir, "t.clab.yml"), []byte(topo), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Inject(Options{Dir: dir, Topology: "t.clab.yml", Lab: "x", Exporters: []string{"host"}, HostImage: "r/x:1"}); err != nil {
			return "", err
		}
		return read(t, dir, "t.clab.yml"), nil
	}
	for name, c := range map[string]struct{ head, want string }{
		"default ports": {"  defaults:\n    ports: [\"9102:9102\"]\n", "topology.defaults.ports"},
		"kind ports":    {"  kinds:\n    linux:\n      ports: [\"9102:9102\"]\n", "topology.kinds.linux.ports"},
		"default binds": {"  defaults:\n    binds: [\"/tmp:/x\"]\n", "topology.defaults.binds"},
		"network mode":  {"  defaults:\n    network-mode: host\n", "topology.defaults.network-mode"},
		"kind network":  {"  kinds:\n    linux:\n      network-mode: host\n", "topology.kinds.linux.network-mode"},
		"group ports":   {"  defaults: {group: g}\n  groups:\n    g:\n      ports: [\"9102:9102\"]\n", "topology.groups.g.ports"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := inject(t, c.head); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %s", err, c.want)
			}
		})
	}
	// cmd is overridden by the sidecar's own, so a course may set a default.
	out, err := inject(t, "  defaults: {cmd: sleep infinity}\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "cmd: --listen=:9102") {
		t.Errorf("sidecar has no cmd of its own:\n%s", out)
	}
}
