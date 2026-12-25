# Handoff

Last updated 2026-12-25 15:20. Start here when resuming. **C1 is complete and in its PR.** C0 is merged and tagged
`v0.1.0`. All C1 tasks, the gate and the final whole-branch review are done; the final fix wave is re-reviewed.
Left: PR #4 CI, squash-merge, tag `v0.2.0`, watch the release, then plan C2.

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
| C2 | F4 `course.yaml` (teacher, allowlist, VM profiles; `vm/colima` comes in here), F5 pluggable telemetry + generic host exporter | Not started, not planned | — |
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

## Resume here

1. Done: the re-review of `a314d49`, the Task 14 gate (lint, tests, build, docs and notices checks, golden-check 70
   identical, 21 modules identical to `main`, the `~/.mira` grep finds only the refusal guard), the final Opus review
   (0 P0/P1) and its fix wave `077752c`.
2. **Task 15**: wait for CI on the C1 PR, then squash-merge with the `Co-Authored-By: Claude Opus 5.5` trailer. Tag
   `v0.2.0` on `main` and watch `release.yml` (draft → verify → publish: 3 archives, 3 SBOMs, a cosign bundle). Check
   `mira version` from the darwin archive and `go list -m …@v0.2.0`. The release notes say **`app.Course.ID` is now
   required whenever `Labs` is set** (breaking for course binaries built on v0.1.0).
3. **Task 16**: delete the branch, and remove `.superpowers/sdd/2026-12-25-c1-runtime-courses` after carrying the
   deferred minors below into the C2 plan.
4. **Dependabot PRs #2 (`golang.org/x/sys` 0.51.0) and #3 (`spf13/pflag` 1.1.0)**: rebase onto the new `main`, wait
   for green CI, merge.
5. **Next: plan C2** (Opus), then compute K0. For K0:
   - its `course.yaml` needs `version:` and `core: ">=0.2.0"`;
   - labs need `telemetry: false` until F5, and image refs pinned in their topology files;
   - the repo needs a `course.tar.gz` release asset so `mira course add compute` works by name.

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

## Deferred minors (fold into C2 where they fit)

- semver: the prerelease identifier `-5` is treated as numeric, and `1.2.3-01` is accepted.
- Home guard: a symlinked ancestor gets past it while `~/.mira` doesn't exist yet. Core would then create `~/.mira`; no rdma data is at risk.
- catalog:
  - the failed-restore message points at a `.old-*` dir that the next `course add` sweeps;
  - `TestAddURL` has no `?query#frag`, so its redaction assertion can't fail;
  - `cleanName` refuses a whole tarball for a `:` or `\` even in paths that aren't installed.
- `docs-ref-check` and `notices-check` also fail on staged-but-uncommitted regenerated files (CI is unaffected).
- `gen-docs` doesn't clean `docs/reference/`, so a page it stopped producing still passes `docs-ref-check`.
- The 10-minute body deadline of `course add` has no test of its own.
- A panel or MCP server started with no course reports a newly current *broken* course's error, not the restart message.
- The installed-course `ValidName` check runs at load. The embedded-course check was added in `077752c`.

## Environment notes

- Lab VMs: `mira` (arm64) is **Running**. It was already running before this work, and something else uses it
  (container `mira-nebius-71020`), so it was left running. `mira-amd64` is stopped. The docker context is `colima`.
- The Colima VM shares only `/Users`, so never bind-mount `/private/tmp` (scratch goes in `.superpowers/`, which is gitignored).
- The SDD ledger with every round's detail is `.superpowers/sdd/2026-12-25-c1-runtime-courses/progress.md`
  (local, gitignored). The task briefs there can be regenerated from the plan.
