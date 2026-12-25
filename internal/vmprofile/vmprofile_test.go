// SPDX-License-Identifier: Apache-2.0

package vmprofile

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

func twoCourses() []*labspec.VMNeeds {
	return []*labspec.VMNeeds{
		{MemoryGiB: 6, Modules: []string{"sch_netem"}},
		nil, // a course without needs
		{SwapGiB: 2, Modules: []string{"sch_netem", "br_netfilter"}},
	}
}

func TestResolvePlan(t *testing.T) {
	p, err := Resolve("default", "aarch64", twoCourses())
	if err != nil {
		t.Fatal(err)
	}
	want := Plan{Profile: "mira-lab", Arch: "aarch64", VMType: "vz", CPU: 4, MemoryGiB: 8, DiskGiB: 40, SwapGiB: 2,
		Modules: []string{"br_netfilter", "sch_netem"},
		Sysctls: map[string]string{"kernel.perf_event_paranoid": "1", "kernel.kptr_restrict": "0"}}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("plan %+v, want %+v", p, want)
	}
	p, err = Resolve("", "x86_64", []*labspec.VMNeeds{{MemoryGiB: 12}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Profile != "mira-lab-amd64" || p.VMType != "qemu" || p.CPU != 4 || p.MemoryGiB != 12 || p.DiskGiB != 40 {
		t.Errorf("amd64 plan %+v", p)
	}
	for _, bad := range [][2]string{{"big", "aarch64"}, {"default", "riscv64"}} {
		if _, err := Resolve(bad[0], bad[1], nil); err == nil {
			t.Errorf("Resolve(%q, %q): no error", bad[0], bad[1])
		}
	}
}

func TestPlanEnv(t *testing.T) {
	p, err := Resolve("default", "aarch64", twoCourses())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"MIRA_VM_PROFILE=mira-lab", "MIRA_VM_ARCH=aarch64", "MIRA_VM_TYPE=vz", "MIRA_VM_CPU=4",
		"MIRA_VM_MEMORY=8", "MIRA_VM_DISK=40", "MIRA_VM_SWAP=2", "MIRA_VM_MODULES=br_netfilter sch_netem",
		"MIRA_VM_SYSCTLS=kernel.kptr_restrict=0 kernel.perf_event_paranoid=1"}
	if got := p.Env(); !slices.Equal(got, want) {
		t.Errorf("env %q", got)
	}
}

// The script's refusal and commands, read from its text (holds where the script cannot be run).
func TestScriptText(t *testing.T) {
	s := string(Script)
	for _, want := range []string{"SPDX-License-Identifier", "mira-lab|mira-lab-amd64)", "refusing to use", "MIRA_VM_DRY_RUN"} {
		if !strings.Contains(s, want) {
			t.Errorf("script lacks %q", want)
		}
	}
	for _, bad := range []string{"-p default", "-p mira ", "-p mira-amd64", "colima delete"} {
		if strings.Contains(s, bad) {
			t.Errorf("script has %q", bad)
		}
	}
}

