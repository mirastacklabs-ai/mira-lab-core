// SPDX-License-Identifier: Apache-2.0

package hostexporter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxReply bounds what is read from any one file.
const maxReply = 1 << 20

const (
	userHZ     = 100 // unit of /proc/stat times
	sectorSize = 512 // unit of /proc/diskstats sectors, whatever the device's own sector size
)

// Config names every external input, so tests can point them at fixtures.
type Config struct {
	ProcRoot string        // root of the host's /proc
	SysRoot  string        // root of the host's /sys
	Timeout  time.Duration // per-source budget, capped at 1 s
}

// DefaultConfig is the in-container layout.
func DefaultConfig() Config {
	return Config{ProcRoot: "/host/proc", SysRoot: "/host/sys", Timeout: time.Second}
}

func (c Config) timeout() time.Duration {
	if c.Timeout <= 0 || c.Timeout > time.Second {
		return time.Second
	}
	return c.Timeout
}

// Handler serves GET /metrics; every other path is 404.
func Handler(c Config) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write(Collect(r.Context(), c))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) })
	return mux
}

// Collect reads all sources concurrently (only for the duration of the scrape) and renders the text format.
// A failed source only turns its source_up to 0.
func Collect(ctx context.Context, c Config) []byte {
	type src struct {
		name string
		fn   func(context.Context, Config, *registry) error
	}
	srcs := []src{
		{"stat", collectStat}, {"loadavg", collectLoadavg}, {"meminfo", collectMeminfo}, {"pressure", collectPressure},
		{"diskstats", collectDiskstats}, {"netdev", collectNetdev}, {"cgroup", collectCgroup},
	}
	regs := make([]*registry, len(srcs))
	errs := make([]error, len(srcs))
	var wg sync.WaitGroup
	for i, s := range srcs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sctx, cancel := context.WithTimeout(ctx, c.timeout())
			defer cancel()
			// The source runs in its own goroutine with its own registry, so a read that hangs (sysfs ignores
			// ctx) cannot block the scrape past the budget: on timeout the result is dropped, never shared.
			type res struct {
				reg *registry
				err error
			}
			ch := make(chan res, 1)
			go func() {
				r := newRegistry()
				ch <- res{r, s.fn(sctx, c, r)}
			}()
			select {
			case r := <-ch:
				regs[i], errs[i] = r.reg, r.err
			case <-sctx.Done():
				regs[i], errs[i] = newRegistry(), sctx.Err()
			}
		}()
	}
	wg.Wait()
	out := newRegistry()
	for i, s := range srcs {
		up := "1"
		if errs[i] != nil {
			up = "0"
		} else {
			for n, f := range regs[i].fams {
				out.fams[n] = f
			}
		}
		out.add("mira_host_source_up", "gauge", "1 if the source was read in this scrape, else 0.", up, "source", s.name)
	}
	return out.render()
}

func readFile(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // fixed names under the configured roots
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxReply+1))
	if err == nil && len(b) > maxReply {
		err = fmt.Errorf("%s: larger than %d bytes", path, maxReply)
	}
	return string(b), err
}

