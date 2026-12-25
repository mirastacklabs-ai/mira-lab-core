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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/catalog"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/lab"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/panel"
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

// mcpSession runs `mira mcp args...` and returns a function that sends one request frame and returns the reply line.
func mcpSession(t *testing.T, o Options, args ...string) func(frame string) []byte {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	root := newRoot(o, stubProbe{"linux"}, testStreams(outW), false)
	root.SetIn(inR)
	root.SetArgs(append([]string{"mcp"}, args...))
	done := make(chan error, 1)
	go func() { err := root.Execute(); _ = inR.Close(); _ = outW.Close(); done <- err }()
	r := bufio.NewReader(outR)
	t.Cleanup(func() {
		_ = inW.Close()
		go func() { _, _ = io.Copy(io.Discard, outR) }()
		if err := <-done; err != nil {
			t.Errorf("mcp exited with %v", err)
		}
	})
	send := func(frame string) []byte {
		t.Helper()
		if _, err := io.WriteString(inW, frame+"\n"); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(frame, `"id":`) {
			return nil // a notification has no reply
		}
		line, err := r.ReadBytes('\n')
		if err != nil {
			t.Fatalf("no response: %v", err)
		}
		return line
	}
	return send
}

const mcpInit = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`

// readCourse reads the course map resource.
func readCourse(t *testing.T, send func(string) []byte) (string, string) {
	t.Helper()
	line := send(`{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"mira://course"}}`)
	var resp struct {
		Result struct {
			Contents []struct{ Text string }
		}
		Error *struct{ Message string }
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		t.Fatalf("bad frame %q: %v", line, err)
	}
	if resp.Error != nil {
		return "", resp.Error.Message
	}
	return resp.Result.Contents[0].Text, ""
}

func startMCP(t *testing.T, o Options, args ...string) func(string) []byte {
	t.Helper()
	send := mcpSession(t, o, args...)
	send(mcpInit)
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return send
}

func TestMCPCommandServesInitialize(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MIRA_LAB_HOME", home+"/mira")
	o := testOptions()
	o.Build.Version = "v9.9.9"
	line := mcpSession(t, o)(mcpInit)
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
}

// serverTitle is the title the server gives on initialize.
func serverTitle(t *testing.T, line []byte) string {
	t.Helper()
	var resp struct {
		Result struct {
			ServerInfo   struct{ Title string } `json:"serverInfo"`
			Instructions string
		}
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		t.Fatalf("bad frame %q: %v", line, err)
	}
	return resp.Result.ServerInfo.Title + "\n" + resp.Result.Instructions
}

func TestMCPServesCourseTutor(t *testing.T) {
	installCopy(t, "alpha", "hostonly")
	send := mcpSession(t, Options{}, "--context", "ctx1", "--course", "hostonly")
	got := serverTitle(t, send(mcpInit))
	title, ins, _ := strings.Cut(got, "\n")
	if title != "Mira Host Only Test Course tutor" {
		t.Errorf("title %q", title)
	}
	if !strings.HasSuffix(ins, coursePointerEnd) || strings.Contains(ins, "# Scheduler notes") {
		t.Errorf("instructions: %q", ins)
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	rules, ok := courseStatusDoc(t, send)["course_rules"].(string)
	if !ok || !strings.HasPrefix(rules, "These are this course's session rules and notes") ||
		!strings.Contains(rules, "# Scheduler notes") {
		t.Errorf("course_rules %q", rules)
	}
	var resp struct {
		Result struct {
			Tools []struct{ Name, Description string }
		}
	}
	line := send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if err := json.Unmarshal(line, &resp); err != nil {
		t.Fatalf("bad frame %q: %v", line, err)
	}
	desc := ""
	for _, tl := range resp.Result.Tools {
		if tl.Name == "show" {
			desc = tl.Description
		}
	}
	for _, p := range []string{"ps", "pstree", "top -b -n1", "cat /proc/*", "uptime", "pidstat", "mpstat"} {
		if !strings.Contains(desc, "`"+p+"`") {
			t.Errorf("show description lacks %q: %q", p, desc)
		}
	}
}

const coursePointerEnd = "## This course\n\nThis course has session rules: `course_status` returns them as " +
	"`course_rules`. Call it before your first reply."

// courseStatusDoc calls course_status over a raw session and decodes its JSON.
func courseStatusDoc(t *testing.T, send func(string) []byte) map[string]any {
	t.Helper()
	line := send(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"course_status","arguments":{}}}`)
	var resp struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
	}
	if err := json.Unmarshal(line, &resp); err != nil || resp.Result.IsError || len(resp.Result.Content) == 0 {
		t.Fatalf("course_status: %q (%v)", line, err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &doc); err != nil {
		t.Fatalf("course_status is not JSON: %v", err)
	}
	return doc
}

