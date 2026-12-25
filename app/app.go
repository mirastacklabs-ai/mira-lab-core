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
	"strings"

	"github.com/spf13/cobra"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/doctor"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/probe"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/semver"
	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

// Course is what a course repo compiles into its mira binary.
// C1 adds runtime-loaded courses; adding fields is non-breaking.
type Course struct {
	ID         string // course id (labspec.ValidCourseID); required when Labs is set; default `course:` of its labs
	Title      string // shown by `mira course`; "" = ID
	Labs       fs.FS  // lab directories at the FS root (m0-…/lab.yaml); nil = no labs
	Dashboards fs.FS  // Grafana dashboard JSON files at the FS root; nil = none
	// Images is env name -> image ref for containerlab; "{version}" = this build's semver tag, else "edge".
	Images map[string]string
	// Content is the optional course root (course.yaml, teacher/, dashboards/); nil = none.
	Content fs.FS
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

// exitError carries a process exit code out of a command.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

// Run executes the mira command tree with args (without argv[0]) and returns the process exit code:
// 0 ok, exitError code as-is, 2 for any other error (printed as "mira: <err>" on stderr).
// Colour/TTY is on only when stdout is an *os.File character device and NO_COLOR is unset.
// Confirmation prompts (`lab solution --apply`, `course forget`) are written to stderr and answered on stdin.
func Run(o Options, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if o.Course.Labs != nil {
		if err := labspec.ValidCourseID(o.Course.ID); err != nil {
			return exitCode(fmt.Errorf("app.Course.ID: %w", err), stderr)
		}
	}
	f, ok := stdout.(*os.File)
	root := newRoot(o, probe.New(), newStreams(stdin, stdout, stderr), ok && isTTY(f))
	if args == nil {
		args = []string{} // cobra reads os.Args when the args are nil
	}
	root.SetArgs(args)
	root.SetIn(stdin) // `mira mcp` reads its frames from here
	root.SetErr(stderr)
	return exitCode(root.Execute(), stderr)
}

// exitCode maps what a command returned to the process exit code.
func exitCode(err error, stderr io.Writer) int {
	if err == nil {
		return 0
	}
	var ee exitError
	if errors.As(err, &ee) {
		return ee.code
	}
	_, _ = fmt.Fprintln(stderr, "mira:", err)
	return 2
}

// Main runs the command tree on the process arguments and streams, then exits.
func Main(o Options) {
	os.Exit(Run(o, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func isTTY(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0 && os.Getenv("NO_COLOR") == ""
}

func newRoot(o Options, p probe.Probe, st streams, tty bool) *cobra.Command {
	out := st.out
	root := &cobra.Command{
		Use:           "mira",
		Short:         "Run Mira course labs and track your progress",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(out)
	resetContextLookups()
	root.AddCommand(newDoctor(o, p, st, tty), newVersion(o, out), newLab(o, st, tty), newCourse(o, st, tty), newMCP(o, st), newVM(o, st))
	root.AddCommand(newGenDocs(root))
	return root
}

func newDoctor(o Options, p probe.Probe, st streams, tty bool) *cobra.Command {
	out := st.out
	var asJSON, noColor bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check whether this machine can run the labs",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			rep := doctor.RunChecks(p, doctor.ChecksFor(currentVMNeeds(o)))
			addCourses(&rep, o)
			// A context that cannot be checked is for the lab commands to report; doctor's checks do not use it.
			if _, err := dockerContextFor("", os.Getenv); err == nil {
				noteContextFallback(st.err)
			}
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

// currentVMNeeds is what the current course needs of the lab VM; nil without a course that says so. A catalog that
// cannot be read is reported by the courses row, not here.
func currentVMNeeds(o Options) *labspec.VMNeeds {
	cat, err := openCatalog(o, os.Getenv)
	if err != nil {
		return nil
	}
	c, err := cat.Current()
	if err != nil {
		return nil
	}
	return c.VM
}

// addCourses adds the `courses` row when courses are installed: are they usable, and made for this core version?
func addCourses(rep *doctor.Report, o Options) {
	r := coursesResult(o)
	if r == nil {
		return
	}
	rep.Checks = append(rep.Checks, *r)
	if r.Status == doctor.Pass {
		rep.Summary.Pass++
	} else {
		rep.Summary.Warn++
	}
}

func coursesResult(o Options) *doctor.Result {
	r := &doctor.Result{ID: "courses", Name: "Courses", Status: doctor.Warn}
	cat, err := openCatalog(o, os.Getenv)
	if err != nil {
		r.Detail = err.Error()
		return r
	}
	version := coreVersion(o.Build.withDefaults(), readBuildInfo)
	n := 0
	var problems []string
	for _, c := range cat.Courses {
		if c.Embedded {
			continue
		}
		n++
		switch {
		case c.Manifest != nil && !allowsCore(c.Manifest.Core, version):
			problems = append(problems, fmt.Sprintf("%s needs mira-lab-core %s (this is %s)", c.ID, c.Manifest.Core, version))
		case c.Err != nil:
			problems = append(problems, fmt.Sprintf("%s is broken: %s", c.ID, strings.ReplaceAll(c.Err.Error(), "\n", "; ")))
		}
	}
	switch {
	case n == 0:
		return nil
	case len(problems) > 0:
		r.Detail = strings.Join(problems, "; ")
		r.Fix = "install a compatible version with mira course add, or update mira"
	case n == 1:
		r.Status, r.Detail = doctor.Pass, "1 course, all compatible with mira-lab-core "+version
	default:
		r.Status, r.Detail = doctor.Pass, fmt.Sprintf("%d courses, all compatible with mira-lab-core %s", n, version)
	}
	return r
}

// allowsCore reports whether the course constraint admits the core version. A dev build is not checked.
func allowsCore(constraint, version string) bool {
	v, err := semver.Parse(version)
	if err != nil {
		return true
	}
	c, err := semver.ParseConstraint(constraint)
	return err != nil || c.Allows(v) // a bad constraint shows as a broken course
}
