// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/catalog"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/lab"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/panel"
	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

// newLab builds the `mira lab` command tree.
func newLab(o Options, st streams, tty bool) *cobra.Command {
	out := st.out
	var dockerContext string
	var noColor bool
	root := &cobra.Command{Use: "lab", Short: "Start, check and stop course labs"}
	root.PersistentFlags().StringVar(&dockerContext, "context", "", "docker context (default: $MIRA_DOCKER_CONTEXT; on macOS colima-mira-lab if it exists, else colima-mira)")
	root.PersistentFlags().BoolVar(&noColor, "no-color", false, "disable colored output")

	// engine is built per command run so flags and the environment are read late.
	engine := func(c *catalog.Course) (*lab.Engine, error) {
		return newEngine(o, c, st, dockerContext, tty && !noColor)
	}
	// activeEngine is the engine of the active lab's course, else of the current one. With force a course that cannot
	// be used does not stop the command.
	activeEngine := func(force bool) (*lab.Engine, error) {
		cat, err := openCatalog(o, os.Getenv)
		if err != nil {
			return nil, err
		}
		ctx, err := dockerContextFor(dockerContext, os.Getenv)
		if err != nil {
			return nil, err
		}
		c, err := activeOrCurrent(cat, ctx)
		if err == nil {
			err = usable(c)
		}
		if err != nil && !force {
			return nil, err
		}
		return engine(c)
	}
	// signals runs f with a context cancelled by SIGINT/SIGTERM.
	signals := func(f func(ctx context.Context) error) error {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		go func() { <-ctx.Done(); stop() }() // after the first signal a second Ctrl-C kills the process
		return f(ctx)
	}
	// run wraps the body of a command on the active lab.
	run := func(f func(ctx context.Context, e *lab.Engine) error) func(*cobra.Command, []string) error {
		return func(*cobra.Command, []string) error {
			e, err := activeEngine(false)
			if err != nil {
				return err
			}
			return signals(func(ctx context.Context) error { return hintElsewhere(f(ctx, e), e.Context) })
		}
	}

	var asJSON, apply, yes, force bool
	var task, checkID string

	var courseID string
	var everyCourse bool
	list := &cobra.Command{Use: "list", Short: "List the labs of the current course", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			cat, err := openCatalog(o, os.Getenv)
			if err != nil {
				return err
			}
			var c *catalog.Course
			switch {
			case courseID != "":
				c, err = namedCourse(cat, courseID)
			case !everyCourse:
				c, err = currentCourse(cat)
			}
			if err != nil {
				return err
			}
			if c != nil {
				return lab.WriteList(out, c.Labs, asJSON)
			}
			if len(cat.Courses) == 0 && !asJSON {
				_, err := fmt.Fprintln(out, noCourse(cat))
				return err
			}
			// --all, or no course selected: every course, with qualified ids.
			return lab.WriteList(out, allLabs(cat, st.err), asJSON)
		}}
	list.Flags().BoolVar(&asJSON, "json", false, "emit JSON")
	list.Flags().StringVar(&courseID, "course", "", "list the labs of this course")
	list.Flags().BoolVar(&everyCourse, "all", false, "list the labs of every course")
	list.MarkFlagsMutuallyExclusive("course", "all")

	var name string
	var noTelemetry bool
	start := &cobra.Command{Use: "start <lab>", Short: "Deploy a lab and wait until it is ready", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			cat, err := openCatalog(o, os.Getenv)
			if err != nil {
				return err
			}
			c, l, err := resolveLab(cat, args[0])
			if err != nil {
				return err
			}
			e, err := engine(c)
			if err != nil {
				return err
			}
			noteContextFallback(st.err)
			e.Telemetry.Enabled = !noTelemetry // only start enables it; verify never does (D66)
			if err := signals(func(ctx context.Context) error { return e.Start(ctx, l.ID, name) }); err != nil {
				return err
			}
			// After Start: SetCurrent takes the home lock itself.
			if err := cat.SetCurrent(c.ID); err != nil {
				_, _ = fmt.Fprintf(st.err, "warning: could not make %s the current course: %v\n", c.ID, err)
			}
			return nil
		}}
	start.Flags().BoolVar(&noTelemetry, "no-telemetry", false, "do not add the VictoriaMetrics and Grafana nodes")
	start.Flags().StringVar(&name, "name", "", "containerlab name (default mira-<course>-<lab-id>)")

	status := &cobra.Command{Use: "status", Short: "Show the active lab and its containers", Args: cobra.NoArgs,
		RunE: run(func(ctx context.Context, e *lab.Engine) error {
			if asJSON {
				return e.WriteStatusJSON(out)
			}
			return e.Status(ctx)
		})}
	status.Flags().BoolVar(&asJSON, "json", false, "emit JSON (lab, tasks, last check results, hints revealed)")

	var port int
	var noOpen bool
	panelCmd := &cobra.Command{Use: "panel", Short: "Serve the local lab panel (tasks, checks, hints, live topology)", Args: cobra.NoArgs,
		Long: "Serve the local lab panel on 127.0.0.1 (the Course view works without an active lab). It is meant for a single-user machine: any local user can reach the port.",
		RunE: func(*cobra.Command, []string) error {
			if port < 1024 || port > 65535 {
				return fmt.Errorf("--port %d: use a port between 1024 and 65535", port)
			}
			backend, err := panelBackend(o, st, dockerContext, tty && !noColor)
			if err != nil {
				return err
			}
			return signals(func(ctx context.Context) error {
				return panel.Serve(ctx, backend, port, func(url string) {
					_, _ = fmt.Fprintf(out, "Lab panel on %s (127.0.0.1 only; Ctrl-C to stop)\n", url)
					if !noOpen {
						panel.OpenBrowser(url)
					}
				})
			})
		}}
	panelCmd.Flags().IntVar(&port, "port", 13100, "port on 127.0.0.1")
	panelCmd.Flags().BoolVar(&noOpen, "no-open", false, "do not open the browser")

	check := &cobra.Command{Use: "check", Short: "Run the lab checks", Args: cobra.NoArgs,
		RunE: run(func(ctx context.Context, e *lab.Engine) error {
			l, rs, err := e.Check(ctx, task)
			if err != nil {
				return err
			}
			if asJSON {
				err = lab.WriteResultsJSON(out, l, rs)
			} else {
				err = lab.WriteResults(out, l, rs, e.Color)
			}
			if err != nil {
				return err
			}
			if !lab.AllPass(rs) {
				return exitError{1}
			}
			return nil
		})}
	check.Flags().BoolVar(&asJSON, "json", false, "emit JSON")
	check.Flags().StringVar(&task, "task", "", "only run the checks of this task")

	hint := &cobra.Command{Use: "hint", Short: "Reveal the next hint for the first failing check", Args: cobra.NoArgs,
		RunE: run(func(ctx context.Context, e *lab.Engine) error { return e.Hint(ctx, checkID) })}
	hint.Flags().StringVar(&checkID, "check", "", "hint for this check id instead of the first failing one")

	reset := &cobra.Command{Use: "reset", Short: "Redeploy the active lab from scratch", Args: cobra.NoArgs,
		RunE: run(func(ctx context.Context, e *lab.Engine) error {
			noteContextFallback(st.err)
			return e.Reset(ctx)
		})}

	solution := &cobra.Command{Use: "solution", Short: "Print the worked solution (--apply runs it)", Args: cobra.NoArgs,
		RunE: run(func(ctx context.Context, e *lab.Engine) error { return e.Solution(ctx, apply, yes) })}
	solution.Flags().BoolVar(&apply, "apply", false, "run the solution steps in the lab")
	solution.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")

	stop := &cobra.Command{Use: "stop", Short: "Destroy the active lab", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			e, err := activeEngine(force)
			if err != nil {
				return err
			}
			return signals(func(ctx context.Context) error { return hintElsewhere(e.Stop(ctx, force), e.Context) })
		}}
	stop.Flags().BoolVar(&force, "force", false, "clear the state and files even if destroying the lab fails")

	var all, verbose bool
	var verifyCourse string
	// verifyTargets is the course and labs verify runs on: one lab by name, or every lab of a course.
	verifyTargets := func(args []string) (*catalog.Course, []*labspec.Lab, error) {
		cat, err := openCatalog(o, os.Getenv)
		if err != nil {
			return nil, nil, err
		}
		if !all {
			name, err := qualify(verifyCourse, args[0])
			if err != nil {
				return nil, nil, err
			}
			c, l, err := resolveLab(cat, name)
			if err != nil {
				return nil, nil, err
			}
			return c, []*labspec.Lab{l}, nil
		}
		var c *catalog.Course
		if verifyCourse != "" {
			c, err = namedCourse(cat, verifyCourse)
		} else if c, err = currentCourse(cat); err == nil && c == nil && len(cat.Courses) > 0 {
			err = errors.New("no course selected; name one with --course")
		}
		if err != nil || c == nil {
			return nil, nil, err
		}
		return c, c.Labs, nil
	}
	verify := &cobra.Command{Use: "verify [lab]", Short: "Gate: deploy, check, solve, check, destroy", Hidden: true,
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if all == (len(args) == 1) {
				return fmt.Errorf("give either a lab or --all")
			}
			c, sel, err := verifyTargets(args)
			if err != nil {
				return err
			}
			e, err := engine(c)
			if err != nil {
				return err
			}
			noteContextFallback(st.err)
			e.Verbose = verbose
			return signals(func(ctx context.Context) error {
				failed := false
				for _, l := range sel {
					if err := e.Verify(ctx, l); err != nil {
						failed = true
						_, _ = fmt.Fprintf(out, "FAIL  %s: %v\n", l.ID, err)
					} else {
						_, _ = fmt.Fprintf(out, "PASS  %s\n", l.ID)
					}
					if ctx.Err() != nil {
						break
					}
				}
				if failed || ctx.Err() != nil {
					return exitError{1}
				}
				return nil
			})
		}}
	verify.Flags().BoolVar(&verbose, "verbose", false, "print the duration of every phase and step")
	verify.Flags().BoolVar(&all, "all", false, "verify every lab of the course")
	verify.Flags().StringVar(&verifyCourse, "course", "", "course of the lab (default: resolved from its name; with --all the current one)")

	root.AddCommand(list, start, status, panelCmd, check, hint, reset, solution, stop, verify)
	return root
}

func randSuffix() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// allLabs lists the labs of every usable course under their qualified ids; broken courses are reported.
func allLabs(cat *catalog.Catalog, warn io.Writer) []*labspec.Lab {
	var out []*labspec.Lab
	for _, c := range cat.Courses {
		if err := usable(c); err != nil {
			_, _ = fmt.Fprintf(warn, "warning: %v\n", err)
			continue
		}
		for _, l := range c.Labs {
			q := *l
			q.ID = l.QualifiedID()
			out = append(out, &q)
		}
	}
	return out
}
