// SPDX-License-Identifier: Apache-2.0

// Package app is the mira command tree as a library: a course binary calls Main with its labs, dashboards and
// build metadata.
package app

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/doctor"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/probe"
	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

// Course is what a course repo compiles into its mira binary.
// C1 adds runtime-loaded courses; adding fields is non-breaking.
type Course struct {
	Labs       fs.FS // lab directories at the FS root (m0-…/lab.yaml); nil = no labs
	Dashboards fs.FS // Grafana dashboard JSON files at the FS root; nil = none
}

// Build is the course binary's ldflags metadata. Empty fields print as "dev", "none", "unknown".
type Build struct{ Version, Commit, Date string }

// withDefaults fills the empty fields.
func (b Build) withDefaults() Build {
	return Build{Version: cmp.Or(b.Version, "dev"), Commit: cmp.Or(b.Commit, "none"), Date: cmp.Or(b.Date, "unknown")}
}

// Options configures the command tree.
type Options struct {
	Course Course
	Build  Build
}

// loadLabs loads the course labs; a nil Course.Labs is a course without labs.
func (o Options) loadLabs() ([]*labspec.Lab, error) {
	if o.Course.Labs == nil {
		return nil, nil
	}
	return labspec.Load(o.Course.Labs)
}

// exitError carries a process exit code out of a command.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

// Run executes the mira command tree with args (without argv[0]) and returns the process exit code:
// 0 ok, exitError code as-is, 2 for any other error (printed as "mira: <err>" on stderr).
// Colour/TTY is on only when stdout is an *os.File character device and NO_COLOR is unset.
// Confirmation prompts (`lab solution --apply`, `course forget`) still read os.Stdin and write os.Stderr, as in
// clab-mira-rdma; C1 threads them.
func Run(o Options, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	f, ok := stdout.(*os.File)
	root := newRoot(o, probe.New(), stdout, ok && isTTY(f))
	if args == nil {
		args = []string{} // cobra reads os.Args when the args are nil
	}
	root.SetArgs(args)
	root.SetIn(stdin)
	root.SetErr(stderr)
	if err := root.Execute(); err != nil {
		var ee exitError
		if errors.As(err, &ee) {
			return ee.code
		}
		_, _ = fmt.Fprintln(stderr, "mira:", err)
		return 2
	}
	return 0
}

// Main runs the command tree on the process arguments and streams, then exits.
func Main(o Options) {
	os.Exit(Run(o, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func isTTY(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0 && os.Getenv("NO_COLOR") == ""
}

func newRoot(o Options, p probe.Probe, out io.Writer, tty bool) *cobra.Command {
	root := &cobra.Command{
		Use:           "mira",
		Short:         "Tools for the clab-mira-rdma RDMA labs",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(out)
	root.AddCommand(newDoctor(p, out, tty), newVersion(o, out), newLab(o, out, tty), newCourse(o, out, tty), newMCP(o, out))
	root.AddCommand(newGenDocs(root))
	return root
}

func newDoctor(p probe.Probe, out io.Writer, tty bool) *cobra.Command {
	var asJSON, noColor bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check whether this machine can run the labs",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			rep := doctor.Run(p)
			var err error
			if asJSON {
				err = doctor.WriteJSON(out, rep)
			} else {
				err = doctor.WriteTable(out, rep, tty && !noColor)
			}
			if err != nil {
				return err
			}
			if rep.Summary.Fail > 0 {
				return exitError{1}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit JSON")
	cmd.Flags().BoolVar(&noColor, "no-color", false, "disable colored output")
	return cmd
}

func newVersion(o Options, out io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the mira version",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			b := o.Build.withDefaults()
			// First line stays the bare version (scripts read it); the rest is build metadata.
			_, err := fmt.Fprintf(out, "%s\ncommit: %s\ndate: %s\ngo: %s\n", b.Version, b.Commit, b.Date, runtime.Version())
			return err
		},
	}
}
