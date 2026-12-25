# Handoff

Last updated 2026-12-25. Start here when resuming. **C2 is implemented on `c2-manifest-telemetry`** (Tasks 1-8 of
[its plan](plans/2026-12-25-c2-course-manifest-telemetry.md)). Left: Task 9 (gate and arm64 smoke) and Task 10 (PR,
merge, tag `v0.3.0`, release). C0 (`v0.1.0`) and C1 (`v0.2.0`) are released.

## Ground rules (user decisions, 2026-12-25)

- **clab-mira-rdma is in production and stays untouched.** It keeps its own engine. Core is a standalone copy of
  rdma@`5a4552a`. Never edit, branch, tag or run rdma, and never read, write or migrate `~/.mira`.
- **The orchestrator merges its own PRs** (squash) and tags releases once CI is green and reviews are clean
  ("You have gh cli. Do everything yourself.").
- Same working rules as the user's global CLAUDE.md: Opus plans, Sonnet implements, a read-only reviewer checks
  each batch, and an Opus reviewer checks the whole branch. Containers only on the host. The Colima `default`
  profile is for builds and lint only.
- Order: core C0, then C1 and C2, then clab-mira-compute K0–K4 (`../clab-mira-compute/concept.md`).

## Task list

| # | Phase | Status | Where |
|---|---|---|---|
| C0 | Standalone copy of rdma's engine (`app`, `labspec` public) | Done: PR #1 merged, `v0.1.0` | `main` `7f6a36b` |
| C1 | Runtime courses, `course add/list/use/remove`, qualified lab ids, per-course progress in `~/.mira-lab`, course-declared images, core releases `mira` | Tasks 0–13 done; 14–16 left | `c1-runtime-courses` |
| C2 | F4 `course.yaml` (teacher, allowlist, VM profiles, `mira vm`), F5 pluggable telemetry + generic host exporter | Tasks 1-8 done; 9-10 left | `c2-manifest-telemetry` |
| C4 | `v0.3.2`: tutor instructions fit the 4,096-unit client limit, course rules via `course_status`, announced demonstrations | In review | `c4-instr-limit` |
| K0–K4 | clab-mira-compute course on core | Not started | `../clab-mira-compute` |

C1 plan: [plans/2026-12-25-c1-runtime-courses.md](plans/2026-12-25-c1-runtime-courses.md). C1 commits on the branch:

| Tasks | Commits | Review |
|---|---|---|
| Plan | `605d296`, `ab851d1` | — |
| 0–3 semver, course manifest, core home | `9812b4e` `a3b7294` `d48d2b7`, fix `9c12414` | Clean after 1 fix round |
| 4–5 catalog, `course add/remove` | `54cfaae` `0492e6a`, fix `d411292` | Opus security review; clean after 1 round |
| 6–8 engine, `app` lab and course commands | `649cc3c` `e54fb55` `4a0955c` | Clean |
| Review fixes, 9 panel/MCP, 10 goldens + exit test, 11 release, 12 docs | `9bfddc5` `9ec7081` `deb60c9` `a449f88` `456e098` | Opus review: 0 P0/P1, 1 P2 + 8 P3 |
| Fix round 1 for 9–12 | `a314d49` | Re-reviewed: clean |
| Final review (Opus) fix wave: tutor refresh, named forget prompt, first-run hint, `<course>/<lab>` messages, download timeout | `077752c` | Re-reviewed |
| 13 real-lab smoke, arm64 | no commit | **Passed** (below) |

## C2 parked minors