func formatFloat(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func formatUint(v uint64) string { return strconv.FormatUint(v, 10) }

// parseUints parses every field as an unsigned number.
func parseUints(fields []string) ([]uint64, error) {
	out := make([]uint64, len(fields))
	for i, f := range fields {
		v, err := strconv.ParseUint(f, 10, 64)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// ---- /proc/stat ----

var cpuModes = []string{"user", "nice", "system", "idle", "iowait", "irq", "softirq", "steal"}

func collectStat(_ context.Context, c Config, r *registry) error {
	s, err := readFile(filepath.Join(c.ProcRoot, "stat"))
	if err != nil {
		return err
	}
	scalars := map[string]struct{ name, typ, help string }{
		"ctxt":          {"mira_host_context_switches_total", "counter", "Context switches since boot."},
		"processes":     {"mira_host_forks_total", "counter", "Processes and threads created since boot."},
		"procs_running": {"mira_host_procs_running", "gauge", "Tasks that are running or runnable."},
		"procs_blocked": {"mira_host_procs_blocked", "gauge", "Tasks blocked waiting for I/O."},
	}
	cpus, found := 0, 0
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if m, ok := scalars[f[0]]; ok {
			v, err := strconv.ParseUint(f[1], 10, 64)
			if err != nil {
				return fmt.Errorf("stat %s: %w", f[0], err)
			}
			r.add(m.name, m.typ, m.help, formatUint(v))
			found++
			continue
		}
		// Per-CPU lines only: the "cpu" total is the sum of them.
		cpu, ok := strings.CutPrefix(f[0], "cpu")
		if !ok || cpu == "" {
			continue
		}
		v, err := parseUints(f[1:])
		if err != nil {
			return fmt.Errorf("stat %s: %w", f[0], err)
		}
		for i, mode := range cpuModes[:min(len(cpuModes), len(v))] {
			r.add("mira_host_cpu_seconds_total", "counter", "CPU time per mode.",
				formatFloat(float64(v[i])/userHZ), "cpu", cpu, "mode", mode)
		}
		cpus++
	}
	if cpus == 0 || found != len(scalars) {
		return errors.New("stat: incomplete")
	}
	return nil
}

// ---- /proc/loadavg ----

func collectLoadavg(_ context.Context, c Config, r *registry) error {
	s, err := readFile(filepath.Join(c.ProcRoot, "loadavg"))
	if err != nil {
		return err
	}
	f := strings.Fields(s)
	if len(f) < 3 {
		return errors.New("loadavg: short")
	}
	for i, m := range []string{"1", "5", "15"} {
		v, err := strconv.ParseFloat(f[i], 64)
		if err != nil {
			return fmt.Errorf("loadavg: %w", err)
		}
		r.add("mira_host_load"+m, "gauge", m+" minute load average.", formatFloat(v))
	}
	return nil
}

// ---- /proc/meminfo ----

var memFields = map[string]bool{
	"MemTotal": true, "MemFree": true, "MemAvailable": true, "Buffers": true, "Cached": true,
	"SwapTotal": true, "SwapFree": true, "Dirty": true,
}

func collectMeminfo(_ context.Context, c Config, r *registry) error {
	s, err := readFile(filepath.Join(c.ProcRoot, "meminfo"))
	if err != nil {
		return err
	}
	n := 0
	for line := range strings.Lines(s) {
		name, rest, _ := strings.Cut(line, ":")
		f := strings.Fields(rest)
		if !memFields[name] || len(f) == 0 {
			continue
		}
		v, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil {
			return fmt.Errorf("meminfo %s: %w", name, err)
		}
		r.add("mira_host_memory_bytes", "gauge", "Memory by /proc/meminfo field.", formatUint(v*1024), "field", name)
		n++
	}
	if n == 0 {
		return errors.New("meminfo: no known field")
	}
	return nil
}

// ---- pressure stall information ----

var resources = []string{"cpu", "memory", "io"}

// pressure reads one PSI file and returns the stalled seconds per kind (some, full).
func pressure(path string) (map[string]string, error) {
	s, err := readFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) == 0 || (f[0] != "some" && f[0] != "full") {
			continue
		}
		for _, kv := range f[1:] {
			if t, ok := strings.CutPrefix(kv, "total="); ok {
				v, err := strconv.ParseUint(t, 10, 64)
				if err != nil {
					return nil, err
				}
				out[f[0]] = formatFloat(float64(v) / 1e6)
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("pressure: no totals")
	}
	return out, nil
}

func collectPressure(_ context.Context, c Config, r *registry) error {
	for _, res := range resources {
		p, err := pressure(filepath.Join(c.ProcRoot, "pressure", res))
		if err != nil {
			return err
		}
		for kind, v := range p {
			r.add("mira_host_pressure_seconds_total", "counter", "Time stalled on a resource (PSI).", v,
				"resource", res, "kind", kind)
		}
	}
	return nil
}

// ---- /proc/diskstats ----

func collectDiskstats(_ context.Context, c Config, r *registry) error {
	s, err := readFile(filepath.Join(c.ProcRoot, "diskstats"))
	if err != nil {
		return err
	}
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) < 14 || strings.HasPrefix(f[2], "loop") || strings.HasPrefix(f[2], "ram") {
			continue
		}
		v, err := parseUints(f[3:14])
		if err != nil {
			return fmt.Errorf("diskstats %s: %w", f[2], err)
		}
		r.add("mira_host_disk_read_bytes_total", "counter", "Bytes read from the device.",
			formatUint(v[2]*sectorSize), "device", f[2])
		r.add("mira_host_disk_written_bytes_total", "counter", "Bytes written to the device.",
			formatUint(v[6]*sectorSize), "device", f[2])
		r.add("mira_host_disk_io_seconds_total", "counter", "Time the device had I/O in progress.",
			formatFloat(float64(v[9])/1000), "device", f[2])
	}
	return nil
}

