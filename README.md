# mira-lab-core

The engine for new Mira courses, compute first: the `mira` CLI, lab engine, lab panel, course tracker, MCP tutor,
telemetry and helper binaries. Course repositories hold the content (labs, dashboards, images) and build their own
`mira` binary on top of core.

**Status: C0: copied from [clab-mira-rdma](https://github.com/mirastacklabs-ai/clab-mira-rdma)@`5a4552a`,
v0.1.0.** clab-mira-rdma keeps its own engine; new courses build on core. C0 is a pure copy: behaviour is still that
of the RDMA course. Design and milestones are in
[concept.md](concept.md), implementation plans in [docs/plans/](docs/plans/).

## Public packages

Course repositories import these two packages and nothing else. Everything else is under `internal/`.

| Package | What it is |
|---|---|
| `github.com/mirastacklabs-ai/mira-lab-core/app` | the `mira` command tree: `Options`, `Run`, `Main` |
| `github.com/mirastacklabs-ai/mira-lab-core/labspec` | the `lab.yaml` format: load, find and validate labs |

## Wiring a course

A course binary embeds its labs and dashboards and hands them to `app.Main`:

```go
package main

import (
    "github.com/mirastacklabs-ai/mira-lab-core/app"

    "example.com/course/labs" // embed.FS with the lab directories at its root
)

// Set with -ldflags "-X main.version=... -X main.commit=... -X main.date=...".
var version, commit, date string

func main() {
    app.Main(app.Options{
        Course: app.Course{Labs: labs.FS}, // Dashboards: Grafana JSON files at the FS root, or nil
        Build:  app.Build{Version: version, Commit: commit, Date: date},
    })
}
```

A nil `Labs` is a course without labs. The version still maps onto the RDMA course's
`ghcr.io/mirastacklabs-ai/mira-{host,switch,ibsim}` release line, so until C1 a new course sets `MIRA_HOST_IMAGE`,
`MIRA_SWITCH_IMAGE` and `MIRA_IBSIM_IMAGE`.

Until C1, a core-based course binary shares `~/.mira` (`state.json`, `progress.json`) with clab-mira-rdma's production
`mira`, so run it with its own `MIRA_HOME`. C1 (F3) gives core its own home and per-course state and never touches
the files of clab-mira-rdma.

Two helper binaries live in `cmd/`: `mira-host-exporter` and `mira-mcp-it`. A course builds them from the pinned core
version with `tool` directives in its `go.mod`. `cmd/mira` is the engine with no course; it is not released.

## Development

Everything runs in containers: install nothing on the host. `make help` lists the targets.

```sh
make lint spdx-check go-test go-lint go-vet-darwin go-build
tools/golden-check.sh ../clab-mira-rdma 5a4552a
```

`tools/golden-check.sh` proves that the copied test data is byte-identical to clab-mira-rdma@`5a4552a`. See
[CONTRIBUTING.md](CONTRIBUTING.md) for sign-off and license headers.

## RDMA defaults still in core

C0 copied these unchanged. Each becomes pluggable in the milestone shown ([concept.md](concept.md) sections 3 and 7).

| RDMA default in core | Owning milestone |
|---|---|
| Tutor instructions (`internal/mcp/teacher/`) and the guard allowlist | C2 / F4 |
| Topology dashboards (`topodash`), telemetry scrape of `swd`, host exporter RDMA counters | C2 / F5 |
| Runner image names; doctor rxe/siw checks; "RDMA" command strings; lab-id aliases; progress keys | C1 / F2–F3 |
| Panel branding | C3 / F7 |
| `vm/colima` lab VM setup (not copied yet) | C2 / F4 |
| Image repo and tag = course version (the release line of clab-mira-rdma) | C1 / F2–F3 |
| Learner home `~/.mira` shared with clab-mira-rdma | C1 / F3 |
| `mira gen-docs` output links `env.md`, which core doesn't have yet | C1 |
| No third-party notices recipe for course binaries | K0 |

## License

Apache-2.0, see [LICENSE](LICENSE). The fonts in `internal/panel/static/fonts/` ship under OFL-1.1 (texts alongside).
Course binaries must ship third-party notices: port the `third-party-notices` recipe of clab-mira-rdma before the
first course release.
