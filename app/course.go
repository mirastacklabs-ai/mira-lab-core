// SPDX-License-Identifier: Apache-2.0

package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/catalog"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/course"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/lab"
	"github.com/mirastacklabs-ai/mira-lab-core/labspec"
)

// courseBackend is what the course commands need from the lab engine (a fake in tests).
type courseBackend interface {
	// Course is the id and title of the course the commands act on.
	Course() (id, title string)
	// MakeCurrent makes it the current course.
	MakeCurrent() error
	Labs() []*labspec.Lab
	Progress() (*course.Progress, error)
	Resume(ctx context.Context, labID string, telemetry bool) (string, error)
	RedoTask(ctx context.Context, task string) error
	ForgetProgress(ctx context.Context, labID string) error
	// ActiveLab is the id of the lab that is running now (after Resume: the one it started).
	ActiveLab() (string, error)
	Confirm(prompt string) bool
}

type engineBackend struct {
	*lab.Engine
	cat    *catalog.Catalog
	course *catalog.Course
}

func (b engineBackend) Course() (string, string) { return b.course.ID, b.course.Title }

// MakeCurrent takes the home lock, so it must run after the engine call that held it.
func (b engineBackend) MakeCurrent() error { return b.cat.SetCurrent(b.course.ID) }

// Resume starts the lab with or without the telemetry nodes, like `mira lab start` (only Start reads the flag).
func (b engineBackend) Resume(ctx context.Context, labID string, telemetry bool) (string, error) {
	b.Telemetry.Enabled = telemetry
	return b.Engine.Resume(ctx, labID)
}
func (b engineBackend) Labs() []*labspec.Lab { return b.Engine.Labs }
func (b engineBackend) Progress() (*course.Progress, error) {
	if b.Engine.Progress == nil {
		return course.NewProgress(), nil
	}
	return b.Engine.Progress.Load()
}
func (b engineBackend) ActiveLab() (string, error) {
	d, err := b.StatusDoc()
	if err != nil {
		return "", err
	}
	return d.Lab, nil
}
func (b engineBackend) Confirm(p string) bool { return b.Engine.Confirm != nil && b.Engine.Confirm(p) }

func (b engineBackend) RedoTask(ctx context.Context, task string) error {
	return hintElsewhere(b.Engine.RedoTask(ctx, task), b.Context)
}

// newCourse builds the `mira course` command tree on the real engine.
func newCourse(o Options, st streams, tty bool) *cobra.Command {
	var dockerContext string
	var noColor bool
	backend := func(courseID, name string, onActive, docker bool) (courseBackend, string, error) {
		cat, err := openCatalog(o, os.Getenv)
		if err != nil {
			return nil, "", err
		}
		var c, active *catalog.Course
		var ctx string
		if onActive {
			if ctx, err = dockerContextFor(dockerContext, os.Getenv); err != nil {
				return nil, "", err
			}
			if active, err = courseForActive(cat, ctx); err != nil {
				return nil, "", err
			}
		}
		switch {
		case active != nil: // the command targets the running lab
			if courseID != "" && !strings.EqualFold(courseID, active.ID) {
				st, err := lab.Store{Path: cat.Layout.State()}.Load()
				if err != nil {
					return nil, "", err
				}
				if a := st.ActiveIn(ctx); a != nil {
					return nil, "", fmt.Errorf("--course %s disagrees with the active lab %s/%s", courseID, a.Course, a.Lab)
				}
				return nil, "", fmt.Errorf("--course %s disagrees with the active course %s", courseID, active.ID)
			}
			c, err = active, usable(active)
		case name != "": // the lab says which course
			if name, err = qualify(courseID, name); err != nil {
				return nil, "", err
			}
			var l *labspec.Lab
			if c, l, err = resolveLab(cat, name); err == nil {
				name = l.ID
			}
		case courseID != "":
			c, err = namedCourse(cat, courseID)
		default:
			if c, err = currentCourse(cat); err == nil && c == nil {
				err = noCourse(cat)
			}
		}
		if err != nil {
			return nil, "", err
		}
		var e *lab.Engine
		if docker {
			e, err = newEngine(o, c, st, dockerContext, tty && !noColor)
		} else { // progress only: docker may be missing or hung
			e, err = engineOn(o, c, st, "", tty && !noColor)
		}
		if err != nil {
			return nil, "", err
		}
		return engineBackend{e, cat, c}, name, nil
	}
	return newCourseWith(st, newCourseManage(o, st), backend, func(root *cobra.Command) {
		root.PersistentFlags().StringVar(&dockerContext, "context", "", "docker context (default: $MIRA_DOCKER_CONTEXT; on macOS colima-mira-lab if it exists, else colima-mira)")
		root.PersistentFlags().BoolVar(&noColor, "no-color", false, "disable colored output")
	})
}

