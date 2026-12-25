# C0: Extract mira-lab-core Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move the `mira` CLI engine out of clab-mira-rdma into the new Go module `github.com/mirastacklabs-ai/mira-lab-core`. clab-mira-rdma then builds the same `mira` binary from a thin wrapper, with no visible behaviour change.

**Architecture:** This is a pure move. `cli/internal/*` (except `ibfab`) and `cli/cmd/{mira-host-exporter,mira-mcp-it}` move to core unchanged, apart from import paths. The `mira` command tree moves into a new public package `app`. A course binary calls `app.Main` with its embedded labs and dashboards. `labspec` becomes the second public package, because the lab format is the contract between core and a course. rdma keeps `cli/cmd/mira` (a wrapper of about 20 lines), `mira-ibfab`, `labs/`, `gui/` and everything that is not Go.

**Tech Stack:** Go 1.26.11, cobra, MCP go-sdk, golangci-lint v2.15.0, Docker on Colima, Containerlab lab VMs `mira` (arm64) and `mira-amd64` (x86_64).

**Spec:** [../../concept.md](../../concept.md) (§2 Origin, §7 milestone C0, §8 risk "Extraction breaks published RDMA v1.1.1"). The source repo is `/Users/aarvee/repos/github/public/clab-mira-rdma` (read its `CLAUDE.md`). Below, `RDMA` = that path and `CORE` = `/Users/aarvee/repos/github/public/mira-lab-core`.

## Scope change (2026-12-25, user decision)

clab-mira-rdma is in production and **stays untouched**: it keeps its own engine and does not consume
mira-lab-core. Core is a standalone copy of clab-mira-rdma@`5a4552a`, and new courses (compute first) build
on it. As a result:

- **Dropped:** Tasks 8, 9, 10, 11, 12, 14 and 15 (all rdma changes, the rdma lab gates and the rdma PR).
  Decision 3's rdma wiring, Decision 4's rdma release notes and D86 no longer apply.
- **New Task 8R (core only):** `validation/rdma-compat/cli-diff.sh` builds a throwaway local binary from core
  `app` plus a read-only mount of rdma's `labs/` and `gui/` at BASE, and diffs it against the BASE binary
  (the command list of the old Task 10). Nothing is committed to rdma, and the binary is not released.
- **Task 13** stays: core PR, the user merges, then tag `v0.1.0`. **Task 16** cleans core only.
- Real-lab proof moves to compute K0, the first course to run on core.

## Global Constraints

- **Containers only. Install nothing on the host.** Every build, test and lint runs through `make DOCKER="docker --context colima" <target>`. Host tools you may use: git, gh, make, shasum, cmp, diff, colima, docker CLI, and the `mira` binaries the plan builds.
- **Never modify the Colima `default` profile.** Use it only for builds and lint (`--context colima`). Labs run only on `colima-mira` and `colima-mira-amd64`.
- **Branch `c0-extract` in both repos**, cut from `origin/main`. One PR per repo. The user merges.
- **Stage files by name.** Never `git add .`, `git add -A` or `git commit -a`. Every commit is signed off and ends with the trailer:
  `git commit -s -m "<subject>" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"`.
- **Every PR body ends with** `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.
- **Pure move.** No refactors, renames, new behaviour or user-visible strings beyond this plan. "RDMA" in moved strings stays. Never run `go test -update`. Golden files are copied, never regenerated.
- **Dependency versions are frozen.** Third-party module versions in core and in rdma's `cli` must equal those of rdma at `BASE` (Task 0).
- **SPDX:** `// SPDX-License-Identifier: Apache-2.0` (or `#` / `/* */`) on every new or moved source file. DCO via `-s`.
- **One background waiter per long job** (smoke-all, image builds). It tails the job's log and exits on `FAIL|ERROR|level=fatal|Traceback|exit [1-9]`, on success, or when the job dies. Never wait with a plain `sleep`. Template:
  `until grep -qE "FAIL|ERROR|level=fatal|Traceback|exit [1-9]|=== smoke-all summary ===" "$LOG" || ! pgrep -f "make.*smoke-all" >/dev/null; do sleep 30; done`
- **After every lab run:** `containerlab destroy --cleanup` for anything left over, then check `docker --context colima-mira ps -a` and `docker --context colima-mira-amd64 ps -a` show no lab containers.
- **Blocked? Report at once and stop** (SendMessage to the orchestrator). Never wait on a decision.
- **Don't touch rdma's published tags or releases** (`v1.1.1` and earlier). C0 cuts no rdma tag. The only new tag is core `v0.1.0`, created in Task 13 after the user merges.
- **Push only in Tasks 13 and 15, after the orchestrator confirms.** No force-push.
- **Model routing:** implementation tasks go to `sonnet`, and Task 5 escalates to `opus` only after two failed fixes. The gate tasks (12–16) are run or watched by the orchestrator.

## Review Focus

