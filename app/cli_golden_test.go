// SPDX-License-Identifier: Apache-2.0

package app

import (
	"encoding/json"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/catalog"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/course"
)

var updateGolden = flag.Bool("update", false, "rewrite the CLI goldens in testdata/cli")

func cliGolden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", "cli", name+".golden")
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s mismatch\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

// cliEnv is a throwaway $HOME holding core's home and the two course sources.
type cliEnv struct{ root, home, alpha, beta string }

func newCLIEnv(t *testing.T) cliEnv {
	t.Helper()
	root := t.TempDir()
	e := cliEnv{root: root, home: filepath.Join(root, "home"), alpha: filepath.Join(root, "src", "alpha")}
	t.Setenv("HOME", root)
	t.Setenv("MIRA_LAB_HOME", e.home)
	t.Setenv("NO_COLOR", "1")
	if err := os.CopyFS(e.alpha, os.DirFS("../testdata/courses/alpha")); err != nil {
		t.Fatal(err)
	}
	e.beta = filepath.Join(root, "src", "beta.tar.gz")
	if err := os.Rename(tarball(t, "../testdata/courses/beta"), e.beta); err != nil {
		t.Fatal(err)
	}
	return e
}

// run runs `mira args...` without an embedded course and returns stdout with the temporary paths replaced.
func (e cliEnv) run(t *testing.T, args ...string) string {
	t.Helper()
	code, out, errs := runApp(Options{}, args...)
	if code != 0 {
		t.Fatalf("%v: code=%d out=%q err=%q", args, code, out, errs)
	}
	return strings.ReplaceAll(strings.ReplaceAll(out, e.home, "$MIRA_LAB_HOME"), e.root, "$HOME")
}

func (e cliEnv) addBoth(t *testing.T) {
	t.Helper()
	e.run(t, "course", "add", e.alpha)
	e.run(t, "course", "add", e.beta)
}

func TestCLIGolden(t *testing.T) {
	e := newCLIEnv(t)
	for _, c := range []struct {
		name string
		args []string
	}{
		{"root.help", []string{"--help"}},
		{"lab.help", []string{"lab", "--help"}},
		{"course.help", []string{"course", "--help"}},
	} {
		cliGolden(t, c.name, e.run(t, c.args...))
	}
	e.addBoth(t)
	for _, c := range []struct {
		name string
		args []string
	}{
		{"course-list", []string{"course", "list"}},
		{"course-alpha", []string{"course", "--course", "alpha"}},
		{"course-beta", []string{"course", "--course", "beta"}},
		{"lab-list-all", []string{"lab", "list", "--all"}},
	} {
		cliGolden(t, c.name, e.run(t, c.args...))
	}
}

// outside lists the files of the temporary $HOME that are not below core's home, with their content.
func (e cliEnv) outside(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(e.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == e.home {
			return fs.SkipDir
		}
		var data []byte
		if !d.IsDir() {
			data, err = os.ReadFile(p)
		}
		files[p] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TestTwoCoursesSideBySide is the C1 exit test: two installed courses keep separate maps and progress.
func TestTwoCoursesSideBySide(t *testing.T) {
	e := newCLIEnv(t)
	before := e.outside(t)
	e.addBoth(t)

	cat, err := openCatalog(Options{}, os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	_, l, err := cat.Resolve("alpha/m1-hello")
	if err != nil {
		t.Fatal(err)
	}
	layout := catalog.Layout{Root: e.home}
	p := course.NewProgress()
	p.RecordCheck(l, "hello", true, course.ByLearner, time.Now())
	p.Refresh(l)
	if err := (course.File{Path: layout.Progress("alpha")}).Save(p); err != nil {
		t.Fatal(err)
	}

	check := func(id string, total, done int) {
		t.Helper()
		var m course.Map
		if err := json.Unmarshal([]byte(e.run(t, "course", "--course", id, "--json")), &m); err != nil {
			t.Fatal(err)
		}
		if m.Course != id || m.Total != total || m.Done != done {
			t.Errorf("%s: course=%q total=%d done=%d", id, m.Course, m.Total, m.Done)
		}
	}
	_, l2, err := cat.Resolve("beta/m2-world")
	if err != nil {
		t.Fatal(err)
	}
	pb := course.NewProgress()
	pb.RecordCheck(l2, "hello", false, course.ByLearner, time.Now())
	if err := (course.File{Path: layout.Progress("beta")}).Save(pb); err != nil {
		t.Fatal(err)
	}
	check("alpha", 1, 1)
	check("beta", 2, 0)

	// Each course has its own progress file; alpha's m1-hello is not beta's, although both have that lab id.
	for id, want := range map[string]bool{"alpha": true, "beta": false} {
		path := filepath.Join(e.home, "courses", id, "progress.json")
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s progress file: %v", id, err)
		}
		p, err := (course.File{Path: path}).Load()
		if err != nil || (p.Labs["m1-hello"] != nil) != want {
			t.Errorf("%s progress: %v %v", id, p, err)
		}
	}

	// Forgetting one course's notes leaves the other course alone.
	e.run(t, "course", "forget", "--course", "beta", "--yes")
	check("alpha", 1, 1)

	if after := e.outside(t); !reflect.DeepEqual(before, after) {
		t.Errorf("written outside MIRA_LAB_HOME: before %d entries, after %d", len(before), len(after))
	}
	if _, err := os.Stat(filepath.Join(e.root, ".mira")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("~/.mira: %v", err)
	}
}
