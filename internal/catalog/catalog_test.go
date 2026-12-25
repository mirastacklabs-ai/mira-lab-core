// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const fixtures = "../../testdata/courses/"

// copyTree copies the tree at src to dst.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// home returns a layout with the named fixtures installed by plain copy.
func home(t *testing.T, ids ...string) Layout {
	t.Helper()
	l := Layout{Root: t.TempDir()}
	for _, id := range ids {
		copyTree(t, fixtures+id, l.Content(id))
	}
	return l
}

func embeddedFix(t *testing.T) *Embedded {
	t.Helper()
	dir := t.TempDir()
	copyTree(t, fixtures+"alpha/labs", dir)
	return &Embedded{ID: "fix", Title: "Fix", Labs: os.DirFS(dir)}
}

func open(t *testing.T, l Layout, emb *Embedded) *Catalog {
	t.Helper()
	c, err := Open(l, emb, "0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func ids(c *Catalog) []string {
	var out []string
	for _, co := range c.Courses {
		out = append(out, co.ID)
	}
	return out
}

func current(t *testing.T, c *Catalog) string {
	t.Helper()
	co, err := c.Current()
	if err != nil {
		t.Fatal(err)
	}
	return co.ID
}

func TestLayout(t *testing.T) {
	l := Layout{Root: "/h"}
	for got, want := range map[string]string{
		l.State(): "/h/state.json", l.Current(): "/h/current", l.CourseDir("a1"): "/h/courses/a1",
		l.Content("a1"): "/h/courses/a1/content", l.Progress("a1"): "/h/courses/a1/progress.json",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestOpenEmptyRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	c := open(t, Layout{Root: root}, nil)
	if len(c.Courses) != 0 {
		t.Errorf("courses = %v", ids(c))
	}
	if _, err := c.Current(); !errors.Is(err, ErrNoCourse) {
		t.Errorf("Current err = %v", err)
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Open created the root: %v", err)
	}
}

func TestOpenEmbeddedFirst(t *testing.T) {
	c := open(t, home(t, "beta", "alpha"), embeddedFix(t))
	if got := ids(c); !slices.Equal(got, []string{"fix", "alpha", "beta"}) {
		t.Fatalf("ids = %v", got)
	}
	fix, alpha := c.Courses[0], c.Courses[1]
	if !fix.Embedded || fix.Manifest != nil || len(fix.Labs) != 1 || fix.Labs[0].Course != "fix" {
		t.Errorf("embedded = %+v", fix)
	}
	if alpha.Embedded || alpha.Title != "Alpha Test Course" || alpha.Version != "0.1.0" || alpha.Err != nil || len(alpha.Labs) != 1 {
		t.Errorf("alpha = %+v", alpha)
	}
	if got := current(t, c); got != "fix" {
		t.Errorf("current = %s, want the embedded course", got)
	}
}

func TestOpenReadsSource(t *testing.T) {
	l := home(t, "alpha")
	write(t, filepath.Join(l.Content("alpha"), "source.json"), `{"source":"/src/alpha"}`)
	if got := open(t, l, nil).Courses[0].Source; got != "/src/alpha" {
		t.Errorf("source = %q", got)
	}
}

func TestOpenSkipsNonCourses(t *testing.T) {
	l := home(t, "alpha")
	write(t, l.Progress("beta"), "{}")      // removed course
	write(t, l.Progress("_embedded"), "{}") // embedded progress
	copyTree(t, fixtures+"beta", l.Content("_embedded"))
	copyTree(t, fixtures+"beta", filepath.Join(l.Root, "courses", ".staging-x"))
	copyTree(t, fixtures+"beta", filepath.Join(l.Root, "courses", ".old-x", "content"))
	copyTree(t, fixtures+"alpha", l.Content("fix")) // the embedded course wins over a directory with its id
	write(t, filepath.Join(l.Root, "courses", "stray"), "x")
	if got := ids(open(t, l, embeddedFix(t))); !slices.Equal(got, []string{"fix", "alpha"}) {
		t.Errorf("ids = %v", got)
	}
}

func TestOpenSkipsInvalidNames(t *testing.T) {
	l := home(t, "alpha")
	for _, id := range []string{"Beta", "b", "be_ta", "beta-"} {
		copyTree(t, fixtures+"beta", l.Content(id))
	}
	if got := ids(open(t, l, nil)); !slices.Equal(got, []string{"alpha"}) {
		t.Errorf("ids = %v", got)
	}
}

func TestOpenBrokenCourse(t *testing.T) {
	c := open(t, home(t, "badmatch"), nil)
	if len(c.Courses) != 1 || c.Courses[0].Err == nil || !strings.Contains(c.Courses[0].Err.Error(), "does not match") {
		t.Fatalf("courses = %+v", c.Courses)
	}
	if _, _, err := c.Resolve("badmatch/m1"); err == nil {
		t.Error("Resolve(badmatch/m1): want error")
	}
	if _, _, err := c.Resolve("m1"); err == nil {
		t.Error("Resolve(m1): want error")
	}
	if _, err := c.Current(); !errors.Is(err, ErrNoCourse) {
		t.Errorf("Current err = %v", err)
	}
	if err := c.SetCurrent("badmatch"); err == nil {
		t.Error("SetCurrent(broken): want error")
	}
}

func TestOpenBrokenManifests(t *testing.T) {
	for name, tc := range map[string]struct{ id, manifest, want string }{
		"id is not the directory": {"other", "id: alpha\ntitle: A\nversion: 1.0.0\n", "does not match"},
		"bad manifest":            {"alpha", "id: alpha\n", "course.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			l := Layout{Root: t.TempDir()}
			copyTree(t, fixtures+"alpha/labs", filepath.Join(l.Content(tc.id), "labs"))
			write(t, filepath.Join(l.Content(tc.id), "course.yaml"), tc.manifest)
			co := open(t, l, nil).Courses[0]
			if co.ID != tc.id || co.Err == nil || !strings.Contains(co.Err.Error(), tc.want) {
				t.Errorf("course = %s, err = %v", co.ID, co.Err)
			}
		})
	}
}

func TestOpenRefusesLongContainerName(t *testing.T) {
	l := Layout{Root: t.TempDir()}
	id, lab := "aaaaaaaaaaaaaaaa", "m1-hello-hello-hello-x" // mira-<id>-<lab> is 44 characters
	write(t, filepath.Join(l.Content(id), "course.yaml"), "id: "+id+"\ntitle: A\nversion: 1.0.0\n")
	dir := filepath.Join(l.Content(id), "labs", lab)
	copyTree(t, fixtures+"alpha/labs/m1-hello", dir)
	data, err := os.ReadFile(filepath.Join(dir, "lab.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "lab.yaml"), strings.Replace(string(data), "id: m1-hello", "id: "+lab, 1))
	if co := open(t, l, nil).Courses[0]; co.Err == nil || !strings.Contains(co.Err.Error(), "invalid lab name") {
		t.Errorf("err = %v", co.Err)
	}
}

func TestCurrentFallbacks(t *testing.T) {
	l := home(t, "alpha")
	if got := current(t, open(t, l, nil)); got != "alpha" {
		t.Errorf("sole course: current = %s", got)
	}
	copyTree(t, fixtures+"beta", l.Content("beta"))
	if _, err := open(t, l, nil).Current(); !errors.Is(err, ErrNoCourse) {
		t.Errorf("two courses, no file: err = %v", err)
	}
	write(t, l.Current(), "beta\n")
	if got := current(t, open(t, l, nil)); got != "beta" {
		t.Errorf("file: current = %s", got)
	}
	write(t, l.Current(), "gone\n")
	if got := current(t, open(t, l, embeddedFix(t))); got != "fix" {
		t.Errorf("removed course: current = %s", got)
	}
}

func TestSetCurrentAtomic(t *testing.T) {
	l := home(t, "alpha", "beta")
	c := open(t, l, nil)
	if err := c.SetCurrent("beta"); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		data, err := os.ReadFile(l.Current())
		if err != nil || string(data) != "beta\n" {
			t.Errorf("current = %q, %v", data, err)
		}
		if tmp, _ := filepath.Glob(filepath.Join(l.Root, ".current-*")); len(tmp) != 0 {
			t.Errorf("temp files left: %v", tmp)
		}
	}
	check()
	if err := c.SetCurrent("nosuch"); err == nil {
		t.Error("unknown id: want error")
	}
	check()
}

func TestSetCurrentGuardsRdmaHome(t *testing.T) {
	l := home(t, "alpha")
	write(t, filepath.Join(l.Root, "progress.json"), "{}")
	if err := open(t, l, nil).SetCurrent("alpha"); err == nil || !strings.Contains(err.Error(), "clab-mira-rdma") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Lstat(l.Current()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("current written: %v", err)
	}
}

func TestOpenRefusesLongEmbeddedContainerName(t *testing.T) {
	id, lab := "aaaaaaaaaaaaaaaa", "m1-hello-hello-hello-x" // mira-<id>-<lab> is 44 characters
	dir := t.TempDir()
	copyTree(t, fixtures+"alpha/labs/m1-hello", filepath.Join(dir, lab))
	data, err := os.ReadFile(filepath.Join(dir, lab, "lab.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, lab, "lab.yaml"), strings.Replace(string(data), "id: m1-hello", "id: "+lab, 1))
	_, err = Open(Layout{Root: t.TempDir()}, &Embedded{ID: id, Labs: os.DirFS(dir)}, "0.2.0")
	if err == nil || !strings.Contains(err.Error(), "embedded labs are invalid") || !strings.Contains(err.Error(), "invalid lab name") {
		t.Errorf("err = %v", err)
	}
}

func TestOpenResolvesCourseFiles(t *testing.T) {
	l := home(t, "hostonly")
	co := open(t, l, nil).Courses[0]
	if co.Err != nil {
		t.Fatal(co.Err)
	}
	if !strings.HasPrefix(co.Teacher, "# Scheduler notes\n") {
		t.Errorf("teacher = %q", co.Teacher)
	}
	if got := co.Allowlist.Strings(); len(got) != 7 {
		t.Errorf("allowlist = %q", got)
	}
	if !slices.Equal(co.Exporters, []string{"host"}) || co.VM == nil || co.VM.Profile != "default" || co.NumDashboards != 1 {
		t.Errorf("exporters %q, vm %+v, dashboards %d", co.Exporters, co.VM, co.NumDashboards)
	}
	if _, err := fs.ReadFile(co.Dashboards, "cpu-overview.json"); err != nil {
		t.Error(err)
	}

	teacher := filepath.Join(l.Content("hostonly"), "teacher", "instructions.md")
	if err := errors.Join(os.Remove(teacher), os.Symlink("/etc/passwd", teacher)); err != nil {
		t.Fatal(err)
	}
	co = open(t, l, nil).Courses[0]
	if co.Err == nil || !strings.Contains(co.Err.Error(), "symlink") || co.Teacher != "" || co.Manifest == nil {
		t.Errorf("course = %+v, err = %v", co, co.Err)
	}
}

func TestOpenV020Course(t *testing.T) {
	co := open(t, home(t, "v020"), nil).Courses[0]
	if co.Err != nil || len(co.Labs) != 1 {
		t.Fatalf("err = %v, labs = %d", co.Err, len(co.Labs))
	}
	if co.Teacher != "" || co.Allowlist != nil || co.Exporters != nil || co.Dashboards != nil || co.VM != nil {
		t.Errorf("course = %+v", co)
	}
}

func TestOpenEmbeddedContent(t *testing.T) {
	emb := embeddedFix(t)
	emb.Content = fstest.MapFS{
		"course.yaml": {Data: []byte("id: fix\ntitle: F\nversion: 1.0.0\nteacher: t.md\ntelemetry: {exporters: [host], dashboards: d}\n")},
		"t.md":        {Data: []byte("Teach.")},
		"d/a.json":    {Data: []byte("{}")},
	}
	co := open(t, Layout{Root: t.TempDir()}, emb).Courses[0]
	if co.Teacher != "Teach." || !slices.Equal(co.Exporters, []string{"host"}) || co.Manifest != nil || co.Title != "Fix" {
		t.Errorf("course = %+v", co)
	}
	if _, err := fs.ReadFile(co.Dashboards, "a.json"); err != nil {
		t.Error(err)
	}
	emb.Content = fstest.MapFS{"course.yaml": {Data: []byte("id: other\ntitle: O\nversion: 1.0.0\n")}}
	if _, err := Open(Layout{Root: t.TempDir()}, emb, "0.2.0"); err == nil || err.Error() != `app.Course.Content: id "other" does not match "fix"` {
		t.Errorf("err = %v", err)
	}
}

// A course for a newer core says so, not which of its new values this core does not know.
func TestOpenChecksCoreBeforeFields(t *testing.T) {
	l := home(t, "hostonly")
	manifest := "id: hostonly\ntitle: H\nversion: 0.1.0\ncore: \">=99.0.0\"\ntelemetry: {exporters: [future]}\n"
	if err := os.WriteFile(filepath.Join(l.Content("hostonly"), "course.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for core, want := range map[string]string{
		"0.3.0":  "hostonly needs mira-lab-core >=99.0.0; this is 0.3.0",
		"99.0.0": `unknown "future"`,
		"dev":    `unknown "future"`,
		"":       `unknown "future"`,
	} {
		c, err := Open(l, nil, core)
		if err != nil {
			t.Fatal(err)
		}
		if co := c.Courses[0]; co.Err == nil || !strings.Contains(co.Err.Error(), want) || co.Manifest == nil {
			t.Errorf("core %q: err = %v, want %q", core, co.Err, want)
		}
	}
}
