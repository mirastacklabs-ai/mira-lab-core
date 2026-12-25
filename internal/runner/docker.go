// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Docker implements Exec and Clab by shelling out to the docker CLI.
type Docker struct {
	Context   string // docker context; empty = current
	ClabImage string
	Images    map[string]string // passed to the clab container as -e NAME=ref (the images the course declares)

	PortSpeed string // passed to the clab container as MIRA_PORT_SPEED
	StallMs   string // passed to the clab container as MIRA_DCQCN_STALL_MS (ACK stall allowance of the R_min floor, plan D58)
	TimeScale string // passed to the clab container as MIRA_DCQCN_TIME_SCALE (DCQCN time scale S, plan D49)
}

var (
	_ Exec     = (*Docker)(nil)
	_ ArgvExec = (*Docker)(nil)
	_ Clab     = (*Docker)(nil)
)

func (d *Docker) args(a ...string) []string {
	if d.Context != "" {
		return append([]string{"--context", d.Context}, a...)
	}
	return a
}

// Run implements Exec. The command runs under `timeout` inside the container so it dies with its deadline.
func (d *Docker) Run(ctx context.Context, container, cmd string, timeout time.Duration) (string, int, error) {
	var out, errb bytes.Buffer
	exit, err := d.exec(ctx, container, []string{"sh", "-c", cmd}, timeout, &out, &errb, errb.String)
	return out.String(), exit, err
}

// maxOutput bounds what RunArgv keeps of a command's output.
const maxOutput = 1 << 20

// capped keeps the first maxOutput bytes written to it and drops the rest, so the command is never blocked.
type capped struct {
	buf bytes.Buffer // not embedded: its ReadFrom would get round Write
	cut bool
}

func (c *capped) Write(p []byte) (int, error) {
	n := len(p)
	if room := maxOutput - c.buf.Len(); n > room {
		p, c.cut = p[:room], true
	}
	_, _ = c.buf.Write(p)
	return n, nil
}

func (c *capped) String() string { return c.buf.String() }

// RunArgv implements ArgvExec, under `timeout` like Run.
func (d *Docker) RunArgv(ctx context.Context, container string, argv []string, timeout time.Duration) (string, int, error) {
	var out, errb capped
	exit, err := d.exec(ctx, container, argv, timeout, &out, &errb, errb.String)
	s := out.String()
	if out.cut {
		s += "\n[output truncated at 1 MiB]"
	}
	return s, exit, err
}

// exec runs command in container; stderr returns what was written to errw.
func (d *Docker) exec(ctx context.Context, container string, command []string, timeout time.Duration,
	out, errw io.Writer, stderr func() string) (int, error) {
	secs := strconv.Itoa(int(math.Ceil(timeout.Seconds())))
	cctx, cancel := context.WithTimeout(ctx, timeout+5*time.Second) // backstop if the container itself hangs
	defer cancel()
	args := append([]string{"exec", container, "timeout", "-k", "2", secs}, command...)
	c := exec.CommandContext(cctx, "docker", d.args(args...)...)
	c.Stdout, c.Stderr = out, errw
	c.WaitDelay = 2 * time.Second
	err := c.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case ctx.Err() != nil:
		return -1, ctx.Err()
	case errors.Is(cctx.Err(), context.DeadlineExceeded):
		return -1, fmt.Errorf("timed out after %s", timeout)
	case errors.As(err, &ee) && (ee.ExitCode() == 124 || ee.ExitCode() == 137):
		return -1, fmt.Errorf("timed out after %s", timeout)
	case errors.As(err, &ee) && isDockerError(stderr()):
		return -1, fmt.Errorf("docker exec failed: %s", strings.TrimSpace(stderr()))
	case errors.As(err, &ee):
		return ee.ExitCode(), nil
	default:
		return -1, err
	}
}

// isDockerError recognises docker's own exec failures (as opposed to the command's stderr).
func isDockerError(stderr string) bool {
	for _, m := range []string{"No such container", "is not running", "Error response from daemon"} {
		if strings.Contains(stderr, m) {
			return true
		}
	}
	return false
}

// clabArgs is the `docker run` command line of one containerlab call.
func (d *Docker) clabArgs(cname, dir string, args []string) []string {
	a := []string{"run", "--rm", "--name", cname, "--privileged", "--network", "host", "--pid", "host"}
	for _, k := range slices.Sorted(maps.Keys(d.Images)) {
		a = append(a, "-e", k+"="+d.Images[k])
	}
	a = append(a,
		"-e", "MIRA_PORT_SPEED="+d.PortSpeed,
		"-e", "MIRA_DCQCN_TIME_SCALE="+d.TimeScale,
		"-e", "MIRA_DCQCN_STALL_MS="+d.StallMs,
		"-v", "/var/run/docker.sock:/var/run/docker.sock",
		"-v", dir+":"+dir, "-w", dir, d.ClabImage, "containerlab")
	return append(a, args...)
}

// clabRun runs `containerlab args...` in a named clab container with dir mounted at the same path. On timeout or
// cancellation the container is removed, so nothing keeps deploying behind our back.
func (d *Docker) clabRun(ctx context.Context, limit time.Duration, dir, lab string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cname := "mira-clab-" + lab + "-" + randHex()
	c := exec.CommandContext(ctx, "docker", d.args(d.clabArgs(cname, dir, args)...)...)
	c.Cancel = func() error { return c.Process.Signal(syscall.SIGTERM) }
	c.WaitDelay = 5 * time.Second
	out, err := c.CombinedOutput()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer rcancel()
		_ = exec.CommandContext(rctx, "docker", d.args("rm", "-f", cname)...).Run()
		err = fmt.Errorf("%w (limit %s)", ctx.Err(), limit)
	}
	return fmt.Errorf("containerlab %s failed: %w\n%s", args[0], err, tail(string(out), 20))
}

func randHex() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

const (
	deployLimit  = 10 * time.Minute
	destroyLimit = 3 * time.Minute
)

// Deploy implements Clab.
func (d *Docker) Deploy(ctx context.Context, dir, topo, name string) error {
	return d.clabRun(ctx, deployLimit, dir, name, "deploy", "-t", topo, "--reconfigure")
}

// Destroy implements Clab.
func (d *Docker) Destroy(ctx context.Context, dir, topo, name string) error {
	return d.clabRun(ctx, destroyLimit, dir, name, "destroy", "-t", topo, "--cleanup")
}

// Remove force-removes the named containers.
func (d *Docker) Remove(ctx context.Context, names []string) error {
	if len(names) == 0 {
		return nil
	}
	out, err := exec.CommandContext(ctx, "docker", d.args(append([]string{"rm", "-f"}, names...)...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker rm -f: %w\n%s", err, tail(string(out), 5))
	}
	return nil
}

// Containers implements Clab: containers carrying the label containerlab=<name>.
func (d *Docker) Containers(ctx context.Context, name string) ([]Container, error) {
	c := exec.CommandContext(ctx, "docker", d.args("ps", "-a", "--filter", "label=containerlab="+name,
		"--format", "{{.Names}}\t{{.State}}")...)
	out, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("docker ps: %w", err)
	}
	return parseContainers(string(out)), nil
}

func parseContainers(s string) []Container {
	var cs []Container
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		if n, st, ok := strings.Cut(line, "\t"); ok {
			cs = append(cs, Container{Name: n, State: st})
		}
	}
	return cs
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
