// SPDX-License-Identifier: Apache-2.0

package vmprofile

import (
	"bytes"
	"errors"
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

// The script's refusal and commands, read from its text: no test run executes it by default.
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

// runScript runs Script with stub colima and docker first on PATH. It returns what the stubs were called with,
// the script's output and its exit code. Opt-in (MIRA_VM_SCRIPT_TEST=1), and refused where a real colima exists.
func runScript(t *testing.T, action string, env []string) (stubLog, output string, code int) {
	t.Helper()
	if os.Getenv("MIRA_VM_SCRIPT_TEST") != "1" {
		t.Skip("set MIRA_VM_SCRIPT_TEST=1 to run the VM script against stubs")
	}
	if p, err := exec.LookPath("colima"); err == nil {
		t.Skipf("a real colima is installed (%s): not running the VM script here", p)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	for _, name := range []string{"colima", "docker"} {
		stub := "#!/bin/sh\nprintf '%s\\n' \"" + name + " $*\" >>\"" + log + "\"\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(dir, "vm.sh")
	if err := os.WriteFile(script, Script, 0o600); err != nil {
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

func TestVMScriptDryRun(t *testing.T) {
	p, err := Resolve("default", "aarch64", twoCourses())
	if err != nil {
		t.Fatal(err)
	}
	calls, out, code := runScript(t, "up", append(p.Env(), "MIRA_VM_DRY_RUN=1"))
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
			calls, out, code := runScript(t, action, []string{"MIRA_VM_PROFILE=" + profile})
			if code != 2 || !strings.Contains(out, "refusing to use") || calls != "" {
				t.Errorf("%s %q: exit %d, calls %q, output %s", action, profile, code, calls, out)
			}
		}
	}
}