// backendFunc builds the backend of the course with courseID ("" = the current one), or, when lab is given, of that
// lab's course; it returns the lab's plain id. With onActive the course of the active lab, if any, is the one. Without
// docker the backend only reads and changes recorded progress.
type backendFunc func(courseID, lab string, onActive, docker bool) (courseBackend, string, error)

// newCourseWith builds the command tree on backend; manage are the commands on the installed courses.
func newCourseWith(st streams, manage []*cobra.Command, backend backendFunc, flags func(*cobra.Command)) *cobra.Command {
	out := st.out
	var asJSON, yes, noTelemetry bool
	var format, outFile, courseID string

	// signals runs f with a context cancelled by SIGINT/SIGTERM.
	signals := func(f func(ctx context.Context) error) error {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return f(ctx)
	}
	// runOn builds the backend of the selected course (onActive: of the active lab's) and runs f.
	runOn := func(onActive, docker bool, f func(ctx context.Context, b courseBackend, args []string) error) func(*cobra.Command, []string) error {
		return func(_ *cobra.Command, args []string) error {
			b, _, err := backend(courseID, "", onActive, docker)
			if err != nil {
				return err
			}
			return signals(func(ctx context.Context) error { return f(ctx, b, args) })
		}
	}
	run := func(f func(ctx context.Context, b courseBackend, args []string) error) func(*cobra.Command, []string) error {
		return runOn(false, false, f)
	}
	// progressMap is the curriculum map of the backend's course.
	progressMap := func(b courseBackend) (course.Map, *course.Progress, error) {
		p, err := b.Progress()
		if err != nil {
			return course.Map{}, nil, err
		}
		m := course.BuildMap(b.Labs(), p)
		m.Course, m.Title = b.Course()
		return m, p, nil
	}

	root := &cobra.Command{Use: "course", Short: "Show your progress through a course", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, args []string) error {
			err := run(func(_ context.Context, b courseBackend, _ []string) error {
				m, _, err := progressMap(b)
				if err != nil {
					return err
				}
				if asJSON {
					enc := json.NewEncoder(out)
					enc.SetIndent("", "  ")
					return enc.Encode(m)
				}
				_, err = io.WriteString(out, courseText(m))
				return err
			})(c, args)
			var none noCourseError
			if errors.As(err, &none) { // nothing to show is not a failure
				_, err = fmt.Fprintln(out, none.msg)
			}
			return err
		}}
	root.Flags().BoolVar(&asJSON, "json", false, "emit JSON")
	if flags != nil {
		flags(root)
	}

	resume := &cobra.Command{Use: "resume [lab]", Short: "Start a lab and replay earlier tasks so you land on the current one", Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := ""
			if len(args) == 1 {
				name = args[0]
			}
			b, id, err := backend(courseID, name, false, true)
			if err != nil {
				return err
			}
			noteContextFallback(st.err)
			return signals(func(ctx context.Context) error {
				task, err := b.Resume(ctx, id, !noTelemetry)
				if err != nil {
					return err
				}
				if name != "" {
					if err := b.MakeCurrent(); err != nil {
						_, _ = fmt.Fprintf(st.err, "warning: could not change the current course: %v\n", err)
					}
				}
				active, err := b.ActiveLab()
				if err != nil {
					return err
				}
				return writeResumed(out, b.Labs(), active, task)
			})
		}}

	resume.Flags().BoolVar(&noTelemetry, "no-telemetry", false, "do not add the VictoriaMetrics and Grafana nodes")

	redo := &cobra.Command{Use: "redo <task>", Short: "Reset the active lab and redo a task from a clean state", Args: cobra.ExactArgs(1),
		RunE: runOn(true, true, func(ctx context.Context, b courseBackend, args []string) error {
			noteContextFallback(st.err) // redo redeploys the lab
			return b.RedoTask(ctx, args[0])
		})}

	export := &cobra.Command{Use: "export", Short: "Export a progress summary (markdown or JSON)", Args: cobra.NoArgs,
		RunE: run(func(_ context.Context, b courseBackend, _ []string) error {
			m, p, err := progressMap(b)
			if err != nil {
				return err
			}
			var data []byte
			switch format {
			case "md":
				data = []byte(course.ExportMarkdown(m, p))
			case "json":
				if data, err = course.ExportJSON(m, p); err != nil {
					return err
				}
			default:
				return fmt.Errorf("--format %q: use md or json", format)
			}
			if outFile != "" {
				return os.WriteFile(outFile, data, 0o644)
			}
			_, err = out.Write(data)
			return err
		})}
	export.Flags().StringVar(&format, "format", "md", "md or json")
	export.Flags().StringVarP(&outFile, "output", "o", "", "write to this file instead of stdout")

	forget := &cobra.Command{Use: "forget [lab]", Short: "Delete recorded progress for a lab (or for all labs)", Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			id, qualified := "", ""
			if len(args) == 1 {
				id = args[0]
				if strings.Contains(id, "/") {
					qualified = id // names its course, like resume
				}
			}
			b, labID, err := backend(courseID, qualified, false, false)
			if err != nil {
				return err
			}
			if qualified != "" {
				id = labID
			}
			course, _ := b.Course()
			what := "all recorded progress of course " + course
			if id != "" {
				what = "the recorded progress of " + course + "/" + id
			}
			if !yes && !b.Confirm("Delete "+what+"? This cannot be undone. [y/N] ") {
				_, err := fmt.Fprintln(out, "Nothing deleted.")
				return err
			}
			return signals(func(ctx context.Context) error {
				if err := b.ForgetProgress(ctx, id); err != nil {
					return err
				}
				_, err := fmt.Fprintf(out, "Deleted %s.\n", what)
				return err
			})
		}}
	forget.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")

	for _, c := range []*cobra.Command{root, resume, redo, export, forget} {
		c.Flags().StringVar(&courseID, "course", "", "course to act on (default: the current one)")
	}
	root.AddCommand(resume, redo, export, forget)
	root.AddCommand(manage...)
	return root
}

