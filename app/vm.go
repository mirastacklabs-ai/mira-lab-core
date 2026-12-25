// SPDX-License-Identifier: Apache-2.0

package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/vmprofile"
	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

// vmExec runs the VM script's interpreter; tests replace it.
var vmExec = func(ctx context.Context, name string, args, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, stdin, stdout, stderr
	return cmd.Run()
}

// newVM builds the `mira vm` command tree.
func newVM(o Options, st streams) *cobra.Command {
	var arch string
	var dryRun bool
	root := &cobra.Command{Use: "vm", Short: "Create and stop the Colima VM the labs run in (macOS)"}
	root.PersistentFlags().StringVar(&arch, "arch", "", "aarch64 or x86_64 (default: $MIRA_ARCH, else aarch64)")
	root.PersistentFlags().BoolVar(&dryRun, "dry-run", false, "print the plan and the commands, change nothing")

	for _, c := range []struct{ action, short string }{
		{"up", "Create or start the lab VM with what the installed courses need"},
		{"status", "Show the lab VM"},
		{"down", "Stop the lab VM"},
	} {
		root.AddCommand(&cobra.Command{Use: c.action, Short: c.short, Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				a := cmp.Or(arch, map[bool]string{true: "x86_64", false: "aarch64"}[os.Getenv("MIRA_ARCH") == "x86_64"])
				return runVM(o, st, c.action, a, dryRun)
			}})
	}
	return root
}

// installedVMNeeds are the VM needs of every installed course; warn names the broken ones, whose needs are unknown.
func installedVMNeeds(o Options, warn io.Writer) ([]*labspec.VMNeeds, error) {
	cat, err := openCatalog(o, os.Getenv)
	if err != nil {
		return nil, err
	}
	var needs []*labspec.VMNeeds
	for _, c := range cat.Courses {
		if c.Err != nil {
			_, _ = fmt.Fprintf(warn, "note: course %s is broken, its vm needs are not counted\n", c.ID)
			continue
		}
		needs = append(needs, c.VM)
	}
	return needs, nil
}

// runVM writes the embedded VM script to a temp file and runs action with the plan of arch. Only `up` reads the
// courses, so that a broken home never keeps the VM from being looked at or stopped.
func runVM(o Options, st streams, action, arch string, dryRun bool) error {
	var needs []*labspec.VMNeeds
	var err error
	if action == "up" {
		if needs, err = installedVMNeeds(o, st.err); err != nil {
			return err
		}
	}
	// `up` creates the VM the notice asks for, so it keeps quiet. The script does not use the context.
	if action != "up" {
		if _, err := dockerContextFor("", os.Getenv); err == nil {
			noteContextFallback(st.err)
		}
	}
	plan, err := vmprofile.Resolve("default", arch, needs)
	if err != nil {
		return err
	}
	if action == "up" {
		modules := cmp.Or(strings.Join(plan.Modules, " "), "none")
		if _, err := fmt.Fprintf(st.out, "profile %s (%s, %s): %d CPU, %d GiB, swap %d GiB, disk %d GiB; modules: %s\n",
			plan.Profile, plan.Arch, plan.VMType, plan.CPU, plan.MemoryGiB, plan.SwapGiB, plan.DiskGiB, modules); err != nil {
			return err
		}
		// Once this VM exists it is the default context: a lab elsewhere would seem gone.
		for _, line := range activeElsewhere("colima-" + plan.Profile) {
			_, _ = fmt.Fprintln(st.err, "note: "+line)
		}
	}

	f, err := os.CreateTemp("", "mira-lab-vm-*.sh")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(vmprofile.Script)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	env := append(append(os.Environ(), plan.Env()...), vmprofile.DryRunEnv(dryRun))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = vmExec(ctx, "bash", []string{f.Name(), action}, env, st.in, st.out, st.err)
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() > 0 { // the script has said why
		return exitError{ee.ExitCode()}
	}
	return err
}