// ---- /proc/1/net/dev ----

func collectNetdev(_ context.Context, c Config, r *registry) error {
	// PID 1's view is the VM's network namespace; <proc>/net/dev would be the exporter's own.
	s, err := readFile(filepath.Join(c.ProcRoot, "1/net/dev"))
	if err != nil {
		return err
	}
	cols := []struct {
		i         int
		dir, what string
	}{
		{0, "receive", "bytes"},
		{1, "receive", "packets"},
		{3, "receive", "drops"},
		{8, "transmit", "bytes"},
		{9, "transmit", "packets"},
		{11, "transmit", "drops"},
	}
	n := 0
	for line := range strings.Lines(s) {
		dev, rest, ok := strings.Cut(line, ":")
		if !ok { // the two header lines
			continue
		}
		dev = strings.TrimSpace(dev)
		if strings.HasPrefix(dev, "veth") { // one per container, renamed on every deploy
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 16 {
			return fmt.Errorf("netdev %s: short line", dev)
		}
		v, err := parseUints(f[:16])
		if err != nil {
			return fmt.Errorf("netdev %s: %w", dev, err)
		}
		for _, col := range cols {
			r.add("mira_host_net_"+col.dir+"_"+col.what+"_total", "counter",
				"Interface "+col.dir+" "+col.what+".", formatUint(v[col.i]), "dev", dev)
		}
		n++
	}
	if n == 0 {
		return errors.New("netdev: no interface")
	}
	return nil
}

// ---- cgroup v2 ----

var (
	scopeName = regexp.MustCompile(`^docker-([0-9a-f]{64})\.scope$`) // systemd cgroup driver
	hexID     = regexp.MustCompile(`^[0-9a-f]{64}$`)                 // cgroupfs driver: docker/<id>
)

// containerID returns the short id of a container's cgroup directory, or "".
func containerID(path string) string {
	name := filepath.Base(path)
	if m := scopeName.FindStringSubmatch(name); m != nil {
		return m[1][:12]
	}
	if filepath.Base(filepath.Dir(path)) == "docker" && hexID.MatchString(name) {
		return name[:12]
	}
	return ""
}

func collectCgroup(ctx context.Context, c Config, r *registry) error {
	root := filepath.Join(c.SysRoot, "fs/cgroup")
	if _, err := os.Stat(filepath.Join(root, "cgroup.controllers")); err != nil {
		return fmt.Errorf("not cgroup v2: %w", err)
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if path == root {
				return err
			}
			return nil // a cgroup removed during the walk
		}
		if !d.IsDir() {
			return nil
		}
		id := containerID(path)
		if id == "" {
			return nil
		}
		addContainer(r, path, id)
		return fs.SkipDir
	})
}

// addContainer adds what is readable: a controller may be off, or the container may be exiting.
func addContainer(r *registry, dir, id string) {
	if s, err := readFile(filepath.Join(dir, "cpu.stat")); err == nil {
		for line := range strings.Lines(s) {
			f := strings.Fields(line)
			if len(f) != 2 {
				continue
			}
			v, err := strconv.ParseUint(f[1], 10, 64)
			if err != nil {
				continue
			}
			switch f[0] {
			case "usage_usec":
				r.add("mira_cgroup_cpu_usage_seconds_total", "counter", "CPU time used by the container.",
					formatFloat(float64(v)/1e6), "container", id)
			case "throttled_usec":
				r.add("mira_cgroup_cpu_throttled_seconds_total", "counter", "Time the container was CPU-throttled.",
					formatFloat(float64(v)/1e6), "container", id)
			}
		}
	}
	if s, err := readFile(filepath.Join(dir, "memory.current")); err == nil {
		if v, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64); err == nil {
			r.add("mira_cgroup_memory_bytes", "gauge", "Memory charged to the container.", formatUint(v), "container", id)
		}
	}
	for _, res := range resources {
		p, err := pressure(filepath.Join(dir, res+".pressure"))
		if err != nil {
			continue
		}
		for kind, v := range p {
			r.add("mira_cgroup_pressure_seconds_total", "counter", "Time the container stalled on a resource (PSI).", v,
				"container", id, "resource", res, "kind", kind)
		}
	}
}