// writeResumed prints where a resume landed, on the lab that is now active.
func writeResumed(out io.Writer, labs []*labspec.Lab, labID, task string) error {
	if task == "" {
		_, err := fmt.Fprintf(out, "Resumed %s: every task is already done\n", labID)
		return err
	}
	for _, l := range labs {
		if l.ID != labID {
			continue
		}
		for _, t := range l.Tasks {
			if t.ID == task {
				_, err := fmt.Fprintf(out, "Resumed %s at %s: %s\n", l.ID, t.ID, t.Title)
				return err
			}
		}
	}
	_, err := fmt.Fprintf(out, "Resumed %s at %s\n", labID, task)
	return err
}

func courseText(m course.Map) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s): %d of %d labs done", m.Title, m.Course, m.Done, m.Total)
	if m.Hints > 0 {
		fmt.Fprintf(&b, ", %d hints used", m.Hints)
	}
	b.WriteString("\n\n")
	for _, l := range m.Labs {
		mark := "○"
		switch l.Status {
		case course.Done:
			mark = "✓"
		case course.InProgress:
			mark = "◐"
		}
		fmt.Fprintf(&b, "%-3s %s %-24s %s", l.Module, mark, l.ID, l.Title)
		if l.Status == course.InProgress {
			fmt.Fprintf(&b, " (%d/%d tasks", l.TasksDone, l.Tasks)
			if l.CurrentTask != "" {
				fmt.Fprintf(&b, ", at %s", l.CurrentTask)
			}
			b.WriteString(")")
		}
		if l.Assisted > 0 {
			b.WriteString(" ◆")
		}
		if len(l.RecommendedFirst) > 0 {
			fmt.Fprintf(&b, "  [recommended first: %s]", strings.Join(l.RecommendedFirst, ", "))
		}
		if l.Updated {
			b.WriteString("  [updated]")
		}
		b.WriteString("\n")
	}
	b.WriteString("\n✓ done  ◐ in progress  ○ not started  ◆ has assisted checks\n")
	return b.String()
}

