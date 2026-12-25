// SPDX-License-Identifier: Apache-2.0

package lab

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func homeEnv(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestResolveHomeDefault(t *testing.T) {
	got, err := ResolveHome(homeEnv(map[string]string{"HOME": "/Users/u"}), "darwin")
	if err != nil || got != "/Users/u/.mira-lab" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestResolveHomeIgnoresMIRA_HOME(t *testing.T) {
	got, err := ResolveHome(homeEnv(map[string]string{"HOME": "/Users/u", "MIRA_HOME": "/Users/u/.mira"}), "darwin")
	if err != nil || got != "/Users/u/.mira-lab" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestResolveHomeRefusesRdmaHome(t *testing.T) {
	for _, home := range []string{"/Users/u/.mira", "/Users/u/.mira/"} {
		got, err := ResolveHome(homeEnv(map[string]string{"HOME": "/Users/u", "MIRA_LAB_HOME": home}), "darwin")
		if err == nil || got != "" || !strings.Contains(err.Error(), "clab-mira-rdma") {
			t.Errorf("%s: got %q, %v", home, got, err)
		}
	}
}

func TestGuardHomeRefusesRdmaLayout(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"progress.json", "state.json"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	list := func() []string {
		es, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range es {
			names = append(names, e.Name())
		}
		return names
	}
	before := list()
	if err := GuardHome(dir); err == nil || !strings.Contains(err.Error(), "clab-mira-rdma") {
		t.Errorf("err = %v", err)
	}
	if after := list(); !slices.Equal(before, after) {
		t.Errorf("home changed: %v -> %v", before, after)
	}
	for _, ok := range []string{t.TempDir(), filepath.Join(t.TempDir(), "missing")} {
		if err := GuardHome(ok); err != nil {
			t.Errorf("GuardHome(%s) = %v", ok, err)
		}
	}
}

func TestResolveHomeRefusesRdmaAliases(t *testing.T) {
	// ~/.mira does not exist: only the path text can tell.
	for _, c := range []struct{ goos, home string }{
		{"darwin", "/Users/u/x/../.mira"},
		{"darwin", "/Users/u/.MIRA"},
		{"darwin", "/users/U/.Mira/sub"},
		{"darwin", "/Users/u/.mira/anything"},
		{"linux", "/Users/u/.mira/anything/deeper"},
	} {
		got, err := ResolveHome(homeEnv(map[string]string{"HOME": "/Users/u", "MIRA_LAB_HOME": c.home}), c.goos)
		if err == nil || !strings.Contains(err.Error(), "clab-mira-rdma") {
			t.Errorf("%s %s: got %q, %v", c.goos, c.home, got, err)
		}
	}
	for _, c := range []struct{ goos, home string }{
		{"linux", "/Users/u/.MIRA"}, // another directory on a case-sensitive filesystem
		{"darwin", "/Users/u/.mira-lab/x"},
		{"darwin", "/Users/u/.mirage"},
	} {
		if _, err := ResolveHome(homeEnv(map[string]string{"HOME": "/Users/u", "MIRA_LAB_HOME": c.home}), c.goos); err != nil {
			t.Errorf("%s %s: %v", c.goos, c.home, err)
		}
	}
}

func TestResolveHomeRefusesSymlinksIntoRdmaHome(t *testing.T) {
	user := t.TempDir()
	link := func(target, name string) string {
		p := filepath.Join(user, name)
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	rdma := filepath.Join(user, ".mira")
	if err := os.MkdirAll(filepath.Join(rdma, "labs"), 0o755); err != nil {
		t.Fatal(err)
	}
	direct := link(rdma, "direct")
	inner := link(filepath.Join(rdma, "labs"), "inner")
	for _, home := range []string{direct, filepath.Join(direct, "new"), inner, filepath.Join(inner, "new")} {
		got, err := ResolveHome(homeEnv(map[string]string{"HOME": user, "MIRA_LAB_HOME": home}), "linux")
		if err == nil || !strings.Contains(err.Error(), "clab-mira-rdma") {
			t.Errorf("%s: got %q, %v", home, got, err)
		}
	}
	// The default home is checked too.
	link(rdma, ".mira-lab")
	if _, err := ResolveHome(homeEnv(map[string]string{"HOME": user}), "linux"); err == nil {
		t.Error("default ~/.mira-lab pointing at ~/.mira: want error")
	}
}

func TestResolveHomeRefusesTargetOfSymlinkedRdmaHome(t *testing.T) {
	user := t.TempDir()
	target := filepath.Join(user, "data")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(user, ".mira")); err != nil {
		t.Fatal(err)
	}
	for _, home := range []string{target, filepath.Join(target, "sub")} {
		if _, err := ResolveHome(homeEnv(map[string]string{"HOME": user, "MIRA_LAB_HOME": home}), "linux"); err == nil {
			t.Errorf("%s: want error", home)
		}
	}
}