- Custom exporter images (`exporters: [{name, image, port}]`): no course needs one yet.
- Per-cgroup series carry the short container id, not the lab node name (compute M5/K2 is the first consumer).
- No per-process metrics (compute's `per-process.json`); cgroup level covers K0-K1.
- The host exporter sidecar is not isolated from `entrypoint`, `env` or `exec` in `topology.defaults` (C3).
- A source that hangs on a read leaves its goroutine blocked, one per scrape.
- The `ghcr.io` host exporter package may start out private; making it public needs the user (Task 10). The release
  stays a draft until an anonymous pull works.
- `mira vm up` has run only against a stubbed `colima`; its first real run is a K0 step with the user's go-ahead.

## v0.3.0 notes

Draft for the release. v0.2.0 courses run unchanged.

Breaking:

- `mira-host-exporter` is now a generic `/proc` and cgroup v2 exporter. Its RDMA collectors and their flags (`--if`,
  `--rpd-socket`, `--rdma`, `--mira-dcb`, `--sys-root`, `--rdma-dev-file`, `MIRA_RDMA_NETDEV`) are removed. A course
  that passes them must keep its own copy of the exporter.
- The tutor's `show` tool admits only commands of core's registry: `ip`, `ethtool`, `tc` and others are refused.
  `cat` checks every argument against one rule: a listed `/proc` or cgroup file, or a single file name directly under
  `/root/results` (no globs or subdirectories), at most 4 per command.
- On macOS the default docker context is `colima-mira-lab` when it exists, else `colima-mira` as before. After
  `mira vm up`, reach labs started on v0.2.0 with `--context colima-mira`. If docker cannot say whether the context
  exists, commands stop and ask for `--context`.
- The MCP tutor's title changes from `Mira RDMA tutor` to `Mira tutor`, or `Mira <title> tutor` with a course, and
  core's RDMA teacher text and prompts are removed.

New:

- `course.yaml` takes `teacher`, `show_allowlist`, `vm` and `telemetry` (all optional, see the README), and
  `mira course check` validates a course without installing it.
- `mira vm up|status|down` creates core's lab VM (`mira-lab`, `mira-lab-amd64`).
- Image `ghcr.io/mirastacklabs-ai/mira-host-exporter` for linux/amd64 and linux/arm64, signed with cosign.
- The panel frames the course's first dashboard when the course has no Topology dashboard.

Fixed:

- A topology without `defaults.kind` failed to deploy with telemetry on v0.2.0; the appended nodes now get
  `kind: linux`.

## v0.3.2 notes

Release notes. Plan: [plans/2026-12-26-c4-tutor-instructions-limit.md](plans/2026-12-26-c4-tutor-instructions-limit.md).

Fixed:

- Claude Code cuts a server's instructions at 4,096 UTF-16 code units, so the tutor saw neither the last core rules
  nor any course's teacher text. Core's text is now compact and fits.

Changed for the tutor (CLI, `labspec`, `app`, state and progress files are unchanged):

- The course's teacher text is no longer in the `initialize` instructions. `course_status` returns it as
  `course_rules`, and core's rules as `core_rules`. A course may be stricter than core, never looser.
- `apply` and `demo_fix` stay one call, as in v0.3.1. Their descriptions and core rule 2 tell the tutor to announce
  first; a `demo_fix` result starts with a line that says the task is assisted and how long the demo took.
- A two-step notice-and-confirm was built and dropped before release: in 0 of 10 tutor runs did the notice reach the
  learner between the two calls. A server cannot see the model's text, so it cannot force an announcement.

## Resume here

1. Task 9 of the C2 plan: gate, `qa-reviewer` on the whole branch, arm64 smoke on `colima-mira`.
2. Task 10: PR, green CI, squash-merge, tag `v0.3.0`, watch the release (archives and the exporter image).
3. Dependabot PRs #2 and #3 are outside C2.
4. Compute: K0 runs on v0.2.0 (no `teacher`, `vm`, `show_allowlist` or `telemetry` keys; labs `telemetry: false`).
   After v0.3.0 it adds them with `core: ">=0.3.0"`.

## Task 13 smoke evidence (arm64, `colima-mira`, 2026-12-25 13:33)

These are the key lines from the smoke log:

```text
Installed alpha 0.1.0 (1 lab) … Installed beta 0.1.0 (2 labs)
lab verify alpha/m1 → PASS  m1-hello
Deploying m1-hello as "mira-alpha-m1-hello" … clab-mira-alpha-m1-hello-n1 running
check (expected to fail) → solution → check: PASS  hello  /tmp/hello exists on n1
Alpha Test Course (alpha): 1 of 1 labs done, 1 hints used
Beta Test Course (beta): 0 of 2 labs done
state.json: "course": "alpha", "name": "mira-alpha-m1-hello"
Lab m1-hello stopped.  SMOKE OK
```

The smoke home was torn down, and no `clab-mira-*` containers remain. amd64 real-lab proof is deferred to compute K0.

## Rulings made on the user's behalf (cost if wrong)

### C1 plan, layout and process

- The plan's departures from the concept are accepted: one global `state.json` tagged with its course, `courses/<id>/content/`, `MIRA_LAB_HOME`, `~/.mira-lab`. Task 12 updated `concept.md` to match. Cost: a rename in C2.
- Tasks ran in batches (0–3, 4–5, 6–8, 9–12), with one review per batch. Cost: coarser review.
- Per-task commit trailers name the implementing model; the squash commit carries the orchestrator trailer.

### Home and progress

- The home guard plus the old progress path locked the home after the first lab start. The plan's task order caused it. Fix: embedded-course progress moved to `courses/_embedded/` and later to `courses/<Course.ID>/`.
- `lab start` resolves the lab and re-opens the catalog under the home lock, which closes a race with remove or upgrade.

### Course commands

- `course redo` acts on the active lab's course when one is active. This differs from the brief's "current course". Cost: a one-line revert.
- Panel and MCP refuse a stale or other course with "restart mira panel/mcp" instead of rebinding.

### Release and toolchain

- Release verify-before-publish: Q01 of the Tasks 9–12 review, fixed in `a314d49`.
- `go.mod` keeps `toolchain go1.26.11` with a `go 1.26.0` floor. Dependency modules ignore toolchain lines.

### Parked

- `course add` holds the home lock during the download (the body has a 10-minute deadline; connect and headers time out at 30 s), as the plan allows. `LockHome` prints a waiting message.
- Container names can collide (course `a` + lab `b-c` vs course `a-b` + lab `c`). This is harmless: Start refuses existing names, and only one lab runs per docker context.

## Deferred minors from C1 still open

- Home guard: a symlinked ancestor gets past it while `~/.mira` doesn't exist yet. Core would then create `~/.mira`;
  no rdma data is at risk.
- Container names can collide (course `a` + lab `b-c` vs course `a-b` + lab `c`); harmless.

## Environment notes

- Lab VMs: `mira` (arm64) is **Running**. It was already running before this work, and something else uses it
  (container `mira-nebius-71020`), so it was left running. `mira-amd64` is stopped. The docker context is `colima`.
- The Colima VM shares only `/Users`, so never bind-mount `/private/tmp` (scratch goes in `.superpowers/`, which is gitignored).
- The SDD ledger with every round's detail is `.superpowers/sdd/2026-12-25-c1-runtime-courses/progress.md`
  (local, gitignored). The task briefs there can be regenerated from the plan.
