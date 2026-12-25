// SPDX-License-Identifier: Apache-2.0

// Package vmprofile is core's lab VM: the sizes and settings of a profile, and the script that applies them with
// Colima.
package vmprofile

import (
	_ "embed" // the script
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

// Script is mira-lab-vm.sh. It takes up, status or down and reads Plan.Env and MIRA_VM_DRY_RUN.
//
//go:embed mira-lab-vm.sh
var Script []byte

// Plan is the lab VM to create.
type Plan struct {
	Profile, Arch, VMType            string // Profile is the Colima profile
	CPU, MemoryGiB, DiskGiB, SwapGiB int
	Modules                          []string
	Sysctls                          map[string]string
}

// Resolve is the plan of the VM profile ("" = default) on arch (aarch64 or x86_64), raised to the largest memory and
// swap in needs and loading all their modules. nil entries are courses without needs.
func Resolve(profile, arch string, needs []*labspec.VMNeeds) (Plan, error) {
	if profile != "" && profile != "default" {
		return Plan{}, fmt.Errorf("unknown VM profile %q (want %s)", profile, strings.Join(labspec.VMProfiles, ", "))
	}
	p := Plan{Arch: arch, CPU: 4, MemoryGiB: 8, DiskGiB: 40,
		Sysctls: map[string]string{"kernel.perf_event_paranoid": "1", "kernel.kptr_restrict": "0"}}
	switch arch {
	case "aarch64":
		p.Profile, p.VMType = "mira-lab", "vz"
	case "x86_64":
		p.Profile, p.VMType = "mira-lab-amd64", "qemu"
	default:
		return Plan{}, fmt.Errorf("unknown arch %q (want aarch64 or x86_64)", arch)
	}
	for _, n := range needs {
		if n == nil {
			continue
		}
		p.MemoryGiB, p.SwapGiB = max(p.MemoryGiB, n.MemoryGiB), max(p.SwapGiB, n.SwapGiB)
		p.Modules = append(p.Modules, n.Modules...)
	}
	slices.Sort(p.Modules)
	p.Modules = slices.Compact(p.Modules)
	return p, nil
}

// Env is the plan as the script's environment.
func (p Plan) Env() []string {
	var sysctls []string
	for _, k := range slices.Sorted(maps.Keys(p.Sysctls)) {
		sysctls = append(sysctls, k+"="+p.Sysctls[k])
	}
	return []string{
		"MIRA_VM_PROFILE=" + p.Profile,
		"MIRA_VM_ARCH=" + p.Arch,
		"MIRA_VM_TYPE=" + p.VMType,
		fmt.Sprintf("MIRA_VM_CPU=%d", p.CPU),
		fmt.Sprintf("MIRA_VM_MEMORY=%d", p.MemoryGiB),
		fmt.Sprintf("MIRA_VM_DISK=%d", p.DiskGiB),
		fmt.Sprintf("MIRA_VM_SWAP=%d", p.SwapGiB),
		"MIRA_VM_MODULES=" + strings.Join(p.Modules, " "),
		"MIRA_VM_SYSCTLS=" + strings.Join(sysctls, " "),
	}
}

// DryRunEnv tells the script whether to only print its commands. Set it either way, so that an inherited value
// does not decide.
func DryRunEnv(dry bool) string {
	if dry {
		return "MIRA_VM_DRY_RUN=1"
	}
	return "MIRA_VM_DRY_RUN=0"
}
