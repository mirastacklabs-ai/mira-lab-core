// SPDX-License-Identifier: Apache-2.0

package app

import (
	"io"
	"os"
	"os/signal"
	"syscall"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/lab"
	"github.com/mirastacklabs-ai/mira-lab-core/internal/mcp"
)

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// newMCP builds `mira mcp`: the MCP tutor server on stdin/stdout. Only protocol frames go to out; logs go to stderr.
func newMCP(o Options, st streams) *cobra.Command {
	out := st.out
	var dockerContext, courseID string
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Serve the lab tutor over MCP (stdio) for an AI harness",
		Long: "Serve the lab tutor over the Model Context Protocol on stdin/stdout, so the learner's AI harness can teach the course.\n" +
			"Only protocol frames go to stdout; logs go to stderr. Register it with the harness, for example:\n" +
			"  claude mcp add mira -- mira mcp",
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			// One course per server process.
			bound, err := bind(o, "mira mcp", dockerContext, courseID, st.err)
			if err != nil {
				return err
			}
			// stdin carries the protocol, so a confirmation prompt reads nothing and is declined.
			engine := func(w io.Writer) (*lab.Engine, error) {
				return newEngine(o, bound.course, newStreams(nil, w, st.err), dockerContext, false)
			}
			// Build one now so a bad setup fails at startup, not on the first tool call.
			probe, err := engine(io.Discard)
			if err != nil {
				return err
			}
			id, title := bound.courseID()
			b := &mcp.EngineBackend{
				Labs:     probe.Labs,
				Progress: probe.Progress,
				CourseID: id,
				Title:    title,
				Stale:    bound.check,
				NewEngine: func(w io.Writer) (*lab.Engine, error) {
					e, err := engine(w)
					if err != nil {
						return nil, err
					}
					e.Telemetry.Enabled = true // like `mira lab start` without --no-telemetry; only Start reads it
					return e, nil
				},
			}
			ctx, stop := signal.NotifyContext(c.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			t := &sdk.IOTransport{Reader: io.NopCloser(c.InOrStdin()), Writer: nopWriteCloser{out}}
			return mcp.NewServer(b, o.Build.withDefaults().Version, bound.tutor()).Run(ctx, t)
		},
	}
	cmd.Flags().StringVar(&courseID, "course", "", "course to serve when no lab is active (default: the current one)")
	cmd.Flags().StringVar(&dockerContext, "context", "", "docker context (default: $MIRA_DOCKER_CONTEXT; on macOS colima-mira-lab if it exists, else colima-mira)")
	return cmd
}
