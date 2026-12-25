// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bytes"
	"context"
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
