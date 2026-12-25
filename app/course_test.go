// SPDX-License-Identifier: Apache-2.0

package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/course"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/doctor"
	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

type fakeBackend struct {
	labs      []*labspec.Lab
	file      course.File
	confirm   bool
	asked     string
	resumed   string
	telemetry bool
	started   string
	landing   string
	redone    string
	current   int // times the resumed course was made current
}

func (f *fakeBackend) Course() (string, string) { return "fix", "Fixture" }
func (f *fakeBackend) MakeCurrent() error       { f.current++; return nil }

func (f *fakeBackend) Labs() []*labspec.Lab                { return f.labs }
func (f *fakeBackend) Progress() (*course.Progress, error) { return f.file.Load() }
func (f *fakeBackend) Resume(_ context.Context, id string, telemetry bool) (string, error) {
	f.telemetry = telemetry
	f.resumed = id
	f.started = id
	if id == "" {
		f.started = "m5-ecn-dcqcn" // the engine picks the lab itself
	}
	return f.landing, nil
}
func (f *fakeBackend) ActiveLab() (string, error)                 { return f.started, nil }
func (f *fakeBackend) RedoTask(_ context.Context, t string) error { f.redone = t; return nil }
func (f *fakeBackend) ForgetProgress(_ context.Context, id string) error {
	p, _ := f.file.Load()
	if id == "" {
		p.Labs = map[string]*course.LabProgress{}
	} else {
		delete(p.Labs, id)
	}
	return f.file.Save(p)
}
func (f *fakeBackend) Confirm(p string) bool { f.asked = p; return f.confirm }

func mkLab(id, module, title string, requires []string, tasks ...string) *labspec.Lab {
	l := &labspec.Lab{FS: fstest.MapFS{"lab.yaml": {Data: []byte("id: " + id + "\n")}}}
	l.ID, l.Module, l.Title, l.Requires = id, module, title, requires
	for _, t := range tasks {
		l.Tasks = append(l.Tasks, labspec.Task{ID: t, Title: "Size the headroom"})
		l.Checks = append(l.Checks, labspec.Check{ID: t + "-c", Task: t})
	}
	return l
}

func courseFixture(t *testing.T) *fakeBackend {
	t.Helper()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	labs := []*labspec.Lab{
		mkLab("m0-basics", "M0", "RDMA basics", nil, "t1"),
		mkLab("m3-pfc-lossless", "M3", "PFC lossless", nil, "t1", "t2", "t3"),
		mkLab("m5-ecn-dcqcn", "M5", "ECN and DCQCN", []string{"m3-pfc-lossless"}, "t1"),
	}
	f := course.File{Path: filepath.Join(t.TempDir(), "progress.json")}
	p := course.NewProgress()
	p.RecordCheck(labs[0], "t1-c", true, course.ByLearner, now)
	p.RecordCheck(labs[1], "t1-c", true, course.ByAssisted, now)
	p.Refresh(labs[0])
	p.Refresh(labs[1])
	if err := f.Save(p); err != nil {
		t.Fatal(err)
	}
	return &fakeBackend{labs: labs, file: f, landing: "t3"}
}

func runCourse(t *testing.T, b *fakeBackend, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	c := newCourseWith(streams{out: &out}, nil, func(_, name string, _, _ bool) (courseBackend, string, error) { return b, name, nil }, nil)
	c.SetOut(&out)
	c.SetArgs(args)
	err := c.Execute()
	return out.String(), err
}

