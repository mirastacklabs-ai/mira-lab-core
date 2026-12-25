// SPDX-License-Identifier: Apache-2.0

// Package runner talks to Docker (exec into lab containers) and to containerlab (run as a container).
package runner

import (
	"cmp"
	"context"
	"regexp"
	"strings"
	"time"
)

// Exec runs a shell command inside a container.
type Exec interface {
	// Run executes `sh -c cmd` in container. A non-zero exit status is reported in exit, not err;
	// err covers failures to run the command and timeouts.
	Run(ctx context.Context, container, cmd string, timeout time.Duration) (stdout string, exit int, err error)
}

// ArgvExec runs a command inside a container without a shell, for commands a learner's tutor chose.
type ArgvExec interface {
	// RunArgv executes argv in container. Exit and err are as for Exec.Run; stdout is cut after 1 MiB.
	RunArgv(ctx context.Context, container string, argv []string, timeout time.Duration) (stdout string, exit int, err error)
}

// Container describes one lab node container.
type Container struct {
	Name  string
	State string
}

// Clab deploys and destroys labs.
type Clab interface {
	// Deploy and Destroy rely on the topology file's own `name:`, which the engine sets to name at extraction.
	Deploy(ctx context.Context, dir, topo, name string) error
	Destroy(ctx context.Context, dir, topo, name string) error
	// Containers lists the containers labelled containerlab=<name>.
	Containers(ctx context.Context, name string) ([]Container, error)
	Remove(ctx context.Context, names []string) error
}

// ContainerName is the container name containerlab gives node in lab name.
func ContainerName(lab, node string) string { return "clab-" + lab + "-" + node }

// DefaultClabImage is the pinned containerlab image.
const DefaultClabImage = "ghcr.io/srl-labs/clab:0.83.0"

var (
	semver = regexp.MustCompile(`^v?(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)$`)
	// describe matches `git describe` output for commits after a tag (v0.1.0-3-gabc123[-dirty]): no such image exists.
	describe = regexp.MustCompile(`-\d+-g[0-9a-f]+(-dirty)?$`)
)

// ResolveContext picks the docker context: flag, MIRA_DOCKER_CONTEXT, then on darwin core's own VM
// (colima-mira-lab[-amd64]) if exists says that context is there, else colima-mira[-amd64] as in v0.2.0.
// A nil exists means none is there. An empty result means "use the current context".
func ResolveContext(flag string, getenv func(string) string, goos string, exists func(string) bool) string {
	if flag != "" {
		return flag
	}
	if v := getenv("MIRA_DOCKER_CONTEXT"); v != "" {
		return v
	}
	if goos != "darwin" {
		return ""
	}
	suffix := ""
	if getenv("MIRA_ARCH") == "x86_64" {
		suffix = "-amd64"
	}
	if lab := "colima-mira-lab" + suffix; exists != nil && exists(lab) {
		return lab
	}
	return "colima-mira" + suffix
}

// ReleaseTag returns version without "v" if it names a release, else "" (dev builds, commits after a tag, snapshots).
func ReleaseTag(version string) string {
	if m := semver.FindStringSubmatch(version); m != nil && !describe.MatchString(version) && !strings.Contains(version, "-SNAPSHOT") {
		return m[1]
	}
	return ""
}

// Images resolves a course's image table (env name -> image ref): an environment variable of the same name
// overrides its entry, and "{version}" in a ref is the release tag of version, else "edge".
func Images(tmpl map[string]string, version string, getenv func(string) string) map[string]string {
	tag := cmp.Or(ReleaseTag(version), "edge")
	out := make(map[string]string, len(tmpl))
	for k, ref := range tmpl {
		if v := getenv(k); v != "" {
			out[k] = v
		} else {
			out[k] = strings.ReplaceAll(ref, "{version}", tag)
		}
	}
	return out
}

// amd64VM reports whether the context is an emulated x86_64 lab VM, rdma's or core's.
func amd64VM(dockerContext string) bool {
	return dockerContext == "colima-mira-amd64" || dockerContext == "colima-mira-lab-amd64"
}

// PortSpeed returns the simulated switch port speed in Mb/s (plan D26): MIRA_PORT_SPEED if set, else 200 on the
// x86_64 lab VM (QEMU, colima-mira[-lab]-amd64), else 1000.
func PortSpeed(dockerContext string, getenv func(string) string) string {
	if v := getenv("MIRA_PORT_SPEED"); v != "" {
		return v
	}
	if amd64VM(dockerContext) {
		return "200"
	}
	return "1000"
}

// DCQCN time scale S per lab VM (plan D49): sim base RTT / 8 us reference RTT, measured in
// docs/findings/p4-calibration.md. arm64 (1000 Mb/s ports) = 4, amd64 (200 Mb/s ports) = 32.
// Override with MIRA_DCQCN_TIME_SCALE.
const (
	timeScaleArm64 = "4"
	timeScaleAmd64 = "32"
)

// TimeScale returns the DCQCN time scale S (plan D49): MIRA_DCQCN_TIME_SCALE if set, else the per-arch constant
// (x86_64 lab VM, see amd64VM; else arm64 / current context).
func TimeScale(dockerContext string, getenv func(string) string) string {
	if v := getenv("MIRA_DCQCN_TIME_SCALE"); v != "" {
		return v
	}
	if amd64VM(dockerContext) {
		return timeScaleAmd64
	}
	return timeScaleArm64
}

// ACK stall allowance for the DCQCN R_min floor (plan D58), in ms. amd64 (QEMU TCG) lab VM: the RC ACK of a paced flow
// was measured up to 185 ms late (D39 measurement, docs/findings/p4-dcqcn-tuning.md); arm64 runs natively: 0.
// Modelled, not real hardware behaviour. Override with MIRA_DCQCN_STALL_MS.
const (
	stallMsArm64 = "0"
	stallMsAmd64 = "185"
)

// StallMs returns the ACK stall allowance in ms (plan D58): MIRA_DCQCN_STALL_MS if set, else per context.
func StallMs(dockerContext string, getenv func(string) string) string {
	if v := getenv("MIRA_DCQCN_STALL_MS"); v != "" {
		return v
	}
	if amd64VM(dockerContext) {
		return stallMsAmd64
	}
	return stallMsArm64
}

// ClabImage returns MIRA_CLAB_IMAGE if set, else the pinned default.
func ClabImage(getenv func(string) string) string {
	if v := getenv("MIRA_CLAB_IMAGE"); v != "" {
		return v
	}
	return DefaultClabImage
}
