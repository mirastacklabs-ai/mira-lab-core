// SPDX-License-Identifier: Apache-2.0

package labspec

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

const courses = "../testdata/courses/"

func TestLoadCourseManifest(t *testing.T) {
	m, err := LoadCourseManifest(os.DirFS(courses + "alpha"))
	if err != nil {
		t.Fatal(err) // C2 keys (vm, show_allowlist) must be ignored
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
