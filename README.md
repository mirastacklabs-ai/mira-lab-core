# mira-lab-core

The engine for new Mira courses, compute first: the `mira` CLI, lab engine, lab panel, course tracker, MCP tutor,
telemetry and helper binaries. Course repositories hold the content (labs, dashboards, images). Learners add a course
to the released `mira` at run time, or a course builds its own binary with the course embedded.

**Status: C1, v0.2.0 (tagged when C1 merges): courses are installed and run side by side.** Copied from
[clab-mira-rdma](https://github.com/mirastacklabs-ai/clab-mira-rdma)@`5a4552a`, which keeps its own engine. Tutor,
telemetry and VM defaults are still those of the RDMA course (see the ledger below). Design and milestones are in
[concept.md](concept.md), implementation plans in [docs/plans/](docs/plans/).

## Install

Releases carry `mira` for `linux/amd64`, `linux/arm64` and `darwin/arm64`, `checksums.txt`, SPDX SBOMs and a cosign
keyless signature of the checksums. The first release is v0.2.0 (tagged when C1 merges). Docker is required; on macOS the labs run in the `colima-mira` VM.
The lab VM setup ships with C2; until then use a Colima profile named `mira` (docker context `colima-mira`).

```sh
v=0.2.0 os=darwin arch=arm64
base=https://github.com/mirastacklabs-ai/mira-lab-core/releases/download/v$v
curl -fLO "$base/mira_${v}_${os}_${arch}.tar.gz"
curl -fLO "$base/checksums.txt"
curl -fLO "$base/checksums.txt.sigstore.json"
cosign verify-blob --bundle checksums.txt.sigstore.json \
  --certificate-identity "https://github.com/mirastacklabs-ai/mira-lab-core/.github/workflows/release.yml@refs/tags/v$v" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
shasum -a 256 --ignore-missing -c checksums.txt
tar -xzf "mira_${v}_${os}_${arch}.tar.gz" mira
```

## Courses

```sh
mira course add compute            # or a directory, a .tar.gz file, or an https URL to one
mira course list
mira course use compute
mira lab start compute/m1          # a bare "m1" works while only one course has it
mira lab check
mira course                        # your progress through the current course
mira course remove compute         # keeps your progress; --purge deletes it
```

A bare course name downloads
`https://github.com/mirastacklabs-ai/clab-mira-<name>/releases/latest/download/course.tar.gz`. Only `course.yaml`,
`labs/`, `teacher/`, `dashboards/`, `LICENSE` and `README.md` are installed. Adding the same id again upgrades it and
keeps progress. `course.yaml` needs `id`, `title` and `version`; `core:` (for example `">=0.2.0"`) is checked against
the version of core.

`mira lab panel` and `mira mcp` serve one course, chosen when they start: the active lab's, else (`mcp --course`) the
named one, else the current one. They ask to be restarted when that stops fitting, also when they started without a
course and one is now available. All commands and variables are listed in [docs/reference/](docs/reference/).

## Home layout

Everything is kept under `$MIRA_LAB_HOME`, default `~/.mira-lab`. Core never reads or writes the `~/.mira` of
clab-mira-rdma, and ignores `MIRA_HOME`.

```text
~/.mira-lab/
  state.json, state.lock       at most one active lab per docker context, tagged with its course
  current                      the selected course
  labs/<context>/<name>/       run directories of deployed labs
  courses/<id>/progress.json   your progress in that course
  courses/<id>/content/        the installed course (course.yaml, labs/, ...); an embedded course has none
```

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
        Course: app.Course{
            ID:     "compute",       // required with Labs
            Title:  "Linux Compute", // default: ID
            Labs:   labs.FS,         // Dashboards: Grafana JSON files at the FS root, or nil
            Images: map[string]string{"MIRA_NODE_IMAGE": "ghcr.io/example/node:{version}"},
        },
        Build: app.Build{Version: version, Commit: commit, Date: date},
    })
}
```

A nil `Labs` is a binary without a course of its own. `Images` are passed to containerlab under their names; an
environment variable of the same name overrides one, and `{version}` is the build's release tag, else `edge`.
Installed courses pin their image refs in their topology files. A course binary must ship third-party notices (see
`third-party-notices` in the [Makefile](Makefile)).

Two helper binaries live in `cmd/`: `mira-host-exporter` and `mira-mcp-it`. A course builds them from the pinned core
version with `tool` directives in its `go.mod`. They are not released. `cmd/mira`, the engine with no embedded course,
is.

## Development

Everything runs in containers: install nothing on the host. `make help` lists the targets.

```sh
make lint spdx-check go-test go-lint go-vet-darwin go-build
make docs-ref-check notices-check
tools/golden-check.sh ../clab-mira-rdma 5a4552a
```

`tools/golden-check.sh` proves that the copied test data is byte-identical to clab-mira-rdma@`5a4552a`, and that the
copied testdata directories hold nothing else. See [CONTRIBUTING.md](CONTRIBUTING.md) for sign-off and license
headers.

## RDMA defaults still in core

C0 copied these unchanged. Each becomes pluggable in the milestone shown ([concept.md](concept.md) sections 3 and 7).

| RDMA default in core | Owning milestone |
|---|---|
| Tutor instructions (`internal/mcp/teacher/`), the guard allowlist and the MCP server title | C2 / F4 |
| Topology dashboards (`topodash`), telemetry scrape of `swd`, host exporter RDMA counters | C2 / F5 |
| Port speed, DCQCN and Grafana port variables; the `colima-mira` default context | C2 / F4 (VM profiles) |
| `vm/colima` lab VM setup (not copied yet); kernel module checks in `doctor` | C2 / F4 |
| Panel branding | C3 / F7 |

C1 retired the rest: the RDMA image names and release line, the rxe/siw/AF_XDP/eBPF `doctor` checks, "RDMA" in the
command help, lab ids and progress keys shared between courses, the home shared with clab-mira-rdma, and the missing
`env.md`.

## License

Apache-2.0, see [LICENSE](LICENSE). The fonts in `internal/panel/static/fonts/` ship under OFL-1.1 (texts alongside).