func TestCourseText(t *testing.T) {
	out, err := runCourse(t, courseFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	want := `Fixture (fix): 1 of 3 labs done

M0  ✓ m0-basics                RDMA basics
M3  ◐ m3-pfc-lossless          PFC lossless (1/3 tasks, at t2) ◆
M5  ○ m5-ecn-dcqcn             ECN and DCQCN  [recommended first: m3-pfc-lossless]

✓ done  ◐ in progress  ○ not started  ◆ has assisted checks
`
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestCourseJSONMatchesBuildMap(t *testing.T) {
	b := courseFixture(t)
	out, err := runCourse(t, b, "--json")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := b.file.Load()
	m := course.BuildMap(b.labs, p)
	m.Course, m.Title = "fix", "Fixture"
	want, _ := json.Marshal(m)
	var got, exp any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(want, &exp)
	gb, _ := json.Marshal(got)
	eb, _ := json.Marshal(exp)
	if string(gb) != string(eb) {
		t.Errorf("got %s\nwant %s", gb, eb)
	}
}

func TestCourseForgetNeedsConfirm(t *testing.T) {
	b := courseFixture(t)
	before, _ := os.ReadFile(b.file.Path)
	out, err := runCourse(t, b, "forget", "m3-pfc-lossless")
	if err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(b.file.Path)
	if string(before) != string(after) || !strings.Contains(out, "Nothing deleted") {
		t.Errorf("file changed or no notice: %q", out)
	}
	if _, err := runCourse(t, b, "forget"); err != nil || !strings.Contains(b.asked, "all recorded progress of course fix") {
		t.Errorf("all-forget prompt %q err %v", b.asked, err)
	}
	if _, err := runCourse(t, b, "forget", "m3-pfc-lossless", "--yes"); err != nil {
		t.Fatal(err)
	}
	p, _ := b.file.Load()
	if p.Labs["m3-pfc-lossless"] != nil || p.Labs["m0-basics"] == nil {
		t.Errorf("wrong labs left: %v", p.Labs)
	}
	if _, err := runCourse(t, b, "forget", "--yes"); err != nil {
		t.Fatal(err)
	}
	if p, _ = b.file.Load(); len(p.Labs) != 0 {
		t.Errorf("labs left: %v", p.Labs)
	}
}

func TestCourseResumePrintsLanding(t *testing.T) {
	b := courseFixture(t)
	out, err := runCourse(t, b, "resume", "m3-pfc-lossless")
	if err != nil || out != "Resumed m3-pfc-lossless at t3: Size the headroom\n" || b.resumed != "m3-pfc-lossless" {
		t.Errorf("out=%q err=%v", out, err)
	}
	if b.current != 1 {
		t.Errorf("made current %d times", b.current)
	}
	// no lab given: the engine picked m5, which shares task ids with m3
	b.landing = "t1"
	out, _ = runCourse(t, b, "resume")
	if out != "Resumed m5-ecn-dcqcn at t1: Size the headroom\n" {
		t.Errorf("out=%q", out)
	}
	b.landing = ""
	out, _ = runCourse(t, b, "resume")
	if out != "Resumed m5-ecn-dcqcn: every task is already done\n" {
		t.Errorf("out=%q", out)
	}
	if b.current != 1 {
		t.Errorf("resume without a lab changed the current course (%d)", b.current)
	}
}

func TestCourseRedoAndExport(t *testing.T) {
	b := courseFixture(t)
	if _, err := runCourse(t, b, "redo", "t2"); err != nil || b.redone != "t2" {
		t.Errorf("redone=%q err=%v", b.redone, err)
	}
	out, err := runCourse(t, b, "export")
	if err != nil || !strings.HasPrefix(out, "# Course progress") {
		t.Errorf("md: %q %v", out, err)
	}
	f := filepath.Join(t.TempDir(), "p.json")
	if _, err := runCourse(t, b, "export", "--format", "json", "-o", f); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(f)
	if !json.Valid(data) {
		t.Errorf("not json: %s", data)
	}
	if _, err := runCourse(t, b, "export", "--format", "xml"); err == nil {
		t.Error("bad format accepted")
	}
}

func TestCourseResumeStartsWithTelemetryByDefault(t *testing.T) {
	b := courseFixture(t)
	if _, err := runCourse(t, b, "resume", "m3-pfc-lossless"); err != nil || !b.telemetry {
		t.Fatalf("telemetry %v err %v", b.telemetry, err)
	}
	if _, err := runCourse(t, b, "resume", "m3-pfc-lossless", "--no-telemetry"); err != nil || b.telemetry {
		t.Fatalf("telemetry %v err %v with --no-telemetry", b.telemetry, err)
	}
}

func TestCourseNoCourse(t *testing.T) {
	installCopy(t)
	code, out, errs := runApp(Options{}, "course")
	want := "No course installed. Add one with: mira course add <dir|file.tar.gz|https-url|name>\n"
	if code != 0 || out != want {
		t.Errorf("code=%d out=%q err=%q", code, out, errs)
	}
	installCopy(t, "alpha", "beta")
	code, out, errs = runApp(Options{}, "course")
	if code != 0 || out != "No course selected (installed: alpha, beta). Pick one: mira course use <id>\n" {
		t.Errorf("code=%d out=%q err=%q", code, out, errs)
	}
	if code, _, errs = runApp(Options{}, "course", "export"); code != 2 || !strings.Contains(errs, "No course selected") {
		t.Errorf("export: code=%d err=%q", code, errs)
	}
	code, out, errs = runApp(Options{}, "course", "--course", "beta")
	if code != 0 || !strings.HasPrefix(out, "Beta Test Course (beta): 0 of 2 labs done") {
		t.Errorf("code=%d out=%q err=%q", code, out, errs)
	}
}

// tarball writes dir as a .tar.gz with one top-level directory, like a release asset.
func tarball(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "course.tar.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	err = fs.WalkDir(os.DirFS(dir), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(filepath.Join(dir, p))
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: "top/" + p, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err = tw.Write(data)
		return err
	})
	if err := errors.Join(err, tw.Close(), gz.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	return path
}

// releaseCore makes this test binary look like a release of core.
func releaseCore(t *testing.T) Options {
	t.Helper()
	old := readBuildInfo
	t.Cleanup(func() { readBuildInfo = old })
	readBuildInfo = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Path: coreModule}}, true
	}
	return Options{Build: Build{Version: "v0.2.0"}}
}

