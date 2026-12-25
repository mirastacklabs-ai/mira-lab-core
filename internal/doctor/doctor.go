// SPDX-License-Identifier: Apache-2.0

// Package doctor checks whether a host can run the mira labs.
package doctor

import (
	"github.com/mirastacklabs-ai/mira-lab-core/internal/probe"
	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

// Status is the outcome of a check.
type Status string

// Check outcomes.
const (
	Pass Status = "PASS"
	Warn Status = "WARN"
	Fail Status = "FAIL"
	Skip Status = "SKIP"
)

// Result is what one check reports.
type Result struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status Status `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix"`
}

// Summary counts results by status.
type Summary struct {
	Pass int `json:"pass"`
	Warn int `json:"warn"`
	Fail int `json:"fail"`
	Skip int `json:"skip"`
}

// Report is the full doctor output (and the --json shape).
type Report struct {
	Checks  []Result `json:"checks"`
	Summary Summary  `json:"summary"`
}

// Check is a single named probe of the host.
type Check struct {
	ID   string
	Name string
	Run  func(p probe.Probe) Result
}

// Checks returns the checks in display order. The first one (os) gates the rest.
func Checks() []Check {
	return []Check{
		{"os", "Operating system", checkOS},
		{"kernel.version", "Kernel version", checkKernelVersion},
		{"tool.docker", "docker", toolCheck("docker", true, "install Docker Engine: https://docs.docker.com/engine/install/")},
		{"tool.containerlab", "containerlab", toolCheck("containerlab", false, containerlabFix)},
		{"resources.memory", "Memory", checkMemory},
		{"resources.cpu", "CPUs", checkCPU},
	}
}

// ChecksFor is Checks plus a row for each thing a course needs of the lab VM (nil = none).
func ChecksFor(needs *labspec.VMNeeds) []Check {
	checks := Checks()
	if needs == nil {
		return checks
	}
	for _, m := range needs.Modules {
		checks = append(checks, Check{"kernel.module." + m, "Kernel module " + m, checkModule(m)})
	}
	if needs.MemoryGiB > 0 {
		checks = append(checks, Check{"vm.memory", "Course memory", checkVMMemory(needs.MemoryGiB)})
	}
	if needs.SwapGiB > 0 {
		checks = append(checks, Check{"vm.swap", "Course swap", checkVMSwap(needs.SwapGiB)})
	}
	return checks
}

// Run executes all checks. If the OS check fails, the rest are skipped.
func Run(p probe.Probe) Report { return RunChecks(p, Checks()) }

// RunChecks is Run on the given checks.
func RunChecks(p probe.Probe, checks []Check) Report {
	var rep Report
	gated := false
	for _, c := range checks {
		var r Result
		if gated {
			r = Result{Status: Skip, Detail: "skipped: unsupported operating system"}
		} else {
			r = c.Run(p)
		}
		r.ID, r.Name = c.ID, c.Name
		if c.ID == "os" && r.Status == Fail {
			gated = true
		}
		rep.Checks = append(rep.Checks, r)
		switch r.Status {
		case Pass:
			rep.Summary.Pass++
		case Warn:
			rep.Summary.Warn++
		case Fail:
			rep.Summary.Fail++
		case Skip:
			rep.Summary.Skip++
		}
	}
	return rep
}