// runScript runs Script with stub colima and docker first on PATH; list is what `colima list` prints. It returns what
// the stubs were called with, the script's output and its exit code. Never run where a real colima exists.
func runScript(t *testing.T, action, list string, env []string) (stubLog, output string, code int) {
	t.Helper()
	if p, err := exec.LookPath("colima"); err == nil {
		t.Skipf("a real colima is installed (%s): not running the VM script here", p)
	}
	dir := t.TempDir()
	log, listFile := filepath.Join(dir, "log"), filepath.Join(dir, "list")
	stubs := map[string]string{
		"colima": "printf '%s\\n' \"colima $*\" >>\"" + log + "\"\n[ \"$1\" != list ] || cat \"" + listFile + "\"\n",
		"docker": "printf '%s\\n' \"docker $* context=${DOCKER_CONTEXT-unset} host=${DOCKER_HOST-unset}\" >>\"" + log + "\"\n" +
			"[ \"$2\" != show ] || echo mine\n",
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(dir, "vm.sh")
	if err := errors.Join(os.WriteFile(script, Script, 0o600), os.WriteFile(listFile, []byte(list), 0o600)); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", script, action)
	cmd.Env = append([]string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=" + dir}, env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		code = ee.ExitCode()
	case err != nil:
		t.Fatal(err)
	}
	data, _ := os.ReadFile(log)
	return string(data), out.String(), code
}

// An existing VM: started if stopped, resized only while stopped, and never stopped by `up`.
func TestVMScriptExistingVM(t *testing.T) {
	p, err := Resolve("default", "aarch64", nil) // 4 CPU, 8 GiB
	if err != nil {
		t.Fatal(err)
	}
	row := func(status string, cpu int, mem string) string {
		return fmt.Sprintf("PROFILE STATUS ARCH CPUS MEMORY DISK RUNTIME ADDRESS\n"+
			"default Running aarch64 2 2GiB 100GiB docker\nmira-lab %s aarch64 %d %s 40GiB docker\n", status, cpu, mem)
	}
	cases := []struct {
		name, list string
		start      string // the expected `colima start` line, "" = none
		refused    bool
	}{
		{"stopped, big enough", row("Stopped", 4, "8GiB"), "colima start -p mira-lab", false},
		{"running, big enough", row("Running", 4, "8GiB"), "", false},
		{"running, bigger is kept", row("Running", 8, "16GiB"), "", false},
		{"stopped, too small", row("Stopped", 2, "4GiB"), "colima start -p mira-lab --cpu 4 --memory 8", false},
		{"stopped, only memory short", row("Stopped", 8, "4GiB"), "colima start -p mira-lab --cpu 8 --memory 8", false},
		{"running, too small", row("Running", 4, "4GiB"), "", true},
	}
	for _, c := range cases {
		calls, out, code := runScript(t, "up", c.list, append(p.Env(), "DOCKER_CONTEXT=x", "DOCKER_HOST=y"))
		var starts []string
		for _, line := range strings.Split(calls, "\n") {
			if strings.HasPrefix(line, "colima start") {
				starts = append(starts, line)
			}
			if strings.HasPrefix(line, "colima stop") {
				t.Errorf("%s: up stopped a VM: %s", c.name, line)
			}
			if strings.HasPrefix(line, "docker ") && !strings.HasSuffix(line, "context=unset host=unset") {
				t.Errorf("%s: docker saw the environment: %s", c.name, line)
			}
		}
		if got := strings.Join(starts, ";"); got != c.start {
			t.Errorf("%s: starts %q, want %q\n%s", c.name, got, c.start, out)
		}
		if c.refused {
			if code != 1 || !strings.Contains(out, "stop your lab and run mira vm down first") || strings.Contains(calls, "colima ssh") {
				t.Errorf("%s: exit %d, output %s, calls %s", c.name, code, out, calls)
			}
		} else if code != 0 || !strings.Contains(calls, "colima ssh -p mira-lab -- sudo ") || !strings.Contains(calls, "docker context use mine") {
			t.Errorf("%s: exit %d, output %s, calls %s", c.name, code, out, calls)
		}
	}
}

func TestVMScriptDryRun(t *testing.T) {
	p, err := Resolve("default", "aarch64", twoCourses())
	if err != nil {
		t.Fatal(err)
	}
	calls, out, code := runScript(t, "up", "", append(p.Env(), "MIRA_VM_DRY_RUN=1"))
	if code != 0 || calls != "" {
		t.Fatalf("exit %d, calls %q, output %s", code, calls, out)
	}
	for _, want := range []string{"colima start -p mira-lab --cpu 4 --memory 8 --disk 40 --vm-type vz --arch aarch64",
		"colima ssh -p mira-lab -- sudo ", "/etc/modules-load.d/", "/etc/sysctl.d/", "/swapfile"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line+" ", "-p default ") || strings.Contains(line+" ", "-p mira ") || strings.Contains(line, "-p mira-amd64") {
			t.Errorf("foreign profile: %s", line)
		}
	}
}

func TestVMRefusesForeignProfiles(t *testing.T) {
	for _, profile := range []string{"default", "mira", "mira-amd64", ""} {
		for _, action := range []string{"up", "status", "down"} {
			calls, out, code := runScript(t, action, "", []string{"MIRA_VM_PROFILE=" + profile})
			if code != 2 || !strings.Contains(out, "refusing to use") || calls != "" {
				t.Errorf("%s %q: exit %d, calls %q, output %s", action, profile, code, calls, out)
			}
		}
	}
}