func TestCourseAddListUseRemove(t *testing.T) {
	home := installCopy(t)
	o := releaseCore(t)
	alpha, err := filepath.Abs("../testdata/courses/alpha")
	if err != nil {
		t.Fatal(err)
	}
	beta := tarball(t, "../testdata/courses/beta")
	mustRun := func(want string, args ...string) string {
		t.Helper()
		code, out, errs := runApp(o, args...)
		if code != 0 || (want != "" && out != want) {
			t.Fatalf("%v: code=%d out=%q err=%q", args, code, out, errs)
		}
		return out
	}
	mustRun("Installed alpha 0.1.0 (1 lab) from "+alpha+"\n", "course", "add", "../testdata/courses/alpha")
	mustRun("Installed beta 0.1.0 (2 labs) from "+beta+"\n", "course", "add", beta)
	mustRun("Updated beta 0.1.0 -> 0.1.0 (progress kept)\n", "course", "add", beta)

	rows := strings.Split(strings.TrimSpace(mustRun("", "course", "list")), "\n")
	if len(rows) != 3 || strings.Join(strings.Fields(rows[0]), " ") != "ID TITLE VERSION LABS SOURCE" ||
		!strings.HasPrefix(rows[1], "* alpha ") || !strings.HasPrefix(rows[2], "  beta ") || !strings.HasSuffix(rows[2], beta) {
		t.Errorf("list:\n%s", strings.Join(rows, "\n"))
	}
	var js []map[string]any
	if err := json.Unmarshal([]byte(mustRun("", "course", "list", "--json")), &js); err != nil || len(js) != 2 ||
		js[0]["id"] != "alpha" || js[0]["current"] != true || js[1]["labs"] != float64(2) {
		t.Errorf("json %v %v", js, err)
	}

	mustRun("Current course: beta\n", "course", "use", "beta")
	if got, _ := os.ReadFile(filepath.Join(home, "current")); strings.TrimSpace(string(got)) != "beta" {
		t.Errorf("current = %q", got)
	}

	progress := filepath.Join(home, "courses", "alpha", "progress.json")
	if err := os.WriteFile(progress, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun("Removed alpha (progress kept in "+progress+")\n", "course", "remove", "alpha", "--yes")
	if _, err := os.Stat(progress); err != nil {
		t.Errorf("progress: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "courses", "alpha", "content")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("content: %v", err)
	}

	// --purge asks first; no answer is a no.
	code, out, errs := runApp(o, "course", "remove", "beta", "--purge")
	if code != 0 || out != "Nothing deleted.\n" || errs != "Delete course beta and its recorded progress? This cannot be undone. [y/N] " {
		t.Errorf("code=%d out=%q err=%q", code, out, errs)
	}
	mustRun("Removed beta and its progress\n", "course", "remove", "beta", "--purge", "--yes")
	if _, err := os.Stat(filepath.Join(home, "courses", "beta")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("beta: %v", err)
	}
}

func TestCourseAddKeepsEmbeddedCurrent(t *testing.T) {
	home := installCopy(t)
	if code, _, errs := runApp(testOptions(), "course", "add", "../testdata/courses/beta"); code != 0 {
		t.Fatalf("code=%d err=%q", code, errs)
	}
	if _, err := os.Stat(filepath.Join(home, "current")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the embedded course stays current: %v", err)
	}
}

func TestCourseAddRejectsIncompat(t *testing.T) {
	installCopy(t)
	code, _, errs := runApp(releaseCore(t), "course", "add", "../testdata/courses/incompat")
	if code != 2 || !strings.Contains(errs, "needs mira-lab-core >=99.0.0") {
		t.Errorf("code=%d err=%q", code, errs)
	}
}

func TestForgetScopedToCourse(t *testing.T) {
	home := installCopy(t, "alpha", "beta")
	seed := func(id string) string {
		path := filepath.Join(home, "courses", id, "progress.json")
		p := course.NewProgress()
		p.Labs["m1-hello"] = &course.LabProgress{}
		if err := (course.File{Path: path}).Save(p); err != nil {
			t.Fatal(err)
		}
		return path
	}
	a, b := seed("alpha"), seed("beta")
	before, _ := os.ReadFile(b)
	code, out, errs := runApp(Options{}, "course", "forget", "--course", "alpha", "--yes")
	if code != 0 {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
	if p, err := (course.File{Path: a}).Load(); err != nil || len(p.Labs) != 0 {
		t.Errorf("alpha %v %v", p, err)
	}
	if after, _ := os.ReadFile(b); !bytes.Equal(before, after) {
		t.Errorf("beta changed: %s", after)
	}
}

func TestDoctorCoursesRow(t *testing.T) {
	report := func(o Options) doctor.Report {
		t.Helper()
		_, out, errs := runApp(o, "doctor", "--json")
		var rep doctor.Report
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatalf("%v: %q %q", err, out, errs)
		}
		return rep
	}
	row := func(rep doctor.Report) *doctor.Result {
		for i := range rep.Checks {
			if rep.Checks[i].ID == "courses" {
				return &rep.Checks[i]
			}
		}
		return nil
	}
	installCopy(t)
	o := releaseCore(t)
	if rep := report(o); len(rep.Checks) != len(doctor.Checks()) || row(rep) != nil {
		t.Errorf("nothing installed: %d checks", len(rep.Checks))
	}
	installCopy(t, "alpha", "beta")
	if r := row(report(o)); r == nil || r.Status != doctor.Pass || r.Detail != "2 courses, all compatible with mira-lab-core 0.2.0" {
		t.Errorf("compatible: %+v", r)
	}
	installCopy(t, "incompat", "badmatch")
	rep := report(o)
	r := row(rep)
	if r == nil || r.Status != doctor.Warn || !strings.Contains(r.Detail, "incompat needs mira-lab-core >=99.0.0 (this is 0.2.0)") ||
		!strings.Contains(r.Detail, "badmatch is broken: ") {
		t.Errorf("incompatible: %+v", r)
	}
	if s := rep.Summary; s.Pass+s.Warn+s.Fail+s.Skip != len(rep.Checks) {
		t.Errorf("summary %+v", s)
	}
}

func TestCourseForgetQualifiedName(t *testing.T) {
	home := installCopy(t, "alpha", "beta")
	path := filepath.Join(home, "courses", "beta", "progress.json")
	p := course.NewProgress()
	p.Labs["m1-hello"] = &course.LabProgress{}
	if err := (course.File{Path: path}).Save(p); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := runApp(Options{}, "course", "forget", "beta/m1", "--yes"); code != 0 {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
	if p, err := (course.File{Path: path}).Load(); err != nil || len(p.Labs) != 0 {
		t.Errorf("beta %v %v", p, err)
	}
}

func TestCourseFlagMustAgreeWithQualifiedName(t *testing.T) {
	installCopy(t, "alpha", "beta")
	for _, args := range [][]string{
		{"lab", "--context", "none", "verify", "--course", "beta", "alpha/m1"},
		{"course", "--context", "none", "resume", "--course", "beta", "alpha/m1"},
		{"course", "--context", "none", "forget", "--course", "beta", "alpha/m1", "--yes"},
	} {
		code, _, errs := runApp(Options{}, args...)
		if code != 2 || !strings.Contains(errs, "--course beta disagrees with alpha/m1") {
			t.Errorf("%v: code=%d err=%q", args, code, errs)
		}
	}
}

// redo targets the running lab, so it acts in that lab's course, not the current one.
func TestCourseRedoUsesActiveLabsCourse(t *testing.T) {
	home := installCopy(t, "alpha", "beta")
	if err := os.WriteFile(filepath.Join(home, "current"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeActive(t, home, "ctx1", "beta", "m1-hello")
	code, _, errs := runApp(Options{}, "course", "--context", "ctx1", "redo", "nope")
	if code != 2 || !strings.Contains(errs, `lab m1-hello has no task "nope"`) {
		t.Errorf("code=%d err=%q", code, errs)
	}
	code, _, errs = runApp(Options{}, "course", "--context", "ctx1", "redo", "--course", "alpha", "t1")
	if code != 2 || !strings.Contains(errs, "--course alpha disagrees with the active lab beta/m1-hello") {
		t.Errorf("code=%d err=%q", code, errs)
	}
}

func TestForgetPromptNamesTheCourse(t *testing.T) {
	for _, c := range []struct {
		args          []string
		asked, result string
	}{
		{[]string{"forget"}, "Delete all recorded progress of course fix? This cannot be undone. [y/N] ",
			"Deleted all recorded progress of course fix.\n"},
		{[]string{"forget", "m3-pfc-lossless"}, "Delete the recorded progress of fix/m3-pfc-lossless? This cannot be undone. [y/N] ",
			"Deleted the recorded progress of fix/m3-pfc-lossless.\n"},
	} {
		b := courseFixture(t)
		b.confirm = true
		out, err := runCourse(t, b, c.args...)
		if err != nil || b.asked != c.asked || out != c.result {
			t.Errorf("%v: asked %q out %q err %v", c.args, b.asked, out, err)
		}
	}
}

func TestEngineHostExporterImageIsCoreVersion(t *testing.T) {
	old := readBuildInfo
	t.Cleanup(func() { readBuildInfo = old })
	readBuildInfo = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Path: "example.com/course"},
			Deps: []*debug.Module{{Path: coreModule, Version: "v0.3.0"}}}, true
	}
	t.Setenv("MIRA_LAB_HOME", filepath.Join(t.TempDir(), "home"))
	t.Setenv("MIRA_HOST_EXPORTER_IMAGE", "")
	e, err := newEngine(Options{Build: Build{Version: "v9.0.0"}}, nil, streams{}, "ctx", false)
	if err != nil {
		t.Fatal(err)
	}
	if want := "ghcr.io/mirastacklabs-ai/mira-host-exporter:0.3.0"; e.Telemetry.HostImage != want {
		t.Errorf("HostImage %q, want %q", e.Telemetry.HostImage, want)
	}
}
