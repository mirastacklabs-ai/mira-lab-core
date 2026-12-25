# mira-lab-core — Engineering Plan

## 1. Purpose

The shared platform behind every Mira course: the `mira` CLI, lab engine,
lab panel, course tracker, MCP tutor, telemetry and lab VM profiles.
It is copied from clab-mira-rdma v1.1.1 (`5a4552a`). clab-mira-rdma is in production and stays
untouched: it keeps its own engine and does not consume core. Course repos built on core hold content only.

## 2. Origin (what is copied from clab-mira-rdma)

| From clab-mira-rdma | To mira-lab-core |
|---|---|
| `cli/cmd/mira` (command tree) | `app/` (public: `Run`, `Main`, `Options`) + `cmd/mira` |
| `cli/cmd/mira-host-exporter`, `cli/cmd/mira-mcp-it` | `cmd/` (the host exporter was rewritten generic in C2) |
| `cli/internal/labspec` | `labspec/` (public: the lab format) |
| `cli/internal/{lab,course,panel,mcp,runner,probe,doctor,telemetry,topodash,hostexporter}` | `internal/` |
| `vm/colima` | Not copied in C0; core gets its own VM profiles in C2 (F4) |
| Not copied (rdma-only) | `labs/`, `gui/grafana/dashboards`, `swd`, `rp`, `traffic`, `images`, `cli/cmd/mira-ibfab`, `internal/ibfab` |

## 3. Required Core Changes (blockers for any second course)

| ID | Change | Why (code evidence) |
|---|---|---|
| F1 | Load labs at runtime: embedded FS + `os.DirFS($MIRA_LAB_HOME/courses/<id>/content/labs)`; `mira course add/list/use/remove` | `labs/embed.go` compiles labs into the binary |
| F2 | `course:` field in lab.yaml; namespaced id/alias (`compute/m1`); missing field = the embedding binary's course id (`app.Course.ID`, additive) | `Alias()` = module → `m1` collides across courses |
| F3 | Progress and curriculum map scoped per course, under core's own home (`$MIRA_LAB_HOME/courses/<id>/`); the global lab state (one active lab per docker context) is tagged with its course. Core never reads, rewrites or migrates the `~/.mira` files of clab-mira-rdma, which stays in production on its own engine; core's default home is distinct from `~/.mira` | `progress.json` keyed by lab id; `Map.Total` counts all labs |
| F4 | Course manifest `course.yaml`: teacher instructions, `show` allowlist, VM profile, telemetry | `teacher/instructions.md` and `guard.go` allowlist are RDMA-only |
| F5 | Pluggable telemetry: per-course exporters + dashboards; generic host exporter (CPU, mem, PSI, disk, net) | `topodash` and dashboards read `mira_port_*` from mira-swd |
| F6 | Optional `faults:` in lab.yaml with params + seed persisted in `state.json` | No fault abstraction today; Resume replays on a fresh lab |
| F7 | Panel: course switcher, per-course branding | Panel shows one curriculum |

## 4. Course Manifest (new, F4)

```yaml
# course.yaml at the course repo root; teacher, show_allowlist, vm and telemetry are optional
id: memory
title: Linux Memory
version: 0.1.0
core: ">=0.2.0"              # mira-lab-core compatibility
requires: [compute]          # advisory, like lab requires:
vm:
  profile: default           # core ships only this one
  memory_gib: 6
  swap_gib: 2
  modules: []                # kernel modules the course needs
teacher: teacher/instructions.md
show_allowlist:              # read-only commands the tutor may run
  - "ps"
  - "cat /proc/*"
  - "vmstat"
  - "free"
telemetry:
  exporters: [host]          # host | swd
  dashboards: dashboards/
```

Rules:

- Every key added since v0.2.0 is optional and validated only when present; absent means the v0.2.0 behaviour, and
  unknown keys stay ignored. A course valid on v0.2.0 runs unchanged.
- `vm.profile: default` is the stock Colima Ubuntu kernel in core's own VMs (`mira-lab`, `mira-lab-amd64`), made by
  `mira vm up`.
- `show_allowlist` entries name a command of core's registry and can only narrow it: the name alone admits all the
  registry does; with more words the line is exactly those; a final `...` admits further registry arguments;
  `cat /proc/*` is one or more `/proc` or cgroup files. `show` runs without a shell.
- Custom exporter images are parked: no course needs one yet.

## 5. Lab Format (unchanged from clab-mira-rdma)

```text
labs/m<N>-<slug>/
├── lab.yaml                       # id, module, title, summary, topology, requires,
│                                  # telemetry, ready, tasks, checks (+hints), solution
├── README.md                      # task sheet
├── teacher.md                     # ## Learning goals / ## Concepts by task / ## Checks
│                                  # ## Sim pitfalls / ## If stuck
├── solution.md
├── m<N>-<slug>.clab.yml
└── m<N>-<slug>.clab.yml.annotations.json
```

Rules:

- Folder names start with `m` and modules are `M<n>` (`course.moduleNum`).
- Faults live in topology `exec:` until F6 ships.
- Every check has hints. Every solution step is tagged with `task:` (needed by Resume).

## 6. Integrity Model

| Mode | Where | Trust |
|---|---|---|
| Practice | Local VM | Learner can read solutions and edit progress.json. For learning only |
| Graded | Hosted runner (later) | Solutions and progress kept server-side. Only this mode is used for grades |

## 7. Milestones

| Milestone | Scope | Exit criteria |
|---|---|---|
| C0 | Copy core from clab-mira-rdma; Go module rename; rdma untouched | Core tests + byte-identical goldens; rdma-compat CLI diff identical |
| C1 | F1 + F2 + F3 | Two test courses installed side by side, separate maps and progress |
| C2 | F4 + F5 | Tutor and dashboards work for a host-only course |
| C3 | F7 | Panel switches courses |
| C4 | F6 | Seeded faults survive reset/resume |
| C5 | Hosted runner (graded mode) | Separate plan |

## 8. Risks

| Risk | Mitigation |
|---|---|
| Copy drifts from RDMA v1.1.1 behaviour | C0 is a pure copy; golden tests (topodash, telemetry) byte-identical; CLI diff against rdma at C0 (the harness was retired in C1) |
| Core-based course clobbers rdma learner state | Core's home is `$MIRA_LAB_HOME` (default `~/.mira-lab`); it ignores `MIRA_HOME` and refuses rdma's `~/.mira` |
| Core-based course pulls rdma's images | Core has no image defaults: an embedded course declares its refs (`app.Course.Images`), an installed one pins them in its topologies |
| Course/core version drift | `core:` constraint in course.yaml checked by `mira course add` and `mira doctor` |
| Tutor allowlist widened unsafely | Allowlist entries validated: no shell metacharacters (same rules as `guard.go`), no write commands |
