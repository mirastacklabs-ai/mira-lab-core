// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/runner"
)

type stubProbe struct{ goos string }

func (s stubProbe) GOOS() string                   { return s.goos }
func (s stubProbe) FS() fs.FS                      { return fstest.MapFS{} }
func (s stubProbe) KernelRelease() (string, error) { return "6.8.0", nil }
func (s stubProbe) MemTotalBytes() (uint64, error) { return 16 << 30, nil }
func (s stubProbe) NumCPU() int                    { return 8 }
func (s stubProbe) SocketProbe(int) error          { return nil }
func (s stubProbe) LookPath(string) (string, error) {
	return "", errors.New("nf")
}

// testOptions is a course built from the labspec fixture lab.
func testOptions() Options {
	return Options{Course: Course{Labs: os.DirFS("../labspec/testdata/labs")}}
}

func run(t *testing.T, goos string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	root := newRoot(testOptions(), stubProbe{goos}, &out, false)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestDoctorExitCodes(t *testing.T) {
	out, err := run(t, "darwin", "doctor")
	var ee exitError
	if !errors.As(err, &ee) || ee.code != 1 {
		t.Errorf("darwin err = %v, want exit 1", err)
	}
	if !strings.Contains(out, "colima ssh -p mira") {
		t.Errorf("missing fix hint:\n%s", out)
	}
	// docker missing -> FAIL on linux too; flag parsing and JSON path.
	out, err = run(t, "linux", "doctor", "--json", "--no-color")
	if !errors.As(err, &ee) || ee.code != 1 || !strings.HasPrefix(out, "{") {
		t.Errorf("linux json err=%v out=%q", err, out)
	}
	if _, err = run(t, "linux", "doctor", "--bogus"); err == nil || errors.As(err, &ee) {
		t.Errorf("bad flag should be a plain error (exit 2), got %v", err)
	}
}

func TestVersion(t *testing.T) {
	out, err := run(t, "linux", "version")
	want := "dev\ncommit: none\ndate: unknown\ngo: " + runtime.Version() + "\n"
	if err != nil || out != want {
		t.Errorf("out=%q err=%v", out, err)
	}
}

func TestMCPCommandServesInitialize(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MIRA_LAB_HOME", home+"/mira")
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	o := testOptions()
	o.Build.Version = "v9.9.9"
	root := newRoot(o, stubProbe{"linux"}, outW, false)
	root.SetIn(inR)
	root.SetArgs([]string{"mcp"})
	done := make(chan error, 1)
	go func() { err := root.Execute(); _ = inR.Close(); _ = outW.Close(); done <- err }()

	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}` + "\n"
	if _, err := io.WriteString(inW, init); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(outR).ReadBytes('\n')
	if err != nil {
		t.Fatalf("no response: %v", err)
	}
	var resp struct {
		Result struct {
			ServerInfo   struct{ Name, Version string } `json:"serverInfo"`
			Instructions string                         `json:"instructions"`
		} `json:"result"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		t.Fatalf("bad frame %q: %v", line, err)
	}
	if resp.Result.ServerInfo.Name != "mira" || resp.Result.Instructions == "" {
		t.Errorf("serverInfo.name = %q, instructions empty = %v", resp.Result.ServerInfo.Name, resp.Result.Instructions == "")
	}
	if resp.Result.ServerInfo.Version != "v9.9.9" {
		t.Errorf("serverInfo.version = %q, want v9.9.9", resp.Result.ServerInfo.Version)
	}
	_ = inW.Close()
	go func() { _, _ = io.Copy(io.Discard, outR) }()
	if err := <-done; err != nil {
		t.Errorf("mcp exited with %v", err)
	}
}

// runApp runs the public entry point and returns the exit code, stdout and stderr.
func runApp(o Options, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(o, args, nil, &out, &errb)
	return code, out.String(), errb.String()
}

func TestRunVersionUsesBuild(t *testing.T) {
	code, out, _ := runApp(Options{Build: Build{"v9.9.9", "abc", "2026-12-25"}}, "version")
	if code != 0 || !strings.HasPrefix(out, "v9.9.9\ncommit: abc\ndate: 2026-12-25\ngo: ") {
		t.Errorf("code=%d out=%q", code, out)
	}
}

