// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/vmprofile"
)

type vmCall struct {
	name, action string
	script       []byte
	env          []string
}

// fakeVMExec replaces the process runner of `mira vm`: no test runs the VM script.
func fakeVMExec(t *testing.T, err error) *[]vmCall {
	t.Helper()
	var calls []vmCall
	old := vmExec
	t.Cleanup(func() { vmExec = old })
	vmExec = func(_ context.Context, name string, args, env []string, _ io.Reader, _, _ io.Writer) error {
		data, rerr := os.ReadFile(args[0])
		if rerr != nil {
			t.Fatal(rerr)
		}
		calls = append(calls, vmCall{name, args[1], data, env})
		return err
	}
	return &calls
}

func TestVMDryRunCommand(t *testing.T) {
	calls := fakeVMExec(t, nil)
	t.Setenv("MIRA_LAB_HOME", t.TempDir())
	t.Setenv("MIRA_ARCH", "")
	if code, _, errs := runApp(Options{}, "course", "add", "../testdata/courses/alpha"); code != 0 {
		t.Fatal(errs)
	}
	code, out, errs := runApp(Options{}, "vm", "up", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	want := "profile mira-lab (aarch64, vz): 4 CPU, 8 GiB, swap 0 GiB, disk 40 GiB; modules: none\n"
	if !strings.HasPrefix(out, want) {
		t.Errorf("out %q", out)
	}
	if len(*calls) != 1 {
		t.Fatalf("calls %d", len(*calls))
	}
	c := (*calls)[0]
	if c.name != "bash" || c.action != "up" || !bytes.Equal(c.script, vmprofile.Script) {
		t.Errorf("call %s %s", c.name, c.action)
	}
	for _, kv := range []string{"MIRA_VM_PROFILE=mira-lab", "MIRA_VM_DRY_RUN=1"} {
		if !slices.Contains(c.env, kv) {
			t.Errorf("env lacks %s", kv)
		}
	}
	// The needs of every installed course, not only the current one.
	if code, _, errs := runApp(Options{}, "course", "add", "../testdata/courses/hostonly"); code != 0 {
		t.Fatal(errs)
	}
	_, out, _ = runApp(Options{}, "vm", "up", "--dry-run")
	want = "profile mira-lab (aarch64, vz): 4 CPU, 8 GiB, swap 1 GiB, disk 40 GiB; modules: br_netfilter\n"
	if !strings.HasPrefix(out, want) {
		t.Errorf("out %q", out)
	}
}

func TestVMCommandArchAndActions(t *testing.T) {
	calls := fakeVMExec(t, nil)
	t.Setenv("MIRA_LAB_HOME", t.TempDir())
	t.Setenv("MIRA_ARCH", "x86_64")
	t.Setenv("MIRA_VM_DRY_RUN", "1") // only --dry-run decides
	for _, args := range [][]string{{"vm", "status"}, {"vm", "down", "--arch", "aarch64"}} {
		if code, _, errs := runApp(Options{}, args...); code != 0 {
			t.Fatalf("%v: %s", args, errs)
		}
	}
	for i, want := range []struct{ action, profile string }{{"status", "mira-lab-amd64"}, {"down", "mira-lab"}} {
		c := (*calls)[i]
		// exec keeps the last value of a repeated key.
		if c.action != want.action || lastEnv(c.env, "MIRA_VM_PROFILE") != want.profile || lastEnv(c.env, "MIRA_VM_DRY_RUN") != "0" {
			t.Errorf("call %d: %s %q", i, c.action, lastEnv(c.env, "MIRA_VM_PROFILE"))
		}
	}
	if code, _, errs := runApp(Options{}, "vm", "up", "--arch", "mips"); code != 2 || !strings.Contains(errs, "mips") {
		t.Errorf("bad arch: %d %q", code, errs)
	}
	if len(*calls) != 2 {
		t.Errorf("a bad arch ran the script: %d calls", len(*calls))
	}
}

func lastEnv(env []string, key string) string {
	v := ""
	for _, kv := range env {
		if rest, ok := strings.CutPrefix(kv, key+"="); ok {
			v = rest
		}
	}
	return v
}

func TestDoctorUsesCurrentCourseVM(t *testing.T) {
	installCopy(t)
	if code, _, errs := runApp(Options{}, "course", "add", "../testdata/courses/hostonly"); code != 0 {
		t.Fatal(errs)
	}
	_, out, _ := runApp(Options{}, "doctor", "--json")
	if !strings.Contains(out, `"vm.memory"`) {
		t.Errorf("no vm row:\n%s", out)
	}
}

func TestVMStatusAndDownSkipTheCatalog(t *testing.T) {
	calls := fakeVMExec(t, nil)
	t.Setenv("MIRA_LAB_HOME", "not-absolute") // any read of the home fails
	for _, action := range []string{"status", "down"} {
		if code, _, errs := runApp(Options{}, "vm", action); code != 0 {
			t.Errorf("%s: %s", action, errs)
		}
	}
	if code, _, _ := runApp(Options{}, "vm", "up"); code != 2 || len(*calls) != 2 {
		t.Errorf("up: code %d, %d calls", code, len(*calls))
	}
}

func TestVMUpNamesLabsActiveElsewhere(t *testing.T) {
	fakeVMExec(t, nil)
	home := installCopy(t)
	t.Setenv("MIRA_ARCH", "")
	writeActive(t, home, "colima-mira", "alpha", "m1-hello")
	code, _, errs := runApp(Options{}, "vm", "up")
	if code != 0 || !strings.Contains(errs, "lab alpha/m1-hello is active on docker context colima-mira; add --context colima-mira") {
		t.Errorf("code %d, stderr %q", code, errs)
	}
	writeActive(t, home, "colima-mira-lab", "alpha", "m1-hello")
	if _, _, errs := runApp(Options{}, "vm", "up"); errs != "" {
		t.Errorf("a lab on the VM's own context: %q", errs)
	}
}

func TestLabCommandsNameTheContextOfTheActiveLab(t *testing.T) {
	home := installCopy(t, "alpha")
	writeActive(t, home, "colima-mira", "alpha", "m1-hello")
	want := "lab alpha/m1-hello is active on docker context colima-mira; add --context colima-mira"
	for _, args := range [][]string{
		{"lab", "status"}, {"lab", "check"}, {"lab", "hint"}, {"lab", "reset"}, {"lab", "solution"}, {"lab", "stop"},
		{"course", "redo", "t1"},
	} {
		args = append(args, "--context", "other")
		code, _, errs := runApp(Options{}, args...)
		if code != 2 || !strings.Contains(errs, "no active lab") || !strings.Contains(errs, want) {
			t.Errorf("%v: code %d, stderr %q", args, code, errs)
		}
	}
	// A lab on the current context cannot be named with --context.
	writeActive(t, home, "@current", "alpha", "m1-hello")
	if _, _, errs := runApp(Options{}, "lab", "status", "--context", "other"); !strings.Contains(errs, "on the current docker context") {
		t.Errorf("stderr %q", errs)
	}
}

func TestContextFallbackNotices(t *testing.T) {
	oldOS, oldInspect := hostOS, inspectContext
	t.Cleanup(func() { hostOS, inspectContext = oldOS, oldInspect })
	hostOS = "darwin"
	cases := []struct {
		name, stderr string
		err          error
		want         string
		says         []string
		lines        int
	}{
		{"core VM", "", nil, "colima-mira-lab", nil, 0},
		{"not found", `context "colima-mira-lab": context not found: open /x: no such file or directory`, errors.New("exit status 1"),
			"colima-mira", []string{"colima-mira-lab not found", "using colima-mira", "mira vm up"}, 1},
		{"old wording", `context "colima-mira-lab" does not exist`, errors.New("exit status 1"),
			"colima-mira", []string{"not found"}, 1},
		{"broken docker", "permission denied", errors.New("exit status 1"),
			"colima-mira", []string{"warning:", "permission denied", "using colima-mira"}, 1},
		{"timeout", "", context.DeadlineExceeded, "colima-mira", []string{"warning:", "deadline"}, 1},
	}
	for _, c := range cases {
		lookups := 0
		inspectContext = func(context.Context, string) (string, error) { lookups++; return c.stderr, c.err }
		var errb bytes.Buffer
		resetContextLookups(&errb)
		env := func(string) string { return "" }
		for range 2 { // one command resolves the context more than once
			if got := dockerContextFor("", env); got != c.want {
				t.Errorf("%s: context %q, want %q", c.name, got, c.want)
			}
		}
		if n := strings.Count(errb.String(), "\n"); n != c.lines || lookups != 1 {
			t.Errorf("%s: %d lines, %d lookups: %q", c.name, n, lookups, errb.String())
		}
		for _, w := range c.says {
			if !strings.Contains(errb.String(), w) {
				t.Errorf("%s: %q lacks %q", c.name, errb.String(), w)
			}
		}
	}
	resetContextLookups(io.Discard)
}
