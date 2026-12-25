// SPDX-License-Identifier: Apache-2.0

package labspec

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const courses = "../testdata/courses/"

func TestLoadCourseManifest(t *testing.T) {
	m, err := LoadCourseManifest(os.DirFS(courses + "alpha"))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "alpha" || m.Title != "Alpha Test Course" || m.Version != "0.1.0" || m.Core != ">=0.1.0" || len(m.Requires) != 0 {
		t.Errorf("manifest = %+v", m)
	}
}

func TestCourseManifestRejects(t *testing.T) {
	const ok = "id: compute\ntitle: Compute\nversion: 1.0.0\n"
	for _, tc := range []struct{ name, yaml, want string }{
		{"missing id", "title: T\nversion: 1.0.0\n", "id"},
		{"upper id", strings.Replace(ok, "id: compute", "id: Compute", 1), "id"},
		{"short id", strings.Replace(ok, "id: compute", "id: a", 1), "id"},
		{"missing title", "id: compute\nversion: 1.0.0\n", "title"},
		{"short version", strings.Replace(ok, "1.0.0", `"1.0"`, 1), "version"},
		{"bad core", ok + "core: \"~1.0\"\n", "core"},
		{"no file", "", CourseFile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := fstest.MapFS{}
			if tc.yaml != "" {
				fsys[CourseFile] = &fstest.MapFile{Data: []byte(tc.yaml)}
			}
			_, err := LoadCourseManifest(fsys)
			if err == nil || !strings.HasPrefix(err.Error(), "course.yaml: ") {
				t.Fatalf("err = %v, want a course.yaml: error", err)
			}
			if rest := strings.TrimPrefix(err.Error(), "course.yaml: "); !strings.Contains(rest, tc.want) {
				t.Errorf("err = %v, want it to name %q", err, tc.want)
			}
		})
	}
}

func loadCourse(t *testing.T, course string) []*Lab {
	t.Helper()
	ls, err := LoadCourse(os.DirFS(courses+course+"/labs"), course)
	if err != nil {
		t.Fatal(err)
	}
	return ls
}

func TestLoadCourseFillsCourse(t *testing.T) {
	ls := loadCourse(t, "alpha")
	if len(ls) != 1 {
		t.Fatalf("labs = %d", len(ls))
	}
	l := ls[0]
	if l.Course != "alpha" || l.QualifiedID() != "alpha/m1-hello" || l.QualifiedAlias() != "alpha/m1" {
		t.Errorf("course=%q id=%q alias=%q", l.Course, l.QualifiedID(), l.QualifiedAlias())
	}
}

func TestLoadCourseKeepsMatchingField(t *testing.T) {
	ls := loadCourse(t, "beta")
	if len(ls) != 2 || ls[0].ID != "m1-hello" || ls[0].Course != "beta" || ls[1].QualifiedID() != "beta/m2-world" {
		t.Errorf("labs = %+v", ls)
	}
}

func TestLoadCourseRejectsMismatch(t *testing.T) {
	_, err := LoadCourse(os.DirFS(courses+"badmatch/labs"), "badmatch")
	if err == nil || !strings.Contains(err.Error(), `does not match course "badmatch"`) {
		t.Errorf("err = %v", err)
	}
}

func TestIncompatFixtureLoads(t *testing.T) {
	m, err := LoadCourseManifest(os.DirFS(courses + "incompat"))
	if err != nil || m.Core != ">=99.0.0" {
		t.Fatalf("manifest = %+v, %v", m, err)
	}
	loadCourse(t, "incompat") // only core: makes it unusable
}

func TestLoadLeavesCourseEmpty(t *testing.T) {
	ls, err := Load(os.DirFS("testdata/labs"))
	if err != nil {
		t.Fatal(err)
	}
	if ls[0].Course != "" {
		t.Errorf("course = %q, want empty", ls[0].Course)
	}
}

func TestValidCourseID(t *testing.T) {
	for id, ok := range map[string]bool{
		"ai": true, "compute": true, "a-1": true, "abcdefghijklmnop": true,
		"": false, "a": false, "Compute": false, "1a": false, "a-": false, "-a": false,
		"a_b": false, "a/b": false, "abcdefghijklmnopq": false,
	} {
		if err := ValidCourseID(id); (err == nil) != ok {
			t.Errorf("ValidCourseID(%q) = %v, want ok=%v", id, err, ok)
		}
	}
}