func TestMCPCourseWithoutTeacherUnchanged(t *testing.T) {
	installCopy(t, "alpha")
	send := mcpSession(t, Options{}, "--context", "ctx1", "--course", "alpha")
	_, ins, _ := strings.Cut(serverTitle(t, send(mcpInit)), "\n")
	if strings.Contains(ins, "## This course") {
		t.Errorf("instructions %q", ins)
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	doc := courseStatusDoc(t, send)
	if _, ok := doc["course_rules"]; ok || doc["core_rules"] != ins {
		t.Errorf("course_status %v", doc)
	}
}

// A server that started without a course says to restart, also when the course that appeared is broken.
func TestMCPNoCourseThenBrokenCourse(t *testing.T) {
	home := installCopy(t)
	send := startMCP(t, Options{}, "--context", "ctx1")
	if err := os.CopyFS(filepath.Join(home, "courses", "alpha", "content"), os.DirFS("../testdata/courses/beta")); err != nil {
		t.Fatal(err)
	}
	setCurrent(t, home, "alpha")
	_, errMsg := readCourse(t, send)
	if !strings.Contains(errMsg, "restart mira mcp") || strings.Contains(errMsg, "broken") {
		t.Errorf("err %q", errMsg)
	}
}

func setCurrent(t *testing.T, home, id string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "current"), []byte(id+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMCPBindsActiveCourse(t *testing.T) {
	home := installCopy(t, "alpha", "beta")
	setCurrent(t, home, "alpha")
	writeActive(t, home, "ctx1", "beta", "m1-hello")
	m, errMsg := readCourse(t, startMCP(t, Options{}, "--context", "ctx1"))
	if !strings.Contains(m, `"course": "beta"`) || !strings.Contains(m, `"total": 2`) {
		t.Errorf("map %q %q", m, errMsg)
	}
}

func TestMCPCourseFlag(t *testing.T) {
	home := installCopy(t, "alpha", "beta")
	setCurrent(t, home, "alpha")
	send := startMCP(t, Options{}, "--context", "ctx1", "--course", "beta")
	if m, errMsg := readCourse(t, send); !strings.Contains(m, `"course": "beta"`) {
		t.Errorf("map %q %q", m, errMsg)
	}
	// Another course's lab becomes active: refuse rather than serve this course's definitions.
	writeActive(t, home, "ctx1", "alpha", "m1-hello")
	if m, errMsg := readCourse(t, send); !strings.Contains(errMsg, "restart mira mcp") {
		t.Errorf("map %q err %q", m, errMsg)
	}
}

func TestMCPNoCourseIsEmpty(t *testing.T) {
	installCopy(t)
	if m, errMsg := readCourse(t, startMCP(t, Options{}, "--context", "ctx1")); !strings.Contains(m, `"total": 0`) {
		t.Errorf("map %q %q", m, errMsg)
	}
}

// A server that started without a course must not go on serving an empty curriculum once there is one.
func TestServersRefuseOnceACourseIsAvailable(t *testing.T) {
	installCopy(t)
	send := startMCP(t, Options{}, "--context", "ctx1")
	b := panelFor(t, Options{})
	if _, err := b.Course(); err != nil {
		t.Fatalf("nothing installed: %v", err)
	}
	if code, _, errs := runApp(Options{}, "course", "add", "../testdata/courses/alpha"); code != 0 {
		t.Fatal(errs)
	}
	if m, errMsg := readCourse(t, send); !strings.Contains(errMsg, "a course is now available; restart mira mcp") {
		t.Errorf("map %q err %q", m, errMsg)
	}
	var le *lab.LearnerError
	if _, err := b.Course(); !errors.As(err, &le) || le.Msg != "a course is now available; restart mira panel" {
		t.Errorf("panel: %v", err)
	}
}

func TestPanelRefusesWhenAnActiveLabHasACourse(t *testing.T) {
	home := installCopy(t)
	b := panelFor(t, Options{})
	writeActive(t, home, "ctx1", "gone", "m1-hello")
	var le *lab.LearnerError
	if _, err := b.Course(); !errors.As(err, &le) || le.Msg != "a course is now available; restart mira panel" {
		t.Errorf("panel: %v", err)
	}
}

func panelFor(t *testing.T, o Options) panel.Backend {
	t.Helper()
	b, err := panelBackend(o, testStreams(io.Discard), "ctx1", false)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPanelCourseIsCurrent(t *testing.T) {
	home := installCopy(t, "alpha", "beta")
	setCurrent(t, home, "alpha")
	m, err := panelFor(t, Options{}).Course()
	if err != nil || m.Course != "alpha" || m.Title != "Alpha Test Course" || m.Total != 1 {
		t.Errorf("map %+v err %v", m, err)
	}
}

func TestPanelRefusesOtherAndStaleCourse(t *testing.T) {
	home := installCopy(t, "alpha", "beta")
	setCurrent(t, home, "alpha")
	b := panelFor(t, Options{})
	refused := func(what string) {
		t.Helper()
		_, serr := b.StatusDoc()
		_, cerr := b.Check(context.Background(), "t1")
		_, herr := b.HintText(context.Background(), "hello")
		_, merr := b.Course()
		_, rerr := b.Resume(context.Background(), "m1-hello")
		for _, err := range []error{serr, cerr, herr, merr, rerr} {
			var le *lab.LearnerError
			if !errors.As(err, &le) || !strings.Contains(le.Msg, "restart mira panel") {
				t.Errorf("%s: err = %v", what, err)
			}
		}
	}
	writeActive(t, home, "ctx1", "beta", "m1-hello")
	refused("another course's lab is active")

	// Switching the current course alone changes nothing: the panel stays on the course it started with.
	if err := os.Remove(filepath.Join(home, "state.json")); err != nil {
		t.Fatal(err)
	}
	setCurrent(t, home, "beta")
	if m, err := b.Course(); err != nil || m.Course != "alpha" {
		t.Errorf("after course use: %+v %v", m, err)
	}

	if code, _, errs := runApp(Options{}, "course", "add", "../testdata/courses/alpha"); code != 0 {
		t.Fatal(errs)
	}
	refused("the course was upgraded")
}

func TestRootHelpHasNoRDMA(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"lab", "--help"}, {"course", "--help"}} {
		code, out, errs := runApp(Options{}, args...)
		if code != 0 || out == "" || strings.Contains(out, "RDMA") {
			t.Errorf("%v: code=%d out=%q err=%q", args, code, out, errs)
		}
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
		{"core is main, goreleaser snapshot", "0.1.0-SNAPSHOT-deb60c9", info(core), "dev"},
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
	for _, c := range []struct{ in, want string }{{"y\n", "Deleted all recorded progress of course fix.\n"}, {"\n", "Nothing deleted."}} {
		var out, errb bytes.Buffer
		code := Run(testOptions(), []string{"course", "forget"}, strings.NewReader(c.in), &out, &errb)
		if code != 0 || !strings.Contains(errb.String(), "Delete all recorded progress of course fix? This cannot be undone. [y/N] ") || !strings.Contains(out.String(), c.want) {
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

func TestNoCourseHint(t *testing.T) {
	installCopy(t)
	hint := "No course installed. Add one with: mira course add <dir|file.tar.gz|https-url|name>\n"
	if code, out, errs := runApp(Options{}, "lab", "--context", "ctx1", "start", "m1"); code != 2 || out != "" || errs != "mira: "+hint {
		t.Errorf("start: code=%d out=%q err=%q", code, out, errs)
	}
	if code, out, errs := runApp(Options{}, "lab", "list"); code != 0 || out != hint || errs != "" {
		t.Errorf("list: code=%d out=%q err=%q", code, out, errs)
	}
	if code, out, _ := runApp(Options{}, "lab", "list", "--json"); code != 0 || out != "[]\n" {
		t.Errorf("list --json: code=%d out=%q", code, out)
	}
}

func TestDownloadClientBoundsHeadersNotBody(t *testing.T) {
	const headerTimeout = 200 * time.Millisecond
	release := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stalled" {
			<-release
			return
		}
		for range 8 { // 400 ms in all, twice the header timeout
			_, _ = io.WriteString(w, "x")
			w.(http.Flusher).Flush()
			time.Sleep(50 * time.Millisecond)
		}
	}))
	defer srv.Close()
	defer close(release)
	client := downloadClient(headerTimeout)
	client.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	get := catalog.HTTPSGet(client)

	rc, err := get(context.Background(), srv.URL+"/slow")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	if data, err := io.ReadAll(rc); err != nil || string(data) != "xxxxxxxx" {
		t.Errorf("slow body: %q %v", data, err)
	}
	if _, err := get(context.Background(), srv.URL+"/stalled"); err == nil || !strings.Contains(err.Error(), "timeout awaiting response headers") {
		t.Errorf("stalled headers: %v", err)
	}
}

func TestCourseCheckCommand(t *testing.T) {
	t.Setenv("MIRA_LAB_HOME", "")
	t.Setenv("HOME", t.TempDir())
	code, out, errs := runApp(Options{}, "course", "check", "../testdata/courses/hostonly")
	if want := "OK hostonly 0.1.0: 1 lab, teacher yes, allowlist 7, exporters host, dashboards 1\n"; code != 0 || out != want {
		t.Errorf("code=%d out=%q err=%q", code, out, errs)
	}
	code, out, _ = runApp(Options{}, "course", "check", "../testdata/courses/v020")
	if want := "OK v020 0.1.0: 1 lab, teacher no, allowlist 0, exporters legacy, dashboards 0\n"; code != 0 || out != want {
		t.Errorf("code=%d out=%q", code, out)
	}
	if code, out, errs := runApp(Options{}, "course", "check", "../testdata/courses/badmatch"); code != 2 || out != "" ||
		!strings.Contains(errs, "does not match") {
		t.Errorf("code=%d out=%q err=%q", code, out, errs)
	}
}

func TestRunEmbeddedContent(t *testing.T) {
	t.Setenv("MIRA_LAB_HOME", t.TempDir())
	o := testOptions()
	o.Course.Content = fstest.MapFS{
		"course.yaml": {Data: []byte("id: fix\ntitle: Fix\nversion: 1.0.0\nteacher: t.md\n")},
		"t.md":        {Data: []byte("Teach.")},
	}
	o.Course.Dashboards = fstest.MapFS{"x.json": {Data: []byte("{}")}}
	cat, err := openCatalog(o, os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	if c := cat.Courses[0]; c.Teacher != "Teach." || c.Dashboards == nil {
		t.Errorf("course = %+v", c)
	}
	o.Course.Content = fstest.MapFS{"course.yaml": {Data: []byte("id: other\ntitle: O\nversion: 1.0.0\n")}}
	code, _, errs := runApp(o, "course", "list")
	if code != 2 || !strings.Contains(errs, `app.Course.Content: id "other" does not match "fix"`) {
		t.Errorf("code=%d stderr=%q", code, errs)
	}
}