// How long `course add` waits for a server, and for a whole download. The body has no shorter limit of its own, so a
// large course on a slow line is not cut; the installer caps its size.
const (
	downloadHeaderTimeout = 30 * time.Second
	downloadDeadline      = 10 * time.Minute
)

// downloadClient bounds the TLS handshake and the wait for the response headers by d.
func downloadClient(d time.Duration) *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSHandshakeTimeout, t.ResponseHeaderTimeout = d, d
	return &http.Client{Transport: t}
}

// newCourseManage builds the commands on courses: list, add, use, remove and check.
func newCourseManage(o Options, st streams) []*cobra.Command {
	out := st.out
	installer := func(layout catalog.Layout) catalog.Installer {
		i := catalog.Installer{Layout: layout, CoreVersion: coreVersion(o.Build.withDefaults(), readBuildInfo),
			Get: catalog.HTTPSGet(downloadClient(downloadHeaderTimeout)), Warn: st.err}
		if o.Course.Labs != nil {
			i.EmbeddedID = o.Course.ID
		}
		return i
	}
	signals := func(f func(ctx context.Context) error) error {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return f(ctx)
	}

	var asJSON bool
	list := &cobra.Command{Use: "list", Short: "List the installed courses", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			cat, err := openCatalog(o, os.Getenv)
			if err != nil {
				return err
			}
			return writeCourses(out, cat, asJSON)
		}}
	list.Flags().BoolVar(&asJSON, "json", false, "emit JSON")

	add := &cobra.Command{Use: "add <dir|file.tar.gz|https-url|name>", Short: "Install or upgrade a course", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			layout, err := homeLayout(os.Getenv)
			if err != nil {
				return err
			}
			src, err := catalog.ParseSource(args[0], os.Stat)
			if err != nil {
				return err
			}
			return signals(func(ctx context.Context) error {
				ctx, cancel := context.WithTimeout(ctx, downloadDeadline)
				defer cancel()
				res, err := installer(layout).Add(ctx, src)
				if err != nil {
					return err
				}
				c := res.Course
				if res.Previous != "" {
					_, err = fmt.Fprintf(out, "Updated %s %s -> %s (progress kept)\n", c.ID, res.Previous, c.Version)
				} else {
					noun := "labs"
					if len(c.Labs) == 1 {
						noun = "lab"
					}
					_, err = fmt.Fprintf(out, "Installed %s %s (%d %s) from %s\n", c.ID, c.Version, len(c.Labs), noun, c.Source)
				}
				if err != nil {
					return err
				}
				// Make it current if none is set. A built-in course is current without being set.
				if o.Course.Labs != nil {
					return nil
				}
				if _, err := os.Lstat(layout.Current()); !errors.Is(err, fs.ErrNotExist) {
					return err
				}
				cat, err := openCatalog(o, os.Getenv)
				if err != nil {
					return err
				}
				return cat.SetCurrent(c.ID)
			})
		}}

	use := &cobra.Command{Use: "use <id>", Short: "Select the current course", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			cat, err := openCatalog(o, os.Getenv)
			if err != nil {
				return err
			}
			c, err := namedCourse(cat, args[0])
			if err != nil {
				return err
			}
			if err := cat.SetCurrent(c.ID); err != nil {
				return err
			}
			_, err = fmt.Fprintf(out, "Current course: %s\n", c.ID)
			return err
		}}

	var purge, yes bool
	remove := &cobra.Command{Use: "remove <id>", Short: "Uninstall a course (keeps your progress)", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			layout, err := homeLayout(os.Getenv)
			if err != nil {
				return err
			}
			id := strings.ToLower(args[0])
			if purge && !yes && !st.confirm("Delete course "+id+" and its recorded progress? This cannot be undone. [y/N] ") {
				_, err := fmt.Fprintln(out, "Nothing deleted.")
				return err
			}
			return signals(func(ctx context.Context) error {
				if err := installer(layout).Remove(ctx, id, purge); err != nil {
					return err
				}
				if purge {
					_, err = fmt.Fprintf(out, "Removed %s and its progress\n", id)
				} else {
					_, err = fmt.Fprintf(out, "Removed %s (progress kept in %s)\n", id, layout.Progress(id))
				}
				return err
			})
		}}
	remove.Flags().BoolVar(&purge, "purge", false, "also delete the recorded progress")
	remove.Flags().BoolVar(&yes, "yes", false, "do not ask for confirmation")

	check := &cobra.Command{Use: "check <dir|file.tar.gz|https-url|name>", Short: "Validate a course without installing it", Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			src, err := catalog.ParseSource(args[0], os.Stat)
			if err != nil {
				return err
			}
			return signals(func(ctx context.Context) error {
				ctx, cancel := context.WithTimeout(ctx, downloadDeadline)
				defer cancel()
				c, err := installer(catalog.Layout{}).Check(ctx, src)
				if err != nil {
					return err
				}
				return writeChecked(out, c)
			})
		}}

	return []*cobra.Command{list, add, use, remove, check}
}