func TestRunVersionDefaults(t *testing.T) {
	code, out, _ := runApp(Options{}, "version")
	if code != 0 || !strings.HasPrefix(out, "dev\ncommit: none\ndate: unknown\n") {
		t.Errorf("code=%d out=%q", code, out)
	}
}

func TestEngineImagesUseBuildVersion(t *testing.T) {
	t.Setenv("MIRA_LAB_HOME", t.TempDir())
	for _, k := range []string{"MIRA_HOST_IMAGE", "MIRA_SWITCH_IMAGE", "MIRA_IBSIM_IMAGE"} {
		t.Setenv(k, "")
	}
	e, err := newEngine(Options{Build: Build{Version: "v1.2.3"}}, io.Discard, "", false)
	if err != nil {
		t.Fatal(err)
	}
	d := e.Exec.(*runner.Docker)
	for _, c := range []struct{ got, want string }{
		{d.HostImage, runner.HostImage("v1.2.3", os.Getenv)},
		{d.SwitchImage, runner.SwitchImage("v1.2.3", os.Getenv)},
		{d.IbsimImage, runner.IbsimImage("v1.2.3", os.Getenv)},
	} {
		if c.got != c.want {
			t.Errorf("image %q, want %q", c.got, c.want)
		}
	}
}

func TestEngineRefusesRdmaLayout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MIRA_LAB_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "progress.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := newEngine(Options{}, io.Discard, "", false); err == nil || !strings.Contains(err.Error(), "clab-mira-rdma") {
		t.Errorf("err = %v", err)
	}
}

type upClab struct{}

func (upClab) Deploy(context.Context, string, string, string) error  { return nil }
func (upClab) Destroy(context.Context, string, string, string) error { return nil }
func (upClab) Containers(context.Context, string) ([]runner.Container, error) {
	return nil, nil
}
func (upClab) Remove(context.Context, []string) error { return nil }
func (upClab) Run(context.Context, string, string, time.Duration) (string, int, error) {
	return "", 0, nil
}

func TestEngineSurvivesOwnProgress(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MIRA_LAB_HOME", home)
	o := Options{Course: Course{Labs: os.DirFS("../testdata/courses/alpha/labs")}}
	e, err := newEngine(o, io.Discard, "", false)
	if err != nil {
		t.Fatal(err)
	}
	e.Exec, e.Clab = upClab{}, upClab{}
	if err := e.Start(context.Background(), "m1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "courses", "_embedded", "progress.json")); err != nil {
		t.Errorf("progress not recorded: %v", err)
	}
	if _, err := newEngine(o, io.Discard, "", false); err != nil {
		t.Errorf("second command refused: %v", err)
	}
}

func TestEngineDashboardsWired(t *testing.T) {
	t.Setenv("MIRA_LAB_HOME", t.TempDir())
	o := Options{Course: Course{Dashboards: fstest.MapFS{"fabric.json": {Data: []byte("{}")}}}}
	e, err := newEngine(o, io.Discard, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if e.Telemetry.Dashboards == nil {
		t.Fatal("no dashboards")
	}
	if _, err := fs.Stat(e.Telemetry.Dashboards, "fabric.json"); err != nil {
		t.Errorf("fabric.json: %v", err)
	}
}

func TestRunNilLabs(t *testing.T) {
	t.Setenv("MIRA_LAB_HOME", t.TempDir())
	code, _, errs := runApp(Options{}, "lab", "list")
	if code != 0 || errs != "" {
		t.Errorf("code=%d stderr=%q", code, errs)
	}
}

func TestRunErrorExitCode(t *testing.T) {
	code, _, errs := runApp(Options{}, "nosuch")
	if code != 2 || !strings.HasPrefix(errs, "mira: ") {
		t.Errorf("code=%d stderr=%q", code, errs)
	}
}

func TestRunPassesExitErrorCode(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no docker anywhere: doctor fails and returns an exitError
	code, out, errs := runApp(Options{}, "doctor")
	if code != 1 || strings.Contains(errs, "mira: ") || out == "" {
		t.Errorf("code=%d stderr=%q out=%q", code, errs, out)
	}
}

func TestRunTTYOnlyForCharDevice(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if isTTY(f) {
		t.Error("a regular file is not a TTY")
	}
	t.Setenv("NO_COLOR", "")
	_, out, _ := runApp(Options{}, "doctor")
	if out == "" || strings.Contains(out, "\x1b[") {
		t.Errorf("doctor on a buffer: %q", out)
	}
}