1. **Build metadata isn't passed through.** If rdma's ldflags (`main.version/commit/date`) don't reach `app`, `mira version` prints `dev` and the image refs fall back to `:dev`, so every release would pull the wrong `mira-host`/`mira-switch`/`mira-ibsim` tag. Tests: `TestRunVersionUsesBuild`, `TestEngineImagesUseBuildVersion` (Task 5); snapshot `mira version` (Task 14).
2. **Golden or fixture drift.** Tests in core could quietly read different inputs (rdma's labs are no longer next door), or a golden could get regenerated. The "byte-identical" claim would then be false. Test: `tools/golden-check.sh` (Task 3), run again in Tasks 7 and 14.
3. **rdma builds only through the local workspace.** CI, goreleaser and the Docker `BIN=build` stages need the pinned module: no `replace`, full `go.sum`, `tool` directives present. Tests: Task 14 runs with `CORE_DIR` unset, plus `TestNoCoreReplace` (Task 8) and a `docker build --target exporter-build` (Task 14).
4. **Visible CLI change.** Help text, flags, `lab list` and `course` output, colour/TTY detection, `docs/reference/cli.md` or `THIRD_PARTY_NOTICES` could drift. Tests: `validation/core/cli-diff.sh` against the `BASE` binary, `TestCLIGolden`, no diff from `make docs-ref` or `make third-party-notices` (Tasks 9, 10, 12, 14); `TestRunTTYOnlyForCharDevice` (Task 5).
5. **Embedded assets get lost.** A nil or unwired labs FS, dashboards FS, teacher files or panel static files, or helper binaries built from the wrong source, would show as an empty `lab list`, missing Grafana dashboards, a tutor with no instructions, or a stale exporter. Tests: `TestWrapperLabs`, `TestWrapperDashboards` (Task 9); `TestMCPCommandServesInitialize` against a fixture course (Task 5); obs-it and mcp-it in `smoke-all` (Tasks 12, 14).

---

## Decisions

| # | Decision | Rationale |
|---|---|---|
| 1 | Module path is `github.com/mirastacklabs-ai/mira-lab-core` (repo root). There are exactly two public packages: `app` (entry point) and `labspec` (lab.yaml format). Everything else lives under `internal/`. There is no `pkg/` directory. | rdma can import only non-internal packages. `labspec` is the core-to-course contract (concept §5) that every course's own tests validate against. Keeping the rest internal leaves C1/C2 free to refactor. `pkg/` adds nothing in Go. |
| 2 | Core exposes `app.Main(app.Options)` and `app.Run(...)`. rdma keeps `cli/cmd/mira` as a thin wrapper that passes `labs.FS`, its Grafana dashboards and its ldflags build info. Teacher instructions, the guard allowlist, topodash/swd telemetry, doctor rxe checks, runner image names and the "RDMA" strings move into core unchanged, as RDMA defaults. `mira-ibfab` and `internal/ibfab` stay in rdma's `cli` module. | Only `labs/` and `gui/` live outside `cli/` today, so only they need injecting. Making the rest pluggable is F4/F5 (C2). Doing it now would break the "pure move" exit criterion. The leftover RDMA-specific code is listed in core's README (Task 7) so C1/C2 can find it. |
| 3 | Dev wiring: rdma's Makefile gets `CORE_DIR=../mira-lab-core`. This mounts core read-only at `/core` and sets `GOWORK=/w/.core/go.work`, a gitignored file the Makefile generates. Committed `cli/go.mod` always says `require github.com/mirastacklabs-ai/mira-lab-core v0.1.0`, never a `replace`. Release order: the core PR merges, then core gets tag `v0.1.0`, then rdma runs `GOWORK=off go mod tidy` against `v0.1.0`, passes the final gate, and opens its PR. No pseudo-versions. | Docker `BIN=build` stages, goreleaser and GitHub CI can only use a published module. Pseudo-versions of branch commits disappear after a squash-merge. Because the tag points at the reviewed and merged commit, rdma's go.sum pins what was reviewed. |
| 4 | Core owns its own Makefile (go-test, go-lint, go-vet-darwin, go-build, lint-md, lint-sh, lint-actions, spdx-check), with the same pinned images as rdma. It also owns `.golangci.yml`, `.editorconfig`, `.markdownlint-cli2.yaml`, `ci.yml` (markdown, plus go on ubuntu-24.04 and ubuntu-24.04-arm), dependabot, a PR template and DCO in CONTRIBUTING. Core has **no goreleaser and no binary release in C0**. rdma keeps `.goreleaser.yaml`, `release.yml` and `image.yml` unchanged in substance. rdma's release still builds `mira` (`cli/cmd/mira`, the same ldflags and 3 archives) plus the images. `mira-host-exporter` and `mira-mcp-it` are built from core through `tool` directives in rdma's `cli/go.mod`. | One binary keeps one release channel. A standalone core `mira` only makes sense once labs load at runtime (F1, C1). `tool` directives keep the helper binaries pinned to the same core version as `mira`. |
| 5 | "No visible behaviour change" is proven by: (a) `tools/golden-check.sh`: every moved testdata file and fixture is byte-identical to `BASE`; (b) `go test ./...` green in core and in rdma (`cli`, `gui`); (c) `validation/core/cli-diff.sh`: identical stdout, stderr and exit code for a fixed command list, comparing the `BASE` binary and the new one; (d) no diff from `make docs-ref` or `make third-party-notices`; (e) identical third-party `go list -m all`; (f) `make smoke-all` green on `mira` and `mira-amd64` against tagged core `v0.1.0`. | Each check covers a different layer: unit goldens, command surface, licences, dependencies, and real labs on both arches. Together they cover concept §8's mitigation. |
| 6 | `vm/colima` **stays in rdma in C0** (a deviation from concept §2). It moves to core with F4 "VM profile" in C2. | The script runs on the host from rdma's Makefile gates, and nothing in core uses it yet. Moving it now would make rdma reach into a module cache that lives inside a Docker volume. |
| 7 | Files are copied with `git archive BASE` and no history is imported. The commit message names `clab-mira-rdma@BASE`. | That keeps bytes exact and needs no host tool such as git-filter-repo. History stays readable in rdma. |

### Public API (core `app`, Task 5)

```go
package app // github.com/mirastacklabs-ai/mira-lab-core/app

// Course is what a course repo compiles into its mira binary.
// C1 adds runtime-loaded courses; adding fields is non-breaking.
type Course struct {
    Labs       fs.FS // lab directories at the FS root (m0-…/lab.yaml); nil = no labs
    Dashboards fs.FS // Grafana dashboard JSON files at the FS root; nil = none
}

// Build is the course binary's ldflags metadata. Empty fields print as "dev", "none", "unknown".
type Build struct{ Version, Commit, Date string }

type Options struct {
    Course Course
    Build  Build
}

// Run executes the mira command tree with args (without argv[0]) and returns the process exit code:
// 0 ok, exitError code as-is, 2 for any other error (printed as "mira: <err>" on stderr).
// Colour/TTY is on only when stdout is an *os.File character device and NO_COLOR is unset.
func Run(o Options, args []string, stdin io.Reader, stdout, stderr io.Writer) int

// Main is os.Exit(Run(o, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)).
func Main(o Options)
```

Unexported (core tests only): `newRoot(o Options, p probe.Probe, out io.Writer, tty bool) *cobra.Command`, `newEngine(o Options, out io.Writer, dockerContext string, color bool) (*lab.Engine, error)`.

### rdma wrapper (Task 9)

```go
// cli/cmd/mira/main.go
var (version = "dev"; commit = "none"; date = "unknown") // set by -ldflags, unchanged
func main() {
    app.Main(app.Options{Course: app.Course{Labs: labs.FS, Dashboards: dashboards()},
        Build: app.Build{Version: version, Commit: commit, Date: date}})
}
```

## File-move map

`BASE` = `git -C RDMA rev-parse origin/main` at Task 0 (5a4552a when this plan was written; v1.1.1 + one README fix).

| Old path (RDMA @ BASE) | New path | Notes |
|---|---|---|
| `cli/internal/{lab,course,panel,mcp,runner,probe,doctor,telemetry,topodash,hostexporter}/**` | CORE `internal/<same>/**` | Import paths rewritten only. Includes testdata, `mcp/teacher/`, `panel/static/`. |
| `cli/internal/labspec/**` | CORE `labspec/**` | Now public. The 3 real-lab tests move to rdma (below). |
| `cli/cmd/mira/{course,lab,mcp,engine,gendocs}.go` and `main.go` minus `main()`, `var version…` | CORE `app/{course,lab,mcp,engine,gendocs,app}.go` | `package app`. `newEngine` takes `Options`. |
| `cli/cmd/mira/{main,course,gendocs}_test.go` | CORE `app/{app,course,gendocs}_test.go` | Adapted to `newRoot(o, …)` with fixture labs. |
| `cli/cmd/mira/dashboards.go` | stays RDMA | Still `fs.Sub(gui.Dashboards, "grafana/dashboards")`. |
| `cli/cmd/mira-host-exporter/`, `cli/cmd/mira-mcp-it/` | CORE `cmd/<same>/` | Built by rdma through `tool` directives. |
| (new) | CORE `cmd/mira/main.go` | `app.Main(app.Options{})`. Not released in C0. |
| `labs/<id>/<id>.clab.yml(.annotations.json)` for the 10 topodash ids | CORE `internal/topodash/testdata/labs/<id>/` | Snapshot fixture. `labsDir = "testdata/labs"`. |
| `labs/{m3-pfc-lossless,m5-ecn-dcqcn}/<id>.clab.yml`, `gui/grafana/dashboards/fabric.json` | CORE `internal/telemetry/testdata/labs/<id>/`, `internal/telemetry/testdata/fabric.json` | Snapshot fixture. `labsDir = "testdata/labs"`. |
| `cli/internal/lab/lab_test.go` path `../labspec/testdata/labs` | `../../labspec/testdata/labs` | Path changes because labspec moved up. |
| `cli/internal/labspec/spec_test.go` `TestEmbeddedLabs`, `TestM9OptsOutOfTelemetry`, `TestEmbeddedLabsHaveTeacherNotes` | RDMA `cli/cmd/mira/labs_test.go` | Use public `labspec` on `labs.FS`. |
| `cli/.golangci.yml` | CORE `.golangci.yml` (copy; rdma keeps its own) | |
| `.markdownlint-cli2.yaml` ignore `cli/internal/mcp/teacher/**` | CORE `internal/mcp/teacher/**` | Removed from rdma. |
| `vm/colima/`, `labs/`, `gui/`, `swd/`, `rp/`, `traffic/`, `images/`, `validation/`, `cli/cmd/mira-ibfab/`, `cli/internal/ibfab/` | stay RDMA | Decision 6. |

---

## Task 0: Preflight and baselines (both repos, no commits)

**Files:** none committed. Scratch dir `$S=/private/tmp/claude-501/c0` (create it; delete it in Task 16).

**Interfaces:**

- Produces: `BASE` sha; `$S/base/cli/bin/mira-{darwin-arm64,linux-arm64,linux-amd64}` (BASE binaries, built with `VERSION=c0-diff`); `$S/base-golist.txt`; branches `c0-extract` in both repos.

- [ ] **Step 1: Preflight.** Run `colima list`. Expect profiles `default`, `mira` and `mira-amd64`. Run `docker context ls`. Expect `colima`, `colima-mira` and `colima-mira-amd64`. Run `gh auth status`. It must be logged in with push rights to both repos. Check `git -C RDMA status --porcelain` and `git -C CORE status --porcelain` are empty. If anything is missing, report it in one message and stop.
- [ ] **Step 2: Branches.** `git -C RDMA fetch origin && git -C RDMA switch -c c0-extract origin/main`. Do the same for CORE. Record `BASE=$(git -C RDMA rev-parse origin/main)`.
- [ ] **Step 3: BASE binary.** `mkdir -p $S/base && git -C RDMA archive $BASE | tar -x -C $S/base`, then `make -C $S/base DOCKER="docker --context colima" VERSION=c0-diff go-build`. Expected: 3 binaries in `$S/base/cli/bin/`. Running it with `--help` prints `Tools for the clab-mira-rdma RDMA labs`.
- [ ] **Step 4: Dependency baseline.** `docker --context colima run --rm -v mira-go:/go -e GOPATH=/go -e GOCACHE=/go/cache -v $S/base:/w -w /w/cli golang:1.26.11 go list -m all | grep -v mirastacklabs-ai > $S/base-golist.txt`. Expected: non-empty, and it includes `github.com/spf13/cobra v1.10.2`.

## Task 1: Core scaffold and conventions (CORE, `c0-extract`)

**Files:**

- Create: `Makefile`, `.golangci.yml` (copied from RDMA `cli/.golangci.yml`, plus an SPDX comment), `.editorconfig` (RDMA copy minus the Rust rule), `.markdownlint-cli2.yaml`, `.github/workflows/ci.yml`, `.github/dependabot.yml`, `.github/PULL_REQUEST_TEMPLATE.md`, `CONTRIBUTING.md` (DCO section copied from RDMA), `SECURITY.md`, `CODE_OF_CONDUCT.md` (RDMA copies, with the repo name replaced)
- Modify: `.gitignore` (add `bin/`, `dist/`, `*.test`, `.superpowers/`)

**Interfaces:**

- Produces: make targets `help lint lint-md lint-sh lint-actions go-test go-lint go-vet-darwin go-build spdx-check`. Variables `DOCKER`, `GO_VERSION=1.26.11`, `GO_IMAGE`, `GOLANGCI_IMAGE`, `MDLINT_IMAGE`, `SHELLCHECK_IMAGE` and `ACTIONLINT_IMAGE` take the exact pins from RDMA's Makefile. `GO_RUN = $(DOCKER) run --rm --user $(UID_GID) -e HOME=/tmp -e GOPATH=/go -e GOCACHE=/go/cache -v mira-go:/go -v "$(CURDIR)":/w -w /w`. `go-build` builds `./cmd/mira`, `./cmd/mira-host-exporter` and `./cmd/mira-mcp-it` for `linux/amd64 linux/arm64 darwin/arm64` into `bin/<name>-<os>-<arch>`. `spdx-check` fails if any `*.go *.sh *.js *.css *.html Makefile` outside `testdata/` and `.git/` lacks `SPDX-License-Identifier` (it runs `find | xargs grep -L` in `$(GO_IMAGE)`).
- `ci.yml` copies RDMA's `markdown` and `go` jobs with the same action SHAs and `persist-credentials: false`. The go job runs `make go-test go-lint go-vet-darwin go-build spdx-check` and has no `cli/go.mod` guard.

- [ ] **Step 1: Failing check.** Run `make DOCKER="docker --context colima" spdx-check lint-md lint-actions`. Expected: FAIL, `No rule to make target`.
- [ ] **Step 2: Write the files listed above.**
- [ ] **Step 3: Run it.** `make DOCKER="docker --context colima" spdx-check lint-md lint-actions`. Expected: exit 0 and no findings. Go targets are exercised from Task 2 on.
- [ ] **Step 4: Commit.** `git add Makefile .golangci.yml .editorconfig .markdownlint-cli2.yaml .github/workflows/ci.yml .github/dependabot.yml .github/PULL_REQUEST_TEMPLATE.md CONTRIBUTING.md SECURITY.md CODE_OF_CONDUCT.md .gitignore` then commit `build: core scaffold (Makefile, lint, CI, DCO) from clab-mira-rdma conventions`.

## Task 2: Move the internal packages (CORE, `c0-extract`)

**Files:**

- Create: `go.mod`, `go.sum`, `internal/{lab,course,panel,mcp,runner,probe,doctor,telemetry,topodash,hostexporter}/**` and `labspec/**`, all from `BASE` per the move map.

**Interfaces:**

- Consumes: `BASE` (Task 0).
- Produces: import paths `github.com/mirastacklabs-ai/mira-lab-core/internal/<pkg>` and `github.com/mirastacklabs-ai/mira-lab-core/labspec`. `go.mod` has `module github.com/mirastacklabs-ai/mira-lab-core`, `go 1.26.11`, and require versions equal to RDMA `cli/go.mod` at BASE minus the two `clab-mira-rdma/*` modules and their `replace` lines.

- [ ] **Step 1: Copy bytes.** `git -C RDMA archive $BASE cli/internal | tar -x -C $S/mv`. Then move `$S/mv/cli/internal/labspec` to `CORE/labspec` and the other nine packages (all except `ibfab`) to `CORE/internal/`.
- [ ] **Step 2: Run to see it fail.** `make DOCKER="docker --context colima" go-test`. Expected: FAIL, `cannot find module providing package github.com/mirastacklabs-ai/clab-mira-rdma/...` (before go.mod exists, `go.mod file not found`).
- [ ] **Step 3: Rewrite import paths.** Write `go.mod`. Rewrite `github.com/mirastacklabs-ai/clab-mira-rdma/cli/internal/labspec` to `github.com/mirastacklabs-ai/mira-lab-core/labspec` and `github.com/mirastacklabs-ai/clab-mira-rdma/cli/internal/` to `github.com/mirastacklabs-ai/mira-lab-core/internal/` (sed on `*.go`). In `labspec/spec_test.go`, delete `TestEmbeddedLabs`, `TestM9OptsOutOfTelemetry`, `TestEmbeddedLabsHaveTeacherNotes` and the `labs` import (they move to rdma in Task 9). Change `internal/lab/lab_test.go` to `os.DirFS("../../labspec/testdata/labs")`. Run `go mod tidy` in `$(GO_IMAGE)` through `GO_RUN`.
- [ ] **Step 4: Run.** `make DOCKER="docker --context colima" go-test`. Expected: everything passes except `internal/topodash` `TestGolden`/`TestFallbackLayout`/… and `internal/telemetry` `TestGolden`/portspeed tests, which fail with `../../../labs/...: no such file or directory`. Task 3 fixes those. Also check `diff <(grep -v mirastacklabs-ai <(GO_RUN go list -m all)) $S/base-golist.txt` is empty.
- [ ] **Step 5: Commit.** Check that `git status --porcelain` lists only `go.mod`, `go.sum`, `labspec/` and `internal/`, then `git add go.mod go.sum labspec internal` (named paths, all new). Commit `move: lab engine packages from clab-mira-rdma@<BASE> (imports rewritten only)`.

## Task 3: Snapshot fixtures and prove byte-identity (CORE, `c0-extract`)

**Files:**

- Create: `internal/topodash/testdata/labs/<id>/{<id>.clab.yml,<id>.clab.yml.annotations.json}` for `m0-rdma-basics m1-lossy-roce m2-traffic-classes m3-pfc-lossless m4-pfc-failure-modes m5-ecn-dcqcn m6-ai-fabric-design m7-ai-traffic m8-iwarp-vs-roce m10-troubleshooting`; `internal/telemetry/testdata/labs/{m3-pfc-lossless,m5-ecn-dcqcn}/<id>.clab.yml`; `internal/telemetry/testdata/fabric.json`; `testdata-SOURCE.txt` (one line: `fixtures copied from clab-mira-rdma@<BASE>`); `tools/golden-check.sh`
- Modify: `internal/topodash/topodash_test.go`, `internal/telemetry/telemetry_test.go` (`labsDir = "testdata/labs"`), `internal/telemetry/portspeed_test.go` (paths `testdata/fabric.json`, `testdata/labs/m3-pfc-lossless/m3-pfc-lossless.clab.yml`)

**Interfaces:**

- Produces: `tools/golden-check.sh <rdma-dir> <base-sha>`, run on the host with git, cmp and find only. For every file under `cli/internal/*/testdata/` at BASE (except `ibfab`), it maps the path by the move map and `cmp`s it with core. It also `cmp`s every fixture under `*/testdata/labs/` and `internal/telemetry/testdata/fabric.json` with its `labs/…` or `gui/grafana/dashboards/…` source at BASE. It prints `OK golden-check: <n> files identical` or `FAIL golden-check: <path>`, with exit code 1 on failure.

- [ ] **Step 1: Write `tools/golden-check.sh`** (SPDX header, `set -euo pipefail`).
- [ ] **Step 2: Run to see it fail.** `tools/golden-check.sh RDMA $BASE`. Expected: `FAIL golden-check: internal/topodash/testdata/labs/m0-rdma-basics/m0-rdma-basics.clab.yml` (missing).
- [ ] **Step 3: Copy the fixtures** with `git -C RDMA archive $BASE labs/<id>/<file> gui/grafana/dashboards/fabric.json | tar -x` into `$S`, move them into place, and edit the three test path constants.
- [ ] **Step 4: Run.** `tools/golden-check.sh RDMA $BASE`. Expected: `OK golden-check: N files identical`, where N covers every BASE testdata file outside `ibfab` plus the 23 fixtures. Then `make DOCKER="docker --context colima" go-test lint-sh`. Expected: all packages `ok`.
- [ ] **Step 5: Commit.** `git add internal/topodash/testdata/labs internal/telemetry/testdata/labs internal/telemetry/testdata/fabric.json internal/topodash/topodash_test.go internal/telemetry/telemetry_test.go internal/telemetry/portspeed_test.go testdata-SOURCE.txt tools/golden-check.sh` then commit `test: snapshot rdma topology fixtures; golden-check proves byte-identity`.

## Task 4: `labspec` stands alone as a public package (CORE, `c0-extract`)

**Files:**

- Modify: `labspec/spec.go` (package doc only: "Package labspec is the lab.yaml format shared by every Mira course"), `labspec/spec_test.go`

**Interfaces:**

- Produces: the public API exactly as at BASE (`Lab`, `Task`, `Check`, `Load(fs.FS) ([]*Lab, error)`, `Find`, `ValidateCourse`, `TeacherFile`, `(*Lab).TelemetryEnabled`, and so on). No new exported names.

- [ ] **Step 1: Write the failing test** `TestLoadEmptyFS` in `labspec/spec_test.go`: `ls, err := Load(fstest.MapFS{})` → `err == nil && len(ls) == 0`. (Task 5 relies on nil `Course.Labs` acting as empty.)
- [ ] **Step 2: Run** `make … go-test`. Expected: PASS if BASE already handles an empty FS; otherwise FAIL with the error text. If it FAILs, **don't change `Load`**: record that, and have Task 5 map nil to an FS holding only an empty dir. Report the result in the commit message.
- [ ] **Step 3: Check that no internal type leaks into the public API:** `GO_RUN go doc -all ./labspec | grep -c 'internal/'` → `0`.
- [ ] **Step 4: Commit** `labspec/spec.go labspec/spec_test.go`: `labspec: public lab-format package (doc + empty-FS test)`.

## Task 5: `app`, the mira command tree as a library (CORE, `c0-extract`)

**Files:**

- Create: `app/app.go` (from `main.go`: `Course`, `Build`, `Options`, `Run`, `Main`, `newRoot`, `newDoctor`, `newVersion`, `exitError`, `isTTY`), `app/engine.go`, `app/lab.go`, `app/course.go`, `app/mcp.go`, `app/gendocs.go` (from BASE `cli/cmd/mira/`); `app/app_test.go`, `app/course_test.go`, `app/gendocs_test.go` (from the BASE `_test.go` files)

**Interfaces:**

- Consumes: `labspec.Load`, `internal/{lab,course,mcp,panel,runner,probe,doctor}` (Task 2).
- Produces: the public API under "Decisions → Public API", exactly as written there. `newEngine(o, out, ctx, color)` uses `o.Course.Labs` (nil → empty), `o.Course.Dashboards` (passed to `lab.TelemetryConfig.Dashboards`; nil stays nil), and `o.Build.Version` (where BASE used the `version` global in `runner.*Image(version, …)` and `mcp.NewServer(b, version)`). `newVersion` prints `Build` with defaults `dev`/`none`/`unknown`. Every user-visible string is copied verbatim.

- [ ] **Step 1: Write the failing tests** in `app/app_test.go`. Keep BASE's tests (`TestDoctorExitCodes`, `TestVersion`, `TestMCPCommandServesInitialize`, and the course and gendocs tests), switched to `newRoot(Options{Course: Course{Labs: os.DirFS("../labspec/testdata/labs")}}, stubProbe{…}, out, false)`, and add:
  - `TestRunVersionUsesBuild`: `Run(Options{Build: Build{"v9.9.9","abc","2026-12-25"}}, []string{"version"}, nil, &out, &errb)` → `0`, and out begins `"v9.9.9\ncommit: abc\ndate: 2026-12-25\ngo: "`.
  - `TestRunVersionDefaults`: zero `Build` → out begins `"dev\ncommit: none\ndate: unknown\n"`.
  - `TestEngineImagesUseBuildVersion`: `e, _ := newEngine(Options{Build: Build{Version: "v1.2.3"}}, io.Discard, "", false)` → `e.Exec.(*runner.Docker).HostImage == runner.HostImage("v1.2.3", os.Getenv)`, and the same for `SwitchImage` and `IbsimImage` (`t.Setenv("MIRA_HOME", t.TempDir())`, and clear `MIRA_HOST_IMAGE`/`MIRA_SWITCH_IMAGE`/`MIRA_IBSIM_IMAGE`).
  - `TestEngineDashboardsWired`: `Dashboards: fstest.MapFS{"fabric.json": …}` → `e.Telemetry.Dashboards` contains `fabric.json`.
  - `TestRunNilLabs`: `Run(Options{}, []string{"lab","list"}, …)` → `0`, stderr empty.
  - `TestRunErrorExitCode`: `Run(Options{}, []string{"nosuch"}, …)` → `2`, and stderr starts with `"mira: "`.
  - `TestRunTTYOnlyForCharDevice`: `isTTY` is false for a `*os.File` from `os.CreateTemp`. `Run` with a `*bytes.Buffer` stdout never colours, checked with `doctor` output containing no `\x1b[`.
- [ ] **Step 2: Run** `make … go-test`. Expected: FAIL, `undefined: Options` / `undefined: Run`.
- [ ] **Step 3: Implement** by copying BASE `cli/cmd/mira/*.go` into `app/` as `package app`. Thread `Options` through `newRoot`, `newLab`, `newCourse`, `newMCP` and `newEngine` in place of the `labs.FS`/`gui`/`version` globals, and add `Run`/`Main`. `Run` sets `root.SetArgs(args)`, `SetIn(stdin)`, `SetOut(stdout)` (already done in `newRoot`) and `SetErr(stderr)`. Its error handling matches BASE `main()` byte for byte.
- [ ] **Step 4: Run** `make … go-test go-lint go-vet-darwin`. Expected: all `ok`, 0 lint issues.
- [ ] **Step 5: Commit** `app/*.go`: `app: mira command tree as a library (Run/Main with Course and Build)`.

## Task 6: Core binaries (CORE, `c0-extract`)

**Files:**

- Create: `cmd/mira/main.go` (`app.Main(app.Options{Build: app.Build{version, commit, date}})` with ldflags vars as in BASE); `cmd/mira-host-exporter/main.go`, `cmd/mira-mcp-it/main.go` (BASE copies, imports rewritten)

**Interfaces:**

- Produces: package paths `github.com/mirastacklabs-ai/mira-lab-core/cmd/mira-host-exporter` and `…/cmd/mira-mcp-it`, which rdma consumes in Tasks 8 and 10.

- [ ] **Step 1: Run to see it fail.** `make DOCKER="docker --context colima" go-build`. Expected: FAIL, `directory not found` / `no Go files` for `./cmd/mira`.
- [ ] **Step 2: Write the three mains.**
- [ ] **Step 3: Run** `make … go-build go-vet-darwin`. Expected: 9 files in `bin/` (`mira-*`, `mira-host-exporter-*`, `mira-mcp-it-*` × 3 targets). `bin/mira-darwin-arm64 lab list` exits 0. Then `rm -rf bin`.
- [ ] **Step 4: Commit** `cmd/mira/main.go cmd/mira-host-exporter/main.go cmd/mira-mcp-it/main.go`: `cmd: mira (no embedded course), mira-host-exporter, mira-mcp-it`.

## Task 7: Core docs and core gate (CORE, `c0-extract`)

**Files:**

- Create: `README.md` (what core is, the two public packages, how a course wires `app.Main`, dev commands, status "C0: extracted from clab-mira-rdma@BASE, v0.1.0"; a table "RDMA defaults still in core → owning milestone": teacher + guard allowlist → C2/F4; topodash, telemetry swd scrape, host exporter rdma counters → C2/F5; runner image names, doctor rxe/siw checks, "RDMA" command strings, lab-id aliases, progress keys → C1/F2–F3; panel branding → C3/F7; `vm/colima` → C2/F4); `CLAUDE.md` (under 60 lines: golden rules from RDMA CLAUDE.md, containers only, `make help`, public-API rule "only `app` and `labspec` are public; course repos import nothing else", never regenerate goldens in a move, links to concept.md and docs/plans/)
- Modify: `.markdownlint-cli2.yaml` (ignore `internal/mcp/teacher/**`, `.superpowers/**`, `.claude/**`)

- [ ] **Step 1: Run** `make … lint-md`. Expected: FAIL on the teacher prompt files until the ignore is added.
- [ ] **Step 2: Write the docs and the ignore.**
- [ ] **Step 3: Full core gate.** `make DOCKER="docker --context colima" lint lint-actions spdx-check go-test go-lint go-vet-darwin go-build && tools/golden-check.sh RDMA $BASE && rm -rf bin`. Expected: every target exits 0, then `OK golden-check`.
- [ ] **Step 4: Commit** `README.md CLAUDE.md .markdownlint-cli2.yaml`: `docs: core README, CLAUDE.md, RDMA-defaults ledger`.

## Task 8: rdma dev wiring against local core (RDMA, `c0-extract`)

**Files:**

- Modify: `Makefile`, `.gitignore` (add `/.core/`), `cli/go.mod`
- Create: `cli/cmd/mira/gomod_test.go`

**Interfaces:**

- Produces: `CORE_DIR ?=` (empty = pinned module). `CORE_MOUNT = $(if $(CORE_DIR),-v "$(abspath $(CORE_DIR))":/core:ro -e GOWORK=/w/.core/go.work)` is appended to `GO_RUN` and to the `go-lint` docker run. Target `.core/go.work`, a prerequisite of `_need-cli` when `CORE_DIR` is set, writes:

  ```text
  go 1.26.11

  use (
      ../cli
      ../gui
      ../labs
      /core
  )
  ```

  `release-snapshot` and `third-party-notices` fail fast with `unset CORE_DIR: releases build the pinned core` when `CORE_DIR` is set. `cli/go.mod` gets `require github.com/mirastacklabs-ai/mira-lab-core v0.1.0` and `tool ( github.com/mirastacklabs-ai/mira-lab-core/cmd/mira-host-exporter github.com/mirastacklabs-ai/mira-lab-core/cmd/mira-mcp-it )`.

From this task until Task 14 Step 1, every rdma Go target needs `CORE_DIR=../mira-lab-core`: v0.1.0 doesn't exist yet.

- [ ] **Step 1: Write the failing test** `TestNoCoreReplace` in `cli/cmd/mira/gomod_test.go`. It reads `../../go.mod` and asserts: no line matching `^replace\s+github.com/mirastacklabs-ai/mira-lab-core`; a `require` of `github.com/mirastacklabs-ai/mira-lab-core v0.1.0`; and `tool` entries for both core cmds.
- [ ] **Step 2: Run** `make DOCKER="docker --context colima" CORE_DIR=../mira-lab-core go-test`. Expected: FAIL `TestNoCoreReplace: no require of mira-lab-core v0.1.0`.
- [ ] **Step 3: Implement** the Makefile, `.gitignore` and `go.mod` edits. Don't run `go mod tidy` yet: v0.1.0 doesn't exist, and the workspace resolves it.
- [ ] **Step 4: Run** `make … CORE_DIR=../mira-lab-core go-test`. Expected: `TestNoCoreReplace` PASS, and the rest unchanged (it still uses rdma's own `cli/internal`). Then `make -n release-snapshot CORE_DIR=x` prints the fail-fast message.
- [ ] **Step 5: Commit** `Makefile .gitignore cli/go.mod cli/cmd/mira/gomod_test.go`: `build: consume mira-lab-core v0.1.0; CORE_DIR workspace for local core`.

## Task 9: rdma thin wrapper; delete the moved code (RDMA, `c0-extract`)

**Files:**

- Modify: `cli/cmd/mira/main.go` (wrapper per "Decisions → rdma wrapper"), `cli/cmd/mira/dashboards.go` (unchanged body; keep)
- Delete: `cli/internal/{lab,course,panel,mcp,runner,probe,doctor,telemetry,topodash,hostexporter,labspec}/`, `cli/cmd/mira/{course,lab,mcp,engine,gendocs}.go`, `cli/cmd/mira/{main,course,gendocs}_test.go`, `cli/cmd/mira-host-exporter/`, `cli/cmd/mira-mcp-it/` (`git rm -r` by path)
- Create: `cli/cmd/mira/labs_test.go`, `cli/cmd/mira/cli_test.go`, `cli/cmd/mira/testdata/cli/{root,lab,course}.help.golden`

**Interfaces:**

- Consumes: `app.Main`, `app.Run`, `app.Options`, `app.Course`, `app.Build`, `labspec.Load`, `labspec.Find`, `labspec.TeacherFile` (core Tasks 4–5).

- [ ] **Step 1: Capture goldens from the BASE linux binary**, so they match where `go test` runs: `docker --context colima run --rm -e NO_COLOR=1 -e HOME=/tmp -e MIRA_HOME=/tmp/m -v $S/base/cli/bin:/b:ro golang:1.26.11 /b/mira-linux-arm64 --help > cli/cmd/mira/testdata/cli/root.help.golden`, and the same for `lab --help` and `course --help`. All three must be non-empty.
- [ ] **Step 2: Write the failing tests.**
  - `labs_test.go`: `TestEmbeddedLabs`, `TestM9OptsOutOfTelemetry`, `TestEmbeddedLabsHaveTeacherNotes`, with the same assertions as BASE but on `labspec.Load(labs.FS)`. Add `TestWrapperLabs`: exactly the 11 ids `m0-rdma-basics … m10-troubleshooting` load.
  - `cli_test.go`: `TestWrapperDashboards`: `dashboards()` has `fabric.json`, `lossless-health.json`, `congestion-control.json`, `per-flow.json`. `TestCLIGolden` is a table over `{"--help"}`, `{"lab","--help"}`, `{"course","--help"}`: `app.Run(opts(), args, nil, &out, &errb) == 0`, and `out` equals the golden file byte for byte (`t.Setenv("MIRA_HOME", t.TempDir())`, `t.Setenv("NO_COLOR","1")`).
- [ ] **Step 3: Run** `make … CORE_DIR=../mira-lab-core go-test`. Expected: FAIL to compile, `undefined: app` (the wrapper isn't written yet).
- [ ] **Step 4: Implement** the wrapper, then `git rm -r` the moved paths.
- [ ] **Step 5: Run** `make DOCKER="docker --context colima" CORE_DIR=../mira-lab-core go-test go-lint go-vet-darwin go-build`. Expected: all `ok` (cli and gui), 0 lint issues, 3 `cli/bin/mira-*`. Check `GO_RUN go list -deps ./cmd/mira | grep -c 'clab-mira-rdma/cli/internal'` → `0`.
- [ ] **Step 6: Commit** the wrapper, the new tests and goldens, and the deletions: `cli: thin mira wrapper over mira-lab-core app; engine code moved to core`.

## Task 10: rdma build plumbing for helper binaries, notices and images (RDMA, `c0-extract`)

**Files:**

- Modify: `Makefile` (`host-exporter-dist` and `mira-mcp-it-bin` build `github.com/mirastacklabs-ai/mira-lab-core/cmd/<name>` instead of `./cmd/<name>`; `third-party-notices` adds `--ignore github.com/mirastacklabs-ai/mira-lab-core` and reads fonts from `"$$(go list -m -f '{{.Dir}}' github.com/mirastacklabs-ai/mira-lab-core)/internal/panel/static/fonts/OFL-*.txt"`), `images/mira-host/Dockerfile` (exporter-build `RUN … go build … -o /out/mira-host-exporter github.com/mirastacklabs-ai/mira-lab-core/cmd/mira-host-exporter`, comment updated), `images/mira-ibsim/Dockerfile` (comment only), `.github/workflows/image.yml` (add `cli/go.mod` and `cli/go.sum` to both `paths` lists), `.markdownlint-cli2.yaml` (drop the `cli/internal/mcp/teacher/**` ignore), `gui/dashboards_test.go` (comment path → `mira-lab-core internal/hostexporter`)
- Create: `validation/core/cli-diff.sh`

**Interfaces:**

- Produces: `validation/core/cli-diff.sh <old-mira> <new-mira>`. For each command in `--help`, `version`, `doctor --help`, `lab --help`, `lab list`, `lab start --help`, `lab solution --help`, `course`, `course --help`, `course export`, `mcp --help`, it runs both binaries with a fresh `MIRA_HOME` and `HOME` (`mktemp -d`) and `NO_COLOR=1`, captures stdout, stderr and the exit code, and `diff -u`s them. It prints `OK cli-diff: 11 commands identical` or `FAIL cli-diff: <cmd>` plus the diff (exit 1), and removes its temp dirs on exit.

- [ ] **Step 1: Write `cli-diff.sh`** (SPDX, `set -euo pipefail`, `trap` cleanup).
- [ ] **Step 2: Run to see it fail** on a deliberately different pair: `validation/core/cli-diff.sh $S/base/cli/bin/mira-darwin-arm64 /usr/bin/true`. Expected: `FAIL cli-diff: --help`.
- [ ] **Step 3: Make the Makefile, Dockerfile, workflow and lint edits.**
- [ ] **Step 4: Run** `make DOCKER="docker --context colima" CORE_DIR=../mira-lab-core lint-sh lint-docker lint-actions lint-md host-exporter-dist mira-mcp-it-bin`. Expected: exit 0, plus `images/mira-host/rp-dist/{arm64,amd64}/mira-host-exporter` and `cli/bin/mira-mcp-it-darwin-arm64`. Notices are checked in Task 14 (pinned core only).
- [ ] **Step 5: Commit** the files listed: `build: helper binaries, notices and mira-host image from mira-lab-core; cli-diff check`.

## Task 11: rdma docs (RDMA, `c0-extract`)

**Files:**

- Modify: `CLAUDE.md` (Layout: "`cli/` thin `mira` wrapper + `mira-ibfab`; engine in mira-lab-core (D86)"; status line), `docs/plan.md` (§7 tree `cli/` line; §14 add **D86**: "C0 (2026-12-25): the CLI engine, `mira-host-exporter` and `mira-mcp-it` live in `github.com/mirastacklabs-ai/mira-lab-core` (v0.1.0); this repo keeps a thin `cli/cmd/mira` that embeds `labs/` and `gui/` dashboards, plus `mira-ibfab`; `vm/colima` stays here until core C2/F4; no behaviour change"), `docs/handoff.md` (C0 row), `docs/compatibility.md` (pins: `cli/internal/runner` → mira-lab-core `internal/runner`), `CHANGELOG.md` (Unreleased → Changed: "The `mira` engine now comes from mira-lab-core v0.1.0. No behaviour change."), `CONTRIBUTING.md` (one line: engine changes go to mira-lab-core; local dev uses `CORE_DIR=../mira-lab-core`)

- [ ] **Step 1: Make the edits.** Historical specs under `docs/specs/` stay as written.
- [ ] **Step 2: Run** `make DOCKER="docker --context colima" lint-md docs-build`. Expected: exit 0 (strict).
- [ ] **Step 3: Commit** the six files: `docs: C0, engine moved to mira-lab-core (D86)`.

## Task 12: Pre-merge proof with local core (RDMA, `c0-extract`; orchestrator watches)

- [ ] **Step 1: Unit and CLI checks.** `make DOCKER="docker --context colima" CORE_DIR=../mira-lab-core VERSION=c0-diff go-test go-lint go-vet-darwin mira-host-bin`, then `validation/core/cli-diff.sh $S/base/cli/bin/mira-darwin-arm64 cli/bin/mira-darwin-arm64`. Expected: `OK cli-diff: 11 commands identical`.
- [ ] **Step 2: Docs reference.** `make DOCKER="docker --context colima" CORE_DIR=../mira-lab-core docs-ref && git diff --exit-code docs/reference/cli.md`. Expected: exit 0.
- [ ] **Step 3: arm64 lab gate.** `make DOCKER="docker --context colima" CORE_DIR=../mira-lab-core SMOKE_ARCHES=aarch64 smoke-all > .smoke/c0-pre.log 2>&1` in the background, with **one** waiter on `.smoke/c0-pre.log` (template in Global Constraints). Check on it every 5 minutes. Expected summary: every `aarch64 …: PASS` line (smoke, swd-it, rp-it, obs-it, traffic-it, mcp-it, labs).
- [ ] **Step 4: Tear down and check.** `docker --context colima-mira ps -a` shows no `clab-` containers. Remove any leftovers with `containerlab destroy --cleanup` through the lab VM. `pgrep -f smoke-all` is empty.
- [ ] **Step 5: Report** the gate summary to the orchestrator. On any FAIL, fix it in core (Tasks 2–6) or rdma, then rerun from Step 1. If the same bug fails twice under Sonnet, escalate to Opus.

## Task 13: Core PR, merge, tag v0.1.0 (CORE; orchestrator, outward-facing)

- [ ] **Step 1: Confirm, then push.** After orchestrator confirmation: `git -C CORE push -u origin c0-extract`.
- [ ] **Step 2: Open the PR.** `gh pr create --repo mirastacklabs-ai/mira-lab-core --base main --head c0-extract --title "C0: mira-lab-core as a standalone copy of clab-mira-rdma@5a4552a"`. Body: summary; public API (`app`, `labspec`); decisions 1–7; evidence (golden-check OK line, `OK cli-diff: 11 commands identical`, go-test/lint, CI); the RDMA-defaults ledger link. Last line: `🤖 Generated with [Claude Code](https://claude.com/claude-code)`. Expected: `ci` green on both runners.
- [ ] **Step 3: The user merges.** Wait for the user's merge. Don't merge yourself.
- [ ] **Step 4: Confirm, then tag.** After orchestrator confirmation: `git -C CORE switch main && git -C CORE pull --ff-only && git -C CORE tag -a v0.1.0 -m "mira-lab-core v0.1.0 (C0)" && git -C CORE push origin v0.1.0`.
- [ ] **Step 5: Verify the module is fetchable.** `docker --context colima run --rm golang:1.26.11 go list -m github.com/mirastacklabs-ai/mira-lab-core@v0.1.0`. Expected: `github.com/mirastacklabs-ai/mira-lab-core v0.1.0`.

## Task 14: rdma on the pinned core v0.1.0, final gate (RDMA, `c0-extract`; orchestrator watches)

- [ ] **Step 1: Pin.** `rm -rf .core`, and leave `CORE_DIR` unset from here on. `GO_RUN golang:1.26.11 go mod tidy` (through `docker --context colima run … -w /w/cli`). Expected: `cli/go.sum` gains `mira-lab-core v0.1.0` lines, and `cli/go.mod` still requires `v0.1.0` with both `tool` lines.
- [ ] **Step 2: Module equals the tested tree.** `GO_RUN go mod download -json github.com/mirastacklabs-ai/mira-lab-core@v0.1.0` gives `Dir`. Run `diff -r` of that dir (inside the container) against a `git archive` of core `c0-extract`'s last commit. Expected: no output.
- [ ] **Step 3: Unit, deps, notices, docs.** `make DOCKER="docker --context colima" go-test go-lint go-vet-darwin go-build third-party-notices docs-ref && git diff --exit-code THIRD_PARTY_NOTICES docs/reference/cli.md`. Then `diff <(GO_RUN go list -m all | grep -v mirastacklabs-ai) $S/base-golist.txt`. Expected: all exit 0, no diff.
- [ ] **Step 4: Release dry run.** `make DOCKER="docker --context colima" release-snapshot`. Expected: 3 archives plus 3 SBOMs in `dist/`. Run `tar -xzf dist/mira_*_darwin_arm64.tar.gz -O mira > $S/mira-snap && chmod +x $S/mira-snap && $S/mira-snap version | head -1`: the first line is the snapshot version, not `dev`. Then `rm -rf dist`.
- [ ] **Step 5: Image build stage.** `docker --context colima build -f images/mira-host/Dockerfile --target exporter-build .`. Expected: success, which proves the `BIN=build` path fetches core from the proxy.
- [ ] **Step 6: CLI diff.** `make DOCKER="docker --context colima" VERSION=c0-diff mira-host-bin && validation/core/cli-diff.sh $S/base/cli/bin/mira-darwin-arm64 cli/bin/mira-darwin-arm64`. Expected: `OK cli-diff: 11 commands identical`.
- [ ] **Step 7: Commit the pin.** `git add cli/go.mod cli/go.sum` and commit `build: pin mira-lab-core v0.1.0`. `THIRD_PARTY_NOTICES` and `docs/reference/cli.md` have no diff (Step 3), so they aren't staged.
- [ ] **Step 8: Full lab gate, both arches.** `make DOCKER="docker --context colima" smoke-all > .smoke/c0-final.log 2>&1` in the background with **one** waiter on that log. The orchestrator checks it every 5 minutes. Expected: every `aarch64 …` and `x86_64 …` line `PASS`.
- [ ] **Step 9: Tear down and check.** No `clab-` containers on either lab VM context. No `smoke-all` or waiter processes. `git status` clean (`.smoke/` is gitignored).

## Task 15: rdma PR (RDMA; orchestrator, outward-facing)

- [ ] **Step 1: Confirm, then push.** After orchestrator confirmation: `git -C RDMA push -u origin c0-extract`. Task 14 Step 8 just ran the gate on this exact HEAD with a clean tree, so push with `--no-verify` (the documented bypass in `.githooks/pre-push`) to avoid a second multi-hour run. If HEAD changed after the gate, push without `--no-verify` and let the hook rerun it.
- [ ] **Step 2: Open the PR.** `gh pr create --repo mirastacklabs-ai/clab-mira-rdma --base main --head c0-extract --title "C0: consume mira-lab-core v0.1.0 (no behaviour change)"`. Body: what moved (link core PR and tag), the wrapper, D86, evidence (the `cli-diff` OK line, no diff in docs-ref/notices/deps, the release-snapshot result, the full `smoke-all` summary for both arches), and "no tag or release in this PR". Last line: `🤖 Generated with [Claude Code](https://claude.com/claude-code)`. Expected: `ci` green.
- [ ] **Step 3: The user merges.** No rdma tag is cut.

## Task 16: Clean workspace (CORE; orchestrator)

- [ ] **Step 1: Branches.** After the merge: `git -C CORE switch main && git -C CORE pull --ff-only && git -C CORE branch -d c0-extract`. `git -C CORE worktree list` shows only the main checkout. `git -C CORE status --porcelain` is empty.
- [ ] **Step 2: Leftovers.** `rm -rf CORE/.superpowers/c0-scratch CORE/.superpowers/rdma-base CORE/bin`. Then remove the scratch dirs left inside the colima VM (not `/private/tmp` on the host) through a throwaway container: `docker --context colima run --rm -v /private/tmp/claude-501:/t golang:1.26.11 rm -rf /t/c0`.
- [ ] **Step 3: Docker.** `docker context use colima`. `docker --context colima ps` shows no containers this work started. `pgrep -fl 'until grep'` is empty.