func TestLoadCourseManifestHostOnly(t *testing.T) {
	m, err := LoadCourseManifest(os.DirFS(courses + "hostonly"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Teacher != "teacher/instructions.md" || !slices.Equal(m.ShowAllowlist, []string{"ps", "pstree", "top -b -n1", "cat /proc/*", "uptime", "pidstat", "mpstat"}) {
		t.Errorf("teacher %q, allowlist %q", m.Teacher, m.ShowAllowlist)
	}
	if m.VM == nil || m.VM.Profile != "default" || m.VM.MemoryGiB != 4 || m.VM.SwapGiB != 1 ||
		!slices.Equal(m.VM.Modules, []string{"br_netfilter"}) {
		t.Errorf("vm = %+v", m.VM)
	}
	if m.Telemetry == nil || !slices.Equal(m.Exporters(), []string{"host"}) || m.Telemetry.Dashboards != "dashboards" {
		t.Errorf("telemetry = %+v", m.Telemetry)
	}
	if ls := loadCourse(t, "hostonly"); len(ls) != 1 || !ls[0].TelemetryEnabled() {
		t.Errorf("labs = %+v", ls)
	}
}

func TestV020CourseUnchanged(t *testing.T) {
	for _, id := range []string{"v020", "alpha"} {
		m, err := LoadCourseManifest(os.DirFS(courses + id))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if id == "v020" && (m.Teacher != "" || m.ShowAllowlist != nil || m.VM != nil || m.Telemetry != nil || m.Exporters() != nil) {
			t.Errorf("manifest = %+v", m)
		}
		off, zero := false, 0
		want := Manifest{
			ID: "m1-hello", Course: id, Module: "M1", Title: "Hello", Summary: "Create a file on one node.",
			Topology: "m1-hello.clab.yml", Telemetry: &off,
			Ready: Ready{Timeout: Duration(defaultReadyTimeout), Probes: []Probe{{Node: "n1", Cmd: "true"}}},
			Tasks: []Task{{ID: "t1", Title: "Create the file"}},
			Checks: []Check{{ID: "hello", Task: "t1", Desc: "/tmp/hello exists on n1", Node: "n1", Cmd: "test -f /tmp/hello",
				Timeout: Duration(defaultCheckTimeout), Expect: Expect{Exit: &zero}, Hints: []string{"create /tmp/hello on n1"}}},
			Solution: []Step{{Task: "t1", Node: "n1", Cmd: "touch /tmp/hello"}},
		}
		ls := loadCourse(t, id)
		if len(ls) != 1 || !reflect.DeepEqual(ls[0].Manifest, want) || ls[0].TelemetryEnabled() {
			t.Errorf("%s: labs = %+v", id, ls)
		}
	}
}

const minimal = "id: compute\ntitle: Compute\nversion: 1.0.0\n"

// wantField loads fsys and expects a *FieldError that names want.
func wantField(t *testing.T, fsys fstest.MapFS, want string) {
	t.Helper()
	_, err := LoadCourseManifest(fsys)
	var fe *FieldError
	if !errors.As(err, &fe) || !strings.HasPrefix(err.Error(), "course.yaml: ") || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want a field error naming %q", err, want)
	}
}

func manifestFS(extra string, files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{CourseFile: {Data: []byte(minimal + extra)}}
	for name, data := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(data)}
	}
	return fsys
}

func TestCourseManifestRejectsPaths(t *testing.T) {
	const dash = "telemetry: {exporters: [host], dashboards: d}\n"
	for _, tc := range []struct {
		name, yaml, want string
		files            map[string]string
	}{
		{"teacher outside", "teacher: ../x\n", "teacher", nil},
		{"teacher absolute", "teacher: /etc/passwd\n", "teacher", nil},
		{"teacher missing", "teacher: teacher/missing.md\n", "teacher", nil},
		{"teacher directory", "teacher: teacher\n", "teacher", map[string]string{"teacher/a.md": "a"}},
		{"teacher too big", "teacher: t.md\n", "teacher", map[string]string{"t.md": strings.Repeat("x", 65<<10)}},
		{"teacher not UTF-8", "teacher: t.md\n", "teacher", map[string]string{"t.md": "\xff"}},
		{"dashboards outside", "telemetry: {exporters: [host], dashboards: ../d}\n", "telemetry.dashboards", nil},
		{"dashboards missing", dash, "telemetry.dashboards", nil},
		{"dashboards file", dash, "telemetry.dashboards", map[string]string{"d": "{}"}},
		{"bad json", dash, "telemetry.dashboards", map[string]string{"d/bad.json": "{"}},
		{"big json", dash, "telemetry.dashboards", map[string]string{"d/big.json": `"` + strings.Repeat("x", 1<<20) + `"`}},
		{"same name twice", dash, "telemetry.dashboards", map[string]string{"d/a.json": "{}", "d/sub/a.json": "{}"}},
	} {
		t.Run(tc.name, func(t *testing.T) { wantField(t, manifestFS(tc.yaml, tc.files), tc.want) })
	}
	many := map[string]string{}
	for i := range 65 {
		many[fmt.Sprintf("d/%d.json", i)] = "{}"
	}
	wantField(t, manifestFS(dash, many), "telemetry.dashboards")
	for name, link := range map[string]string{"teacher": "teacher: t.md\n", "telemetry.dashboards": dash} {
		fsys := manifestFS(link, map[string]string{"real.md": "x", "real/a.json": "{}"})
		fsys["t.md"] = &fstest.MapFile{Data: []byte("real.md"), Mode: fs.ModeSymlink}
		fsys["d"] = &fstest.MapFile{Data: []byte("real"), Mode: fs.ModeSymlink}
		wantField(t, fsys, name+": ")
	}
}

