// SPDX-License-Identifier: Apache-2.0

package doctor

import (
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/probe"
)

// MinKernel is the minimum supported kernel (major, minor).
const (
	MinKernelMajor = 6
	MinKernelMinor = 8
)

const (
	containerlabFix = "docker run --rm -it --privileged --network host --pid host " +
		"-v /var/run/docker.sock:/var/run/docker.sock ghcr.io/srl-labs/clab containerlab ..."
	gib = 1 << 30
	// vmFix is how the lab VM gets what a course needs.
	vmFix = "mira vm up"
)

func checkOS(p probe.Probe) Result {
	if p.GOOS() == "linux" {
		return Result{Status: Pass, Detail: "linux"}
	}
	return Result{
		Status: Fail,
		Detail: fmt.Sprintf("%s is not supported; labs need a Linux kernel", p.GOOS()),
		Fix:    "run labs inside the mira Colima VM: `colima ssh -p mira -- mira doctor`",
	}
}

// parseRelease extracts major and minor from a uname release like "6.8.0-45-generic".
func parseRelease(rel string) (major, minor int, err error) {
	parts := strings.SplitN(rel, ".", 3)
	if len(parts) < 2 {
		return 0, 0, fmt.Errorf("cannot parse kernel release %q", rel)
	}
	if major, err = strconv.Atoi(parts[0]); err != nil {
		return 0, 0, fmt.Errorf("cannot parse kernel release %q", rel)
	}
	digits := parts[1]
	if i := strings.IndexFunc(digits, func(r rune) bool { return r < '0' || r > '9' }); i >= 0 {
		digits = digits[:i]
	}
	if minor, err = strconv.Atoi(digits); err != nil {
		return 0, 0, fmt.Errorf("cannot parse kernel release %q", rel)
	}
	return major, minor, nil
}

func checkKernelVersion(p probe.Probe) Result {
	rel, err := p.KernelRelease()
	if err != nil {
		return Result{Status: Fail, Detail: "uname failed: " + err.Error()}
	}
	major, minor, err := parseRelease(rel)
	if err != nil {
		return Result{Status: Fail, Detail: err.Error()}
	}
	want := fmt.Sprintf("%d.%d", MinKernelMajor, MinKernelMinor)
	if major < MinKernelMajor || (major == MinKernelMajor && minor < MinKernelMinor) {
		return Result{
			Status: Fail,
			Detail: fmt.Sprintf("%s (need >= %s)", rel, want),
			Fix:    "upgrade to a kernel >= " + want + " or use the mira VM image",
		}
	}
	return Result{Status: Pass, Detail: rel}
}

func toolCheck(bin string, required bool, fix string) func(probe.Probe) Result {
	return func(p probe.Probe) Result {
		if loc, err := p.LookPath(bin); err == nil {
			return Result{Status: Pass, Detail: loc}
		}
		st := Warn
		if required {
			st = Fail
		}
		return Result{Status: st, Detail: bin + " not found in PATH", Fix: fix}
	}
}

// checkMemory reads system RAM (sysinfo) and ignores cgroup limits, so inside a
// memory-limited container it reports the host or VM total.
func checkMemory(p probe.Probe) Result {
	b, err := p.MemTotalBytes()
	if err != nil {
		return Result{Status: Fail, Detail: "cannot read memory size: " + err.Error()}
	}
	g := float64(b) / gib
	detail := fmt.Sprintf("%.1f GiB", g)
	// MemTotal is a few percent below the configured VM size (kernel reservations: a 16 GiB
	// Colima VM reports about 15.6 GiB), so the thresholds allow about 6% slack.
	switch {
	case b < 15*gib/2: // 7.5 GiB, i.e. an 8 GiB machine
		return Result{Status: Fail, Detail: detail + " (need >= 8 GiB)", Fix: "give the machine/VM at least 8 GiB RAM (16 GiB recommended)"}
	case b < 15*gib: // i.e. a 16 GiB machine
		return Result{Status: Warn, Detail: detail + " (16 GiB recommended)", Fix: "larger labs may run out of memory; 16 GiB or more is recommended"}
	}
	return Result{Status: Pass, Detail: detail}
}

func checkCPU(p probe.Probe) Result {
	n := p.NumCPU()
	detail := fmt.Sprintf("%d CPUs", n)
	switch {
	case n < 4:
		return Result{Status: Fail, Detail: detail + " (need >= 4)", Fix: "give the machine/VM at least 4 CPUs (8 recommended)"}
	case n < 8:
		return Result{Status: Warn, Detail: detail + " (8 recommended)", Fix: "larger labs are CPU-hungry; 8 or more CPUs is recommended"}
	}
	return Result{Status: Pass, Detail: detail}
}

func checkModule(name string) func(probe.Probe) Result {
	return func(p probe.Probe) Result {
		if _, err := fs.Stat(p.FS(), "sys/module/"+name); err == nil {
			return Result{Status: Pass, Detail: "loaded"}
		}
		if builtin(p, name) {
			return Result{Status: Pass, Detail: "built into the kernel"}
		}
		return Result{Status: Fail, Detail: name + " is not loaded", Fix: vmFix}
	}
}

// builtin reports whether the running kernel has the module built in: not all of those appear in /sys/module.
func builtin(p probe.Probe, name string) bool {
	rel, err := p.KernelRelease()
	if err != nil {
		return false
	}
	data, err := fs.ReadFile(p.FS(), "lib/modules/"+rel+"/modules.builtin")
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(data)) {
		file := path.Base(strings.TrimSpace(line))
		if strings.ReplaceAll(strings.TrimSuffix(file, ".ko"), "-", "_") == name {
			return true
		}
	}
	return false
}

// atLeast warns when have (bytes) is under want GiB, with the same slack as checkMemory.
func atLeast(have uint64, want int) Result {
	detail := fmt.Sprintf("%.1f GiB", float64(have)/gib)
	if float64(have) < float64(want)*gib*0.94 {
		return Result{Status: Warn, Detail: fmt.Sprintf("%s (the course needs %d GiB)", detail, want), Fix: vmFix}
	}
	return Result{Status: Pass, Detail: detail}
}

func checkVMMemory(want int) func(probe.Probe) Result {
	return func(p probe.Probe) Result {
		b, err := p.MemTotalBytes()
		if err != nil {
			return Result{Status: Warn, Detail: "cannot read memory size: " + err.Error()}
		}
		return atLeast(b, want)
	}
}

func checkVMSwap(want int) func(probe.Probe) Result {
	return func(p probe.Probe) Result {
		data, err := fs.ReadFile(p.FS(), "proc/meminfo")
		if err != nil {
			return Result{Status: Warn, Detail: "cannot read swap size: " + err.Error()}
		}
		for line := range strings.Lines(string(data)) {
			if f := strings.Fields(line); len(f) >= 2 && f[0] == "SwapTotal:" {
				kb, err := strconv.ParseUint(f[1], 10, 64)
				if err != nil {
					break
				}
				return atLeast(kb*1024, want)
			}
		}
		return Result{Status: Warn, Detail: "cannot read swap size from /proc/meminfo"}
	}
}
