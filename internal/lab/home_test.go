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