// writeChecked prints what `course check` found in a valid course.
func writeChecked(out io.Writer, c *catalog.Course) error {
	labs, teacher := "labs", "no"
	if len(c.Labs) == 1 {
		labs = "lab"
	}
	if c.Teacher != "" {
		teacher = "yes"
	}
	_, err := fmt.Fprintf(out, "OK %s %s: %d %s, teacher %s, allowlist %d, exporters %s, dashboards %d\n", c.ID, c.Version,
		len(c.Labs), labs, teacher, len(c.Allowlist), cmp.Or(strings.Join(c.Exporters, ","), "legacy"), c.NumDashboards)
	return err
}

// courseRow is one course of `mira course list`.
type courseRow struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Version  string `json:"version,omitempty"`
	Labs     int    `json:"labs"`
	Source   string `json:"source"`
	Current  bool   `json:"current"`
	Embedded bool   `json:"embedded,omitempty"`
	Error    string `json:"error,omitempty"` // a broken install
}

func writeCourses(out io.Writer, cat *catalog.Catalog, asJSON bool) error {
	// A broken current course marks none; its row says what is wrong.
	current, _ := cat.Current()
	rows := []courseRow{}
	for _, c := range cat.Courses {
		r := courseRow{ID: c.ID, Title: c.Title, Version: c.Version, Labs: len(c.Labs), Source: c.Source,
			Current: current != nil && current.ID == c.ID, Embedded: c.Embedded}
		if c.Embedded {
			r.Source = "embedded"
		}
		if c.Err != nil {
			r.Error = strings.ReplaceAll(c.Err.Error(), "\n", "; ")
		}
		rows = append(rows, r)
	}
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(rows)
	}
	if len(rows) == 0 {
		_, err := fmt.Fprintln(out, noCourse(cat))
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "  ID\tTITLE\tVERSION\tLABS\tSOURCE")
	for _, r := range rows {
		mark, labs := " ", strconv.Itoa(r.Labs)
		if r.Current {
			mark = "*"
		}
		if r.Error != "" {
			labs = "broken: " + r.Error
		}
		_, _ = fmt.Fprintf(tw, "%s %s\t%s\t%s\t%s\t%s\n", mark, r.ID, r.Title, cmp.Or(r.Version, "-"), labs, r.Source)
	}
	return tw.Flush()
}
