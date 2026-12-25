// SPDX-License-Identifier: Apache-2.0

package hostexporter

import (
	"context"
	"flag"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite golden files")

var sources = []string{"stat", "loadavg", "meminfo", "pressure", "diskstats", "netdev", "cgroup"}

func fixtureConfig() Config {
	return Config{ProcRoot: "testdata/proc", SysRoot: "testdata/sys", Timeout: time.Second}
}

func collect(c Config) string { return string(Collect(context.Background(), c)) }

// copyFixture copies one fixture tree into a temp dir, so a test can break it.
func copyFixture(t *testing.T, name string) string {
	t.Helper()
	d := t.TempDir()
	if err := os.CopyFS(d, os.DirFS(filepath.Join("testdata", name))); err != nil {
		t.Fatal(err)
	}
	return d
}

func wantUp(t *testing.T, out string, down ...string) {
	t.Helper()
	for _, s := range sources {
		v := "1"
		for _, d := range down {
			if d == s {
				v = "0"
			}
		}
		if line := `mira_host_source_up{source="` + s + `"} ` + v + "\n"; !strings.Contains(out, line) {
			t.Errorf("missing %q", line)
		}
	}
}

func TestCollectGolden(t *testing.T) {
	got := collect(fixtureConfig())
	golden := filepath.Join("testdata", "golden.txt")
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil { //nolint:gosec // fixture
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("output differs from golden:\n%s", got)
	}
}

func TestCollectFamilies(t *testing.T) {
	out := collect(fixtureConfig())
	for _, f := range strings.Fields(`cpu_seconds_total context_switches_total forks_total procs_running procs_blocked
		load1 load5 load15 memory_bytes pressure_seconds_total disk_read_bytes_total disk_written_bytes_total
		disk_io_seconds_total net_receive_bytes_total net_receive_packets_total net_receive_drops_total
		net_transmit_bytes_total net_transmit_packets_total net_transmit_drops_total source_up`) {
		checkFamily(t, out, "mira_host_"+f)
	}
	for _, f := range []string{"cpu_usage_seconds_total", "cpu_throttled_seconds_total", "memory_bytes", "pressure_seconds_total"} {
		checkFamily(t, out, "mira_cgroup_"+f)
	}
	wantUp(t, out)
}

func checkFamily(t *testing.T, out, name string) {
	t.Helper()
	typ := "gauge"
	if strings.HasSuffix(name, "_total") {
		typ = "counter"
	}
	if !strings.Contains(out, "# TYPE "+name+" "+typ+"\n") {
		t.Errorf("no %s TYPE for %s", typ, name)
	}
	if !strings.Contains(out, "\n"+name+"{") && !strings.Contains(out, "\n"+name+" ") {
		t.Errorf("no sample for %s", name)
	}
}

func TestCollectMissingPSI(t *testing.T) {
	c := fixtureConfig()
	c.ProcRoot = copyFixture(t, "proc")
	if err := os.RemoveAll(filepath.Join(c.ProcRoot, "pressure")); err != nil {
		t.Fatal(err)
	}
	out := collect(c)
	if strings.Contains(out, "mira_host_pressure_seconds_total") {
		t.Error("pressure family present without /proc/pressure")
	}
	wantUp(t, out, "pressure")
}

func TestCollectCgroupScopesOnly(t *testing.T) {
	out := collect(fixtureConfig())
	got := map[string]bool{}
	for _, m := range regexp.MustCompile(`container="([^"]*)"`).FindAllStringSubmatch(out, -1) {
		got[m[1]] = true
	}
	if len(got) != 2 || !got["ad02729cd133"] || !got["02fdfe2b3323"] {
		t.Errorf("containers = %v, want the two docker scopes", got)
	}

	c := fixtureConfig()
	c.SysRoot = copyFixture(t, "sys")
	// cgroup v1: no cgroup.controllers at the root.
	if err := os.Remove(filepath.Join(c.SysRoot, "fs/cgroup/cgroup.controllers")); err != nil {
		t.Fatal(err)
	}
	out = collect(c)
	if strings.Contains(out, "mira_cgroup_") {
		t.Error("cgroup series on a cgroup v1 layout")
	}
	wantUp(t, out, "cgroup")
}

// A container that loses a file (controller off, or exiting) only loses those series.
func TestCollectCgroupPartialContainer(t *testing.T) {
	c := fixtureConfig()
	c.SysRoot = copyFixture(t, "sys")
	err := fs.WalkDir(os.DirFS(c.SysRoot), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "memory.current" {
			return os.Remove(filepath.Join(c.SysRoot, p))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	out := collect(c)
	if strings.Contains(out, "mira_cgroup_memory_bytes") || !strings.Contains(out, "mira_cgroup_cpu_usage_seconds_total{") {
		t.Errorf("unexpected cgroup series:\n%s", out)
	}
	wantUp(t, out)
}

func TestCollectTimeout(t *testing.T) {
	c := fixtureConfig()
	c.ProcRoot = copyFixture(t, "proc")
	c.Timeout = 200 * time.Millisecond
	stat := filepath.Join(c.ProcRoot, "stat")
	if err := os.Remove(stat); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(stat, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // release the reader still blocked in open
		if f, err := os.OpenFile(stat, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	})
	start := time.Now()
	out := collect(c)
	if d := time.Since(start); d > c.Timeout+200*time.Millisecond {
		t.Errorf("Collect took %v", d)
	}
	wantUp(t, out, "stat")
}

func TestDiskSkipsLoopAndRam(t *testing.T) {
	out := collect(fixtureConfig())
	if !strings.Contains(out, `device="vda"`) {
		t.Error("vda missing")
	}
	if strings.Contains(out, `device="loop`) || strings.Contains(out, `device="ram`) {
		t.Error("loop/ram devices exported")
	}
}

func TestHandler(t *testing.T) {
	h := Handler(fixtureConfig())
	for _, tc := range []struct {
		method, path string
		code         int
	}{
		{http.MethodGet, "/metrics", 200},
		{http.MethodHead, "/metrics", 200},
		{http.MethodPost, "/metrics", 405},
		{http.MethodGet, "/", 404},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.code {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.path, w.Code, tc.code)
		}
	}
}

func TestCollectOversizedFile(t *testing.T) {
	c := fixtureConfig()
	c.ProcRoot = copyFixture(t, "proc")
	// Valid at the start, so only the size can fail it.
	big := "0.00 0.01 0.07 1/509 1\n" + strings.Repeat("x", maxReply)
	if err := os.WriteFile(filepath.Join(c.ProcRoot, "loadavg"), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	out := collect(c)
	if strings.Contains(out, "mira_host_load1") {
		t.Error("series from a truncated file")
	}
	wantUp(t, out, "loadavg")
}

// veth pairs churn with every deploy; bridges, NICs and lo stay.
func TestNetdevSkipsVeth(t *testing.T) {
	out := collect(fixtureConfig())
	if strings.Contains(out, `dev="veth`) {
		t.Error("veth exported")
	}
	for _, d := range []string{"br-0ed6f960ec2f", "eth0", "lo"} {
		if !strings.Contains(out, `dev="`+d+`"`) {
			t.Errorf("%s missing", d)
		}
	}
}