func TestCourseManifestReservesTopologyDashboard(t *testing.T) {
	for _, file := range []string{"d/topology.json", "d/sub/topology.json"} {
		files := map[string]string{file: "{}"}
		wantField(t, manifestFS("telemetry: {exporters: [host, swd], dashboards: d}\n", files), "topology.json")
		if _, err := LoadCourseManifest(manifestFS("telemetry: {exporters: [host], dashboards: d}\n", files)); err != nil {
			t.Errorf("%s without swd: %v", file, err)
		}
	}
}

func TestCourseManifestRejectsAllowlist(t *testing.T) {
	wantField(t, manifestFS(`show_allowlist: ["sh -c id"]`, nil), "show_allowlist[0]")
}

func TestCourseManifestRejectsVMAndTelemetry(t *testing.T) {
	for yaml, want := range map[string]string{
		"vm: {profile: big}":                   "vm.profile",
		"vm: {memory_gib: 1}":                  "vm.memory_gib",
		"vm: {memory_gib: 65}":                 "vm.memory_gib",
		"vm: {swap_gib: 17}":                   "vm.swap_gib",
		"vm: {swap_gib: -1}":                   "vm.swap_gib",
		`vm: {modules: ["Bad-Mod"]}`:           "vm.modules",
		"vm: big":                              "cannot unmarshal",
		"telemetry: {exporters: []}":           "telemetry.exporters",
		"telemetry: {}":                        "telemetry.exporters",
		"telemetry: {exporters: [host, host]}": "telemetry.exporters",
		"telemetry: {exporters: [prom]}":       "telemetry.exporters",
	} {
		wantField(t, manifestFS(yaml+"\n", nil), want)
	}
}

func TestCoreCheckedBeforeFields(t *testing.T) {
	for _, extra := range []string{"telemetry: {exporters: [future]}\n", "telemetry: {exporters: future}\n"} {
		m, err := LoadCourseManifest(manifestFS("core: \">=99.0.0\"\n"+extra, nil))
		var fe *FieldError
		if !errors.As(err, &fe) || m == nil || m.ID != "compute" || m.Core != ">=99.0.0" {
			t.Errorf("%q: manifest = %+v, %v", extra, m, err)
		}
	}
	m, err := LoadCourseManifest(manifestFS("core: \"~1\"\nshow_allowlist: [sh]\n", nil))
	var fe *FieldError
	if m != nil || err == nil || errors.As(err, &fe) {
		t.Errorf("a C1 problem must stay a plain error: %+v, %v", m, err)
	}
}

// growing is a file system whose files are larger than their Lstat says.
type growing struct {
	fstest.MapFS
	size int
}

func (g growing) Open(name string) (fs.File, error) {
	if name != "t.md" {
		return g.MapFS.Open(name)
	}
	return fstest.MapFS{name: {Data: []byte(strings.Repeat("x", g.size))}}.Open(name)
}

func TestReadTeacherLimited(t *testing.T) {
	fsys := manifestFS("teacher: t.md\n", map[string]string{"t.md": "x"})
	wantErr := "teacher"
	_, err := LoadCourseManifest(growing{fsys, 65 << 10})
	if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Errorf("err = %v", err)
	}
	if _, err := ReadTeacher(growing{fsys, 65 << 10}, "t.md"); err == nil {
		t.Error("ReadTeacher took a file over the limit")
	}
	if data, err := ReadTeacher(growing{fsys, 64 << 10}, "t.md"); err != nil || len(data) != 64<<10 {
		t.Errorf("len %d err %v", len(data), err)
	}
}
