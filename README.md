# mira-lab-core

The engine for new Mira courses, compute first: the `mira` CLI, lab engine, lab panel, course tracker, MCP tutor,
telemetry and helper binaries. Course repositories hold the content (labs, dashboards, images). Learners add a course
to the released `mira` at run time, or a course builds its own binary with the course embedded.

**Status: C2, v0.3.0 (tagged when C2 merges): a content-only course brings its own tutor text, `show` allowlist,
dashboards and VM needs.** Courses that run on v0.2.0 run unchanged. Copied from
[clab-mira-rdma](https://github.com/mirastacklabs-ai/clab-mira-rdma)@`5a4552a`, which keeps its own engine. Design and
milestones are in [concept.md](concept.md), implementation plans in [docs/plans/](docs/plans/).

## Install

Releases carry `mira` for `linux/amd64`, `linux/arm64` and `darwin/arm64`, `checksums.txt`, SPDX SBOMs and a cosign
keyless signature of the checksums. Docker is required. On macOS the labs run in a Colima VM: `mira vm up` creates
core's own (`mira-lab`, see [vm/colima](vm/colima/README.md)); without it `mira` uses the `colima-mira` context.
If docker cannot say whether core's context exists, `mira` stops and asks for `--context`.

```sh
v=0.3.0 os=darwin arch=arm64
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

The host exporter image is signed by the same workflow:

```sh
cosign verify \
  --certificate-identity "https://github.com/mirastacklabs-ai/mira-lab-core/.github/workflows/release.yml@refs/tags/v$v" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  "ghcr.io/mirastacklabs-ai/mira-host-exporter:$v"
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

## Writing a course

A course is content only: `course.yaml`, `labs/`, `teacher/`, `dashboards/`, `LICENSE` and `README.md`. It needs no
Go, no Dockerfile and no change to core. Check it with the released `mira`, also in CI: `mira course check .`

```yaml
# course.yaml
id: compute
title: Linux Compute
version: 0.2.0
core: ">=0.3.0"
requires: []
teacher: teacher/instructions.md
show_allowlist: ["ps", "pstree", "top -b -n1", "cat /proc/*", "uptime", "pidstat", "mpstat"]
vm: {profile: default}
telemetry: {exporters: [host], dashboards: dashboards/}
```

The last four keys are optional. Each is validated when present; absent means the v0.2.0 behaviour. Unknown keys are
ignored. Paths are relative, stay inside the course and are not symlinks. A course that must also run on v0.2.0
declares `core: ">=0.2.0"` and leaves all four out.

| Key | Meaning |
|---|---|
| `teacher` | Session rules and domain notes for the tutor: UTF-8 Markdown, at most 64 KiB. The tutor gets them from `course_status`; they may be stricter than core's rules, never looser. |
| `show_allowlist` | What the tutor's `show` tool may run, see below. At most 64 entries of 256 bytes. |
| `vm` | `profile: default`, `memory_gib` (2 to 64), `swap_gib` (0 to 16), `modules` (kernel modules). |
| `telemetry.exporters` | `host` (the generic host exporter below), `swd` (the image-name targets and Topology dashboard of v0.2.0), or both. Required when `telemetry` is given. |
| `telemetry.dashboards` | A directory of Grafana dashboards: at most 64 `*.json` files of 1 MiB each. |

`show_allowlist` can only narrow what core's registry admits
([registry.go](internal/allowlist/registry.go)): `ps`, `pstree`, `top -b` with `-n1` to `-n3`, `uptime`, `free`,
`mpstat`, `pidstat`, `vmstat`, `iostat`, `cat` (listed `/proc` and cgroup v2 files, `/root/results/<file>`) and `ls`
(results only). A name alone admits all the registry admits for that command. With more words the entry is exactly
that line; a final `...` admits any further arguments the registry allows; `cat /proc/*` is one or more `/proc` or
cgroup files. `show` runs without a shell, so there are no pipes, redirects or globs. `cat /root/results/<file>` is
always admitted.

Labs that use telemetry must not set `telemetry: false`. Nodes that run `perf` are `privileged`. A topology with a
`host` exporter must not set `ports`, `binds` or `network-mode` in `topology.defaults`, `kinds.linux` or the group
either of them names. The sidecar sets its own `kind`, `image`, `cmd` and `binds`, and inherits every other key from
those places, for example `entrypoint`, `env`, `exec`, `user` and `labels`.

Dashboards query the datasource uid `mira-vm`.

### Host metrics

With `exporters: [host]` one sidecar reads the VM's `/proc` and cgroup v2 tree, so it sees every lab node; course
images need nothing. `container` is the first 12 hex digits of the container id.

| Family | Labels |
|---|---|
| `mira_host_cpu_seconds_total` | `cpu`, `mode` |
| `mira_host_context_switches_total`, `mira_host_forks_total` | |
| `mira_host_procs_running`, `mira_host_procs_blocked` | |
| `mira_host_load1`, `mira_host_load5`, `mira_host_load15` | |
| `mira_host_memory_bytes` | `field` (MemTotal, MemFree, MemAvailable, Buffers, Cached, SwapTotal, SwapFree, Dirty) |
| `mira_host_pressure_seconds_total` | `resource` (cpu, memory, io), `kind` (some, full) |
| `mira_host_disk_read_bytes_total`, `mira_host_disk_written_bytes_total`, `mira_host_disk_io_seconds_total` | `device` |
| `mira_host_net_{receive,transmit}_{bytes,packets,drops}_total` | `dev` (`veth*` left out) |
| `mira_cgroup_cpu_usage_seconds_total`, `mira_cgroup_cpu_throttled_seconds_total` | `container` |
| `mira_cgroup_memory_bytes` | `container` |
| `mira_cgroup_pressure_seconds_total` | `container`, `resource`, `kind` |
| `mira_host_source_up` | `source` (0 = that source could not be read) |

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

Two helper binaries live in `cmd/`: `mira-host-exporter` and `mira-mcp-it`. Releases carry neither as a file.
`mira-host-exporter` is the generic host exporter above, released as the multi-arch image
`ghcr.io/mirastacklabs-ai/mira-host-exporter`. `cmd/mira`, the engine with no embedded course, is released.

**Breaking in v0.3.0:** `mira-host-exporter` no longer exports RDMA counters and no longer takes `--if`,
`--rpd-socket`, `--rdma`, `--mira-dcb`, `--sys-root` or `--rdma-dev-file` (nor reads `MIRA_RDMA_NETDEV`). A course
that passes those flags must keep its own copy of the exporter.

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

| RDMA default in core | Status |
|---|---|
| Topology dashboard (`topodash`), telemetry scrape of `swd` | Only with `exporters: [swd]` or a course without `telemetry` (C2) |
| Port speed and DCQCN variables | Matter only under `exporters: [swd]` |
| Panel branding | C3 / F7 |

C2 retired the RDMA tutor text, `show` patterns, server title, host exporter and lab VM defaults. C1 retired the RDMA
image names and release line, the rxe/siw/AF_XDP/eBPF `doctor` checks, "RDMA" in the command help, lab ids and
progress keys shared between courses, the home shared with clab-mira-rdma, and the missing `env.md`.

## License

Apache-2.0, see [LICENSE](LICENSE). The fonts in `internal/panel/static/fonts/` ship under OFL-1.1 (texts alongside).
