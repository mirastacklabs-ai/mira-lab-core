// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

// stubContext makes this a Mac whose docker answers the context lookup with stderr and err.
func stubContext(t *testing.T, stderr string, err error) *int {
	t.Helper()
	oldOS, oldInspect := hostOS, inspectContext
	t.Cleanup(func() { hostOS, inspectContext = oldOS, oldInspect; resetContextLookups() })
	lookups := 0
	hostOS = "darwin"
	inspectContext = func(ctx context.Context, _ string) (string, error) {
		lookups++
		if d, ok := ctx.Deadline(); !ok || time.Until(d) < 2*time.Second {
			t.Errorf("lookup deadline %v %v, want 3 s", time.Until(d), ok)
		}
		return stderr, err
	}
	resetContextLookups()
	return &lookups
}

func TestContextFallback(t *testing.T) {
	exit := errors.New("exit status 1")
	cases := []struct {
		name, stderr string
		err          error
		want         string
		fails        []string // substrings of the error; nil = no error
		note         bool
	}{
		{"core VM", "", nil, "colima-mira-lab", nil, false},
		{"not found", `context "colima-mira-lab": context not found: open /x: no such file or directory`, exit, "colima-mira", nil, true},
		{"old wording", `context "colima-mira-lab" does not exist`, exit, "colima-mira", nil, true},
		{"broken docker", "permission denied", exit, "", []string{"permission denied", "colima-mira-lab", "--context"}, false},
		{"something else is missing", "socket /x does not exist", exit, "", []string{"socket /x", "--context"}, false},
		{"timeout", "", context.DeadlineExceeded, "", []string{"deadline", "--context"}, false},
	}
	for _, c := range cases {
		lookups := stubContext(t, c.stderr, c.err)
		env := func(string) string { return "" }
		for range 2 { // one command resolves the context more than once
			got, err := dockerContextFor("", env)
			if got != c.want || (err != nil) != (c.fails != nil) {
				t.Errorf("%s: context %q, err %v", c.name, got, err)
			}
			for _, w := range c.fails {
				if err != nil && !strings.Contains(err.Error(), w) {
					t.Errorf("%s: error %q lacks %q", c.name, err, w)
				}
			}
		}
		var errb bytes.Buffer
		noteContextFallback(&errb)
		noteContextFallback(&errb)
		want := ""
		if c.note {
			want = "mira: docker context colima-mira-lab not found, using colima-mira (`mira vm up` creates core's VM)\n"
		}
		if errb.String() != want || *lookups != 1 {
			t.Errorf("%s: %d lookups, note %q", c.name, *lookups, errb.String())
		}
		if got, err := dockerContextFor("mine", env); got != "mine" || err != nil {
			t.Errorf("%s: --context gives %q, %v", c.name, got, err)
		}
	}
}

func TestContextNoticeOnlyFromLabStartsDoctorVM(t *testing.T) {
	installCopy(t, "alpha")
	t.Setenv("MIRA_DOCKER_CONTEXT", "")
	t.Setenv("MIRA_ARCH", "")
	fakeVMExec(t, nil)
	stubContext(t, "context not found", errors.New("exit status 1"))
	for _, c := range []struct {
		args   []string
		notice bool
	}{
		{[]string{"lab", "start", "alpha/m1-hello"}, true},
		{[]string{"course", "resume", "alpha/m1-hello"}, true},
		{[]string{"course", "redo", "t1"}, true},
		{[]string{"lab", "reset"}, true},
		{[]string{"lab", "verify", "alpha/m1-hello"}, true},
		{[]string{"doctor"}, true},
		{[]string{"vm", "status"}, true},
		{[]string{"vm", "up"}, false}, // it creates the VM the notice asks for
		{[]string{"lab", "status"}, false},
		{[]string{"lab", "check"}, false},
		{[]string{"lab", "stop", "--force"}, false},
		{[]string{"course"}, false},
		{[]string{"course", "export"}, false},
	} {
		_, _, errs := runApp(Options{}, c.args...)
		want := 0
		if c.notice {
			want = 1
		}
		if got := strings.Count(errs, "colima-mira-lab not found"); got != want {
			t.Errorf("%v: %d notices, want %d, stderr %q", c.args, got, want, errs)
		}
	}
}

func TestLabCommandsFailWhenTheContextCannotBeChecked(t *testing.T) {
	installCopy(t, "alpha")
	t.Setenv("MIRA_DOCKER_CONTEXT", "")
	stubContext(t, "permission denied", errors.New("exit status 1"))
	for _, args := range [][]string{{"lab", "start", "alpha/m1-hello"}, {"lab", "stop", "--force"}, {"lab", "status"}, {"course", "redo", "t1"}} {
		code, _, errs := runApp(Options{}, args...)
		if code != 2 || !strings.Contains(errs, "permission denied") || !strings.Contains(errs, "--context") {
			t.Errorf("%v: code %d, stderr %q", args, code, errs)
		}
	}
}

func TestVMUpNamesABrokenCourse(t *testing.T) {
	home := installCopy(t, "alpha")
	if err := os.MkdirAll(filepath.Join(home, "courses", "bad", "content"), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeVMExec(t, nil)
	code, _, errs := runApp(Options{}, "vm", "up")
	if code != 0 || !strings.Contains(errs, "note: course bad is broken, its vm needs are not counted\n") {
		t.Errorf("code %d, stderr %q", code, errs)
	}
}

// hangingDocker puts a docker that never answers on PATH and makes this a Mac.
func hangingDocker(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	// No exec: the child keeps the pipes open after the shell is killed, like a docker CLI plugin.
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\nsleep 10\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MIRA_DOCKER_CONTEXT", "")
	old := hostOS
	t.Cleanup(func() { hostOS = old; resetContextLookups() })
	hostOS = "darwin"
}

func TestCommandsWithoutDockerIgnoreAHangingDocker(t *testing.T) {
	installCopy(t, "alpha")
	hangingDocker(t)
	for _, args := range [][]string{
		{"course", "use", "alpha"}, {"course", "list"}, {"lab", "list"}, {"course"}, {"course", "export"},
		{"course", "forget", "--yes"}, {"course", "check", "../testdata/courses/alpha"}, {"version"},
		{"course", "add", "../testdata/courses/beta"}, {"course", "remove", "beta"},
	} {
		start := time.Now()
		code, _, errs := runApp(Options{}, args...)
		if d := time.Since(start); code != 0 || d > 2*time.Second {
			t.Errorf("%v: code %d after %v, stderr %q", args, code, d, errs)
		}
	}
}

func TestLabCommandGivesUpOnAHangingDocker(t *testing.T) {
	installCopy(t, "alpha")
	hangingDocker(t)
	start := time.Now()
	code, _, errs := runApp(Options{}, "lab", "status")
	if d := time.Since(start); code != 2 || d > 6*time.Second || !strings.Contains(errs, "--context") {
		t.Errorf("code %d after %v, stderr %q", code, d, errs)
	}
}
