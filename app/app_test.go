// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/lab"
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

func testStreams(out io.Writer) streams {
	return streams{in: bufio.NewReader(strings.NewReader("")), out: out, err: io.Discard}
}

// testOptions is a course built from the labspec fixture lab.
func testOptions() Options {
	return Options{Course: Course{ID: "fix", Labs: os.DirFS("../labspec/testdata/labs")}}
}

func run(t *testing.T, goos string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	root := newRoot(testOptions(), stubProbe{goos}, testStreams(&out), false)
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
	root := newRoot(o, stubProbe{"linux"}, testStreams(outW), false)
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

func TestEngineRefusesRdmaLayout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MIRA_LAB_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "progress.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := newEngine(Options{}, nil, testStreams(io.Discard), "", false); err == nil || !strings.Contains(err.Error(), "clab-mira-rdma") {
		t.Errorf("err = %v", err)
	}
	if code, _, errs := runApp(Options{}, "lab", "list"); code != 2 || !strings.Contains(errs, "clab-mira-rdma") {
		t.Errorf("code=%d stderr=%q", code, errs)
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

// embeddedEngine is the engine of o's embedded course.
func embeddedEngine(t *testing.T, o Options, st streams) *lab.Engine {
	t.Helper()
	cat, err := openCatalog(o, os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	c, err := cat.Get(o.Course.ID)
	if err != nil {
		t.Fatal(err)
	}
	e, err := newEngine(o, c, st, "", false)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestEngineSurvivesOwnProgress(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MIRA_LAB_HOME", home)
	o := Options{Course: Course{ID: "alpha", Labs: os.DirFS("../testdata/courses/alpha/labs")}}
	e := embeddedEngine(t, o, testStreams(io.Discard))
	e.Exec, e.Clab = upClab{}, upClab{}
	if err := e.Start(context.Background(), "m1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "courses", "alpha", "progress.json")); err != nil {
		t.Errorf("progress not recorded: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "courses", "_embedded")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("_embedded: %v", err)
	}
	embeddedEngine(t, o, testStreams(io.Discard)) // the second command is not refused
}

func TestEngineDashboardsWired(t *testing.T) {
	t.Setenv("MIRA_LAB_HOME", t.TempDir())
	o := testOptions()
	o.Course.Dashboards = fstest.MapFS{"fabric.json": {Data: []byte("{}")}}
	e := embeddedEngine(t, o, testStreams(io.Discard))
	if e.Telemetry.Dashboards == nil {
		t.Fatal("no dashboards")
	}
	if _, err := fs.Stat(e.Telemetry.Dashboards, "fabric.json"); err != nil {
		t.Errorf("fabric.json: %v", err)
	}
}

func TestEngineImagesFromCourse(t *testing.T) {
	t.Setenv("MIRA_LAB_HOME", t.TempDir())
	t.Setenv("MIRA_NODE_IMAGE", "")
	o := testOptions()
	o.Build.Version = "v1.2.3"
	o.Course.Images = map[string]string{"MIRA_NODE_IMAGE": "r/n:{version}"}
	e := embeddedEngine(t, o, testStreams(io.Discard))
	if got := e.Exec.(*runner.Docker).Images["MIRA_NODE_IMAGE"]; got != "r/n:1.2.3" {
		t.Errorf("image %q", got)
	}
	if e.Course != "fix" {
		t.Errorf("course %q", e.Course)
	}
}

func TestEngineConfirmAndErrWired(t *testing.T) {
	t.Setenv("MIRA_LAB_HOME", t.TempDir())
	var errb bytes.Buffer
	e, err := newEngine(Options{}, nil, streams{in: bufio.NewReader(strings.NewReader("y\n")), out: io.Discard, err: &errb}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !e.Confirm("p? ") || errb.String() != "p? " || e.Err != &errb {
		t.Errorf("err stream %q", errb.String())
	}
}

func TestCoreVersion(t *testing.T) {
	const core = "github.com/mirastacklabs-ai/mira-lab-core"
	info := func(main string, deps ...*debug.Module) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) {
			return &debug.BuildInfo{Main: debug.Module{Path: main}, Deps: deps}, true
		}
	}
	dep := func(v string) *debug.Module { return &debug.Module{Path: core, Version: v} }
	cases := []struct {
		name, build string
		info        func() (*debug.BuildInfo, bool)
		want        string
	}{
		{"core is main", "v0.2.0", info(core), "0.2.0"},
		{"core is main, dev build", "", info(core), "dev"},
		{"core is main, describe", "v0.2.0-3-gabc", info(core), "dev"},
		{"core is main, not a version", "abc123", info(core), "dev"},
		{"dependency", "v9.0.0", info("x/course", dep("v0.2.1")), "0.2.1"},
		{"devel dependency", "v9.0.0", info("x/course", dep("(devel)")), "dev"},
		{"empty dependency", "v9.0.0", info("x/course", dep("")), "dev"},
		{"replaced dependency", "v9.0.0", info("x/course", &debug.Module{Path: core, Version: "v0.2.1", Replace: &debug.Module{Path: "../core"}}), "dev"},
		{"not a dependency", "v9.0.0", info("x/course"), "dev"},
		{"no info", "v0.2.0", func() (*debug.BuildInfo, bool) { return nil, false }, "dev"},
	}
	for _, c := range cases {
		if got := coreVersion(Build{Version: c.build}, c.info); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

// installCopy puts the fixture courses into the home without going through `course add`.
func installCopy(t *testing.T, ids ...string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MIRA_LAB_HOME", home)
	t.Setenv("NO_COLOR", "1")
	for _, id := range ids {
		if err := os.CopyFS(filepath.Join(home, "courses", id, "content"), os.DirFS("../testdata/courses/"+id)); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestLabStartAmbiguousFailsBeforeDocker(t *testing.T) {
	installCopy(t, "alpha", "beta")
	code, out, errs := runApp(Options{}, "lab", "--context", "does-not-exist", "start", "m1")
	want := "mira: ambiguous lab \"m1\": alpha/m1-hello, beta/m1-hello; name it as <course>/<lab>\n"
	if code != 2 || errs != want || out != "" {
		t.Errorf("code=%d stderr=%q out=%q", code, errs, out)
	}
}

func TestLabListAllQualified(t *testing.T) {
	installCopy(t, "alpha", "beta")
	code, out, errs := runApp(Options{}, "lab", "list", "--all")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 4 {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
	for i, id := range []string{"alpha/m1-hello", "beta/m1-hello", "beta/m2-world"} {
		if !strings.HasPrefix(lines[i+1], id+" ") {
			t.Errorf("row %d = %q, want %s", i, lines[i+1], id)
		}
	}
	code, out, errs = runApp(Options{}, "lab", "list", "--course", "beta", "--json")
	var ms []map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &ms) != nil || len(ms) != 2 {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
	for _, m := range ms {
		if m["course"] != "beta" {
			t.Errorf("course = %v", m["course"])
		}
	}
	// No course selected: every course, so nothing is hidden.
	if _, out, _ := runApp(Options{}, "lab", "list"); !strings.Contains(out, "beta/m2-world") {
		t.Errorf("unselected list: %q", out)
	}
	if code, _, errs := runApp(Options{}, "lab", "list", "--course", "nope"); code != 2 || !strings.Contains(errs, "unknown course") {
		t.Errorf("code=%d err=%q", code, errs)
	}
}

// writeActive records an active lab of course on context ctx.
func writeActive(t *testing.T, home, ctx, course, labID string) {
	t.Helper()
	st := lab.State{Active: map[string]*lab.Active{ctx: {Lab: labID, Course: course, Name: "mira-" + course + "-" + labID, Context: ctx}}}
	if err := (lab.Store{Path: filepath.Join(home, "state.json")}).Save(st); err != nil {
		t.Fatal(err)
	}
}

func TestLabCommandsUseTheActiveLabsCourse(t *testing.T) {
	home := installCopy(t, "alpha", "beta")
	if err := os.WriteFile(filepath.Join(home, "current"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeActive(t, home, "ctx1", "beta", "m1-hello")
	code, out, errs := runApp(Options{}, "lab", "--context", "ctx1", "status", "--json")
	if code != 0 || !strings.Contains(out, `"name": "mira-beta-m1-hello"`) {
		t.Errorf("code=%d out=%q err=%q", code, out, errs)
	}
	// Without an active lab the current course is used.
	if code, _, errs := runApp(Options{}, "lab", "--context", "other", "status"); code != 2 || !strings.Contains(errs, "no active lab") {
		t.Errorf("code=%d err=%q", code, errs)
	}
}

func TestLabStopForceWhenActiveCourseIsGone(t *testing.T) {
	home := installCopy(t, "alpha")
	writeActive(t, home, "ctx1", "gone", "m1-hello")
	if code, _, errs := runApp(Options{}, "lab", "--context", "ctx1", "status"); code != 2 || !strings.Contains(errs, "course gone") {
		t.Errorf("code=%d err=%q", code, errs)
	}
	code, out, errs := runApp(Options{}, "lab", "--context", "ctx1", "stop", "--force")
	if code != 0 {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
	if st, err := (lab.Store{Path: filepath.Join(home, "state.json")}).Load(); err != nil || len(st.Active) != 0 {
		t.Errorf("state %v %v", st, err)
	}
}

func TestLabStartFreshRefusesRemovedCourse(t *testing.T) {
	home := installCopy(t, "beta")
	cat, err := openCatalog(Options{}, os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	c, err := cat.Get("beta")
	if err != nil {
		t.Fatal(err)
	}
	e, err := newEngine(Options{}, c, testStreams(io.Discard), "", false)
	if err != nil {
		t.Fatal(err)
	}
	e.Exec, e.Clab = upClab{}, upClab{}
	if err := os.RemoveAll(filepath.Join(home, "courses", "beta", "content")); err != nil {
		t.Fatal(err)
	}
	if err := e.Start(context.Background(), "m1-hello", ""); err == nil || !strings.Contains(err.Error(), "beta") {
		t.Errorf("err = %v", err)
	}
}

func TestRunEmbeddedNeedsID(t *testing.T) {
	o := testOptions()
	o.Course.ID = ""
	code, _, errs := runApp(o, "version")
	if code != 2 || !strings.HasPrefix(errs, "mira: app.Course.ID: ") {
		t.Errorf("code=%d stderr=%q", code, errs)
	}
}

func TestRunConfirmReadsStdin(t *testing.T) {
	t.Setenv("MIRA_LAB_HOME", t.TempDir())
	t.Setenv("NO_COLOR", "1")
	for _, c := range []struct{ in, want string }{{"y\n", "Deleted"}, {"\n", "Nothing deleted."}} {
		var out, errb bytes.Buffer
		code := Run(testOptions(), []string{"course", "forget"}, strings.NewReader(c.in), &out, &errb)
		if code != 0 || !strings.Contains(errb.String(), "Delete ALL recorded course progress? ") || !strings.Contains(out.String(), c.want) {
			t.Errorf("in=%q code=%d out=%q err=%q", c.in, code, out.String(), errb.String())
		}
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

func TestExitCode(t *testing.T) {
	cases := []struct {
		err  error
		want int
		out  string
	}{
		{nil, 0, ""},
		{exitError{1}, 1, ""},
		{exitError{3}, 3, ""},
		{fmt.Errorf("x: %w", exitError{4}), 4, ""},
		{errors.New("boom"), 2, "mira: boom\n"},
	}
	for _, c := range cases {
		var b bytes.Buffer
		if got := exitCode(c.err, &b); got != c.want || b.String() != c.out {
			t.Errorf("%v: code=%d stderr=%q", c.err, got, b.String())
		}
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

func TestLabStartNameHelp(t *testing.T) {
	_, out, _ := runApp(Options{}, "lab", "start", "--help")
	if !strings.Contains(out, "default mira-<course>-<lab-id>") {
		t.Errorf("help: %q", out)
	}
}
