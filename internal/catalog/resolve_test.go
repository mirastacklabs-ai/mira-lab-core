// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func resolve(t *testing.T, c *Catalog, name string) string {
	t.Helper()
	co, l, err := c.Resolve(name)
	if err != nil {
		t.Fatalf("Resolve(%q): %v", name, err)
	}
	if co.ID != l.Course {
		t.Errorf("Resolve(%q): course %s, lab of %s", name, co.ID, l.Course)
	}
	return l.QualifiedID()
}

func TestResolveQualified(t *testing.T) {
	c := open(t, home(t, "alpha", "beta"), nil)
	for name, want := range map[string]string{"alpha/m1": "alpha/m1-hello", "ALPHA/M1-HELLO": "alpha/m1-hello", "beta/m2": "beta/m2-world"} {
		if got := resolve(t, c, name); got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
	}
}

func TestResolveAmbiguous(t *testing.T) {
	c := open(t, home(t, "alpha", "beta"), nil)
	_, _, err := c.Resolve("m1")
	want := `ambiguous lab "m1": alpha/m1-hello, beta/m1-hello; name it as <course>/<lab>`
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %s", err, want)
	}
}

// Two labs of one module in one course: the alias names neither, even in the current course.
func TestResolveAmbiguousWithinCourse(t *testing.T) {
	l := home(t, "alpha")
	dir := filepath.Join(l.Content("alpha"), "labs", "m1-other")
	copyTree(t, fixtures+"alpha/labs/m1-hello", dir)
	data, err := os.ReadFile(filepath.Join(dir, "lab.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "lab.yaml"), strings.Replace(string(data), "id: m1-hello", "id: m1-other", 1))
	c := open(t, l, nil)
	for _, name := range []string{"m1", "alpha/m1"} {
		if _, _, err := c.Resolve(name); err == nil || !strings.Contains(err.Error(), "ambiguous lab") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if got := resolve(t, c, "m1-other"); got != "alpha/m1-other" {
		t.Errorf("by id: %s", got)
	}
}

func TestResolvePrefersCurrent(t *testing.T) {
	l := home(t, "alpha", "beta")
	write(t, l.Current(), "beta\n")
	if got := resolve(t, open(t, l, nil), "m1"); got != "beta/m1-hello" {
		t.Errorf("current beta: %s", got)
	}
	write(t, l.Current(), "alpha\n")
	c := open(t, l, nil)
	if got := resolve(t, c, "m1"); got != "alpha/m1-hello" {
		t.Errorf("current alpha: %s", got)
	}
	if got := resolve(t, c, "m2"); got != "beta/m2-world" {
		t.Errorf("unique wins: %s", got)
	}
}

// A broken current course is reported: a bare name must not quietly start another course's lab.
func TestResolveCurrentBroken(t *testing.T) {
	l := home(t, "alpha", "badmatch")
	write(t, l.Current(), "badmatch\n")
	c := open(t, l, embeddedFix(t))
	broken := c.find("badmatch").Err
	if broken == nil {
		t.Fatal("badmatch loads")
	}
	want := "current course badmatch is broken: " + broken.Error() + "; reinstall it with mira course add, or name the lab as <course>/<lab>"
	for _, name := range []string{"m1", "m1-hello", "m9"} {
		if _, _, err := c.Resolve(name); err == nil || err.Error() != want {
			t.Errorf("%s: err = %v, want %s", name, err, want)
		}
	}
	if _, err := c.Current(); err == nil || err.Error() != want {
		t.Errorf("Current: err = %v", err)
	}
	if got := resolve(t, c, "alpha/m1"); got != "alpha/m1-hello" {
		t.Errorf("qualified: %s", got)
	}
}

func TestResolveUnknown(t *testing.T) {
	c := open(t, home(t, "alpha", "beta"), nil)
	all := "alpha/m1-hello, beta/m1-hello, beta/m2-world"
	for name, want := range map[string]string{
		"nosuch/m1": `unknown course "nosuch" (installed: alpha, beta)`,
		"m9":        `unknown lab "m9" (available: ` + all + `); see mira lab list --all`,
		"alpha/m2":  `unknown lab "alpha/m2" (available: alpha/m1-hello); see mira lab list --all`,
	} {
		if _, _, err := c.Resolve(name); err == nil || err.Error() != want {
			t.Errorf("%s: err = %v, want %s", name, err, want)
		}
	}
}
