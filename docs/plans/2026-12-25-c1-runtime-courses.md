# C1: Runtime Courses Implementation Plan

<!-- markdownlint-disable MD038 -- prompt strings in code spans end with a space on purpose -->

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One `mira` binary runs any number of courses side by side. Courses are installed at runtime (`mira course add`), every lab has a namespaced id (`compute/m1`), and each course keeps its own progress and curriculum map under core's own home. clab-mira-rdma's `~/.mira` is never read or written. Core releases its own `mira` binary, so a course repo can hold content only.

**Architecture:** A new `internal/catalog` package knows the home layout, the installed courses plus the optional embedded one, the current course, lab-name resolution, and install/remove. `app` resolves a course first, then builds a `lab.Engine` for that course alone: its labs, its `progress.json`, and the shared global `state.json` (one active lab per docker context, now tagged with its course). `labspec` gains the C1 subset of `course.yaml` and the `course:` lab field. `runner` stops defaulting to rdma's image repos and passes only the images a course declares. Panel and MCP stay single-curriculum: each binds to one course when it starts (C3 adds switching).

**Tech Stack:** Go 1.26 (builds pinned to 1.26.11), cobra, MCP go-sdk, archive/tar + compress/gzip + `os.Root` (standard library, no new modules), goreleaser v2.20.5, golangci-lint v2.15.0, Docker on Colima, Containerlab on the `colima-mira` lab VM (arm64 smoke only).

**Spec:** [../../concept.md](../../concept.md) (§3 F1–F3, §4, §5, §7 C1, §8). C0 plan and format: [2026-12-25-c0-extract-core.md](2026-12-25-c0-extract-core.md). First real course: `/Users/aarvee/repos/github/public/clab-mira-compute/concept.md` (K0 needs `mira course add compute` and an m1 smoke). Below, `CORE` = `/Users/aarvee/repos/github/public/mira-lab-core`, `RDMA` = `/Users/aarvee/repos/github/public/clab-mira-rdma` (read-only reference, never changed).

## Global Constraints

- **Containers only. Install nothing on the host.** Every build, test and lint runs through `make DOCKER="docker --context colima" <target>`. Host tools you may use: git, gh, make, shasum, cmp, diff, tar, colima, the docker CLI, and the `bin/mira-*` binaries this plan builds.
- **Never modify the Colima `default` profile.** Use it only for builds and lint (`--context colima`). The one lab run (Task 13) uses `colima-mira`. Never create, edit or delete a Colima profile.
- **The Colima VM shares only `/Users`.** Never bind-mount `/private/tmp` or `/tmp` paths into a container. Scratch goes in `CORE/.superpowers/c1-scratch/` (gitignored). The smoke home is `$HOME/.mira-lab-c1smoke`. Go tests make their temp dirs inside the container, which is fine.
- **Branch `c1-runtime-courses`, cut from `origin/main` at `7f6a36b`** (the C0 squash, tagged `v0.1.0`). One PR. The controller merges it (squash) after CI is green and the review is clean, then tags `v0.2.0`.
- **Stage files by name.** Never `git add .`, `git add -A` or `git commit -a`. Every commit is signed off and ends with the trailer: `git commit -s -m "<subject>" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"`.
- **The PR body ends with** `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.
- **Never touch clab-mira-rdma**: no edits, branches, tags or runs from its tree, and never its `~/.mira` home. Core code must never read, rewrite or migrate `~/.mira`. Task 3 adds a test for this.
- **Copied goldens stay byte-identical.** Never run `-update` on a C0-copied package. New fields on copied JSON types use `omitempty`, and copied fixtures leave them empty. `tools/golden-check.sh RDMA 5a4552a` must print `OK` at every gate. New C1 goldens live only in `app/testdata/cli/`.
- **No new third-party modules.** `go list -m all` gains no entry. Semver and the tar reader use the standard library.
- **One background waiter per long job** (only Task 13's lab run and Task 15's CI/release watch). It tails the job's log and exits on `FAIL|ERROR|level=fatal|Traceback|exit [1-9]`, on success, or when the job dies. Never wait with a plain `sleep`. Template:
  `until grep -qE "FAIL|ERROR|level=fatal|Traceback|exit [1-9]|^SMOKE OK" "$LOG" || ! pgrep -f "c1-smoke.sh" >/dev/null; do sleep 30; done`
- **After every lab run:** `docker --context colima-mira ps -a --format '{{.Names}}' | grep '^clab-'` prints nothing. Remove leftovers with `bin/mira-darwin-arm64 lab stop --force` (same `MIRA_LAB_HOME`). If that fails, run `containerlab destroy --cleanup` through the clab image in the VM.
- **Blocked? Report at once and stop** (SendMessage to the orchestrator). Never sleep on, or wait for, a decision.
- **Model routing:** Tasks 1–12 go to `sonnet`. Tasks 4–5 get a read-only `qa-reviewer` pass before their commit. Escalate to `opus` after two failed fixes of the same bug. The orchestrator runs or watches Tasks 13–16.
- **Focused test runs:** Task 1 adds `PKG` and `RUN` to `go-test`, for example `make DOCKER="docker --context colima" go-test PKG=./internal/catalog RUN='TestResolve'`. A plain `go-test` still runs `./...`.

## Review Focus

1. **Core touches rdma's home.** A shell that exports `MIRA_HOME=~/.mira` for rdma, or a default of `~/.mira`, would make core read and overwrite rdma's `state.json` and `progress.json`. Tests: `TestResolveHomeIgnoresMIRA_HOME`, `TestResolveHomeRefusesRdmaHome`, `TestGuardHomeRefusesRdmaLayout` (Task 3); `TestEnvDocCoversSource`, which also asserts that `MIRA_HOME` appears nowhere in non-test source (Task 9).
2. **Progress or state bleeds across courses.** A pass recorded in the wrong `progress.json`, `course forget` wiping another course, a map whose `Total` counts every course's labs, or `lab check` reading another course's active lab. Tests: `TestStartRecordsCourse`, `TestActiveRefusesOtherCourse` (Task 6); `TestForgetScopedToCourse` (Task 8); `TestTwoCoursesSideBySide` (Task 10, the C1 exit test).
3. **An ambiguous name silently picks the wrong lab.** `lab start m1` with `alpha/m1` and `beta/m1` both installed. Tests: `TestResolveQualified`, `TestResolveAmbiguous`, `TestResolvePrefersCurrent`, `TestResolveUnknown` (Task 4); `TestLabStartAmbiguousFailsBeforeDocker` (Task 7).
4. **Unsafe or lossy install.** Tar-slip (`../`, absolute paths, symlinks, hardlinks, devices), unbounded size, a failed upgrade that destroys a good install, an upgrade that loses `progress.json`, or a remove racing an active lab. Tests: `TestAddTarRejects` (table), `TestAddFailureKeepsOldInstall`, `TestUpgradeKeepsProgress`, `TestRemoveRefusesActive`, `TestAddLeavesNoStaging` (Task 5).
5. **Wrong images or version.** A course pulls rdma's `mira-host`/`mira-switch`/`mira-ibsim`, `{version}` resolves to the course's version where it should be the release tag (or the reverse), or `core:` is checked against the course binary's version instead of core's. Tests: `TestClabRunPassesDeclaredImagesOnly`, `TestImagesTemplate` (Task 6); `TestCoreVersion` (Task 7); `TestAddRejectsIncompatibleCore`, `TestAddDevCoreWarns` (Task 5).

---

## Decisions

| # | Decision | Rationale |
|---|---|---|
| 1 | **Home and layout.** Core's root is `$MIRA_LAB_HOME`, default `~/.mira-lab`. The C0 rules still apply: absolute, no `:`, not `$HOME`, under `$HOME` on darwin. Core **ignores `MIRA_HOME`** entirely. It refuses a root equal to `$HOME/.mira`, and any root holding a top-level `progress.json` (rdma's layout; core never writes one there). Layout: `state.json` + `state.lock` (global: at most one active lab per docker context, which now records its `course`), `current` (the selected course id), `labs/<ctx>/<name>/` (extracted run dirs, as in C0), and `courses/<id>/{progress.json, content/}`. `content/` holds the installed course: `course.yaml`, `labs/`, `teacher/`, `dashboards/`, `LICENSE`, `README.md`, `source.json`. An embedded course has `courses/<id>/progress.json` and no `content/`. | A different variable name is the only way a shell set up for rdma can never send core into `~/.mira`. Keeping `state.json` global means one lab per docker context, as today: two courses never run labs at once in one VM, and `lab check` always knows which lab is meant. Progress, the thing the learner owns, is per course (F3). `content/` can be swapped atomically on upgrade without touching `progress.json`. Run dirs keep the C0 path, so the engine's path-safety code and its tests don't change. Deviation: concept F3 says "state … per course" and F1 says `courses/<id>/labs`; Task 12 updates the concept text. |
| 2 | **F1 install.** `mira course add <source>` takes a local dir, a `.tar.gz`/`.tgz` file, an `https://` URL to a `.tar.gz`, or a bare course name. A name (`^[a-z][a-z0-9-]{0,14}[a-z0-9]$` that is not an existing path) maps to `https://github.com/mirastacklabs-ai/clab-mira-<name>/releases/latest/download/course.tar.gz`. There are no git URLs: a GitHub tag archive URL is a tarball, and a single top-level directory is stripped. Plain `http://` is refused. Only `course.yaml`, `labs/`, `teacher/`, `dashboards/`, `LICENSE` and `README.md` are copied (regular files and dirs only; ≤ 256 MiB, ≤ 10 000 entries). The new tree is staged under `courses/.staging-*`, validated, and then swapped in for `content/`. Re-adding the same id upgrades it and keeps progress. `mira course list`, `mira course use <id>` and `mira course remove <id> [--purge] [--yes]` complete the set. Remove keeps `progress.json` unless `--purge`, and refuses while that course has the active lab on any context. C1 reads exactly these `course.yaml` fields: `id` (required, the regex above), `title` (required), `version` (required, semver), `core` (optional constraint, `>=`/`>`/`<=`/`<`/`=` joined by `,`; absent = any) and `requires` (optional, advisory, shown only). Every other key (`vm`, `teacher`, `show_allowlist`, `telemetry`, …) is ignored until C2 makes the parse strict. `core:` is checked against core's own module version (Decision 5). A dev build skips the check with a warning. The embedded course (if any) is listed first, then the installed ones by id. Installing a course with the embedded course's id is refused. **Core now releases `mira`** (no embedded course) through goreleaser: `linux/amd64`, `linux/arm64` and `darwin/arm64` tar.gz, `checksums.txt`, SPDX SBOMs, a cosign keyless signature, and a published GitHub release on a `v*` tag that is on `main`. The release workflow scope copies rdma's `release.yml`, with no image workflow and no draft step. `mira-host-exporter` and `mira-mcp-it` are not released. | Concept §1 says course repos hold content only, and compute K0's `mira course add compute` needs exactly this. Tarballs cover dirs, release assets and GitHub archives without a git binary or a new module. The allowlist keeps junk and `.git` out and already carries what C2 reads (teacher, dashboards). The lenient manifest parse lets compute's full `course.yaml` install today without blocking F4. No images means no draft. |
| 3 | **F2 namespacing.** `lab.yaml` gains `course:` (`labspec.Manifest.Course`). When the field is missing it takes the course the lab is loaded in (for an embedded course, `app.Course.ID`). A value that differs from that course is a load error. Every lab has a qualified id `<course>/<id>` and a qualified alias `<course>/<alias>` (`compute/m1`). Resolving a name: `c/x` looks only in course `c` (id or alias). A bare `x` matches id or alias in every usable course: exactly one match wins; several matches → the current course's match wins if it has one, otherwise the call fails with `ambiguous lab "m1": alpha/m1-hello, beta/m1-hello; name it as <course>/<lab>`. No match → `unknown lab` listing the qualified ids. `lab start` and `course resume <lab>` set the current course to the lab's course. The default containerlab name becomes `mira-<course>-<id>` (`mira-<id>` when the course is empty, so the copied engine tests and goldens don't change). A course whose name would fail `ValidName` is refused at install and at load. `verify` names are unchanged. | Bare names keep working for a learner with one course, and preferring the current course matches how a learner works. Failing on a real ambiguity never guesses. The course prefix in container names means a core lab can never collide with an rdma lab running in the same `colima-mira` VM. |
| 4 | **F3 progress, map, panel, MCP.** Each course has its own `courses/<id>/progress.json` (schema unchanged, version 1, keyed by plain lab id). `course.Map` gains `course` and `title` (both `omitempty`), so `Total` counts only that course. `mira course [--course id] [--json]` shows the selected course, else the current one. The current course is the `current` file, else the embedded course, else the only installed course; otherwise the command prints `No course selected …` or `No course installed …` and exits 0. The header reads `<Title> (<id>): N of M labs done[, K hints used]`. `lab list [--course id \| --all]` shows the current course, or every course with qualified ids. `check/hint/reset/solution/stop/status` act on the active lab of the context, in its own course. `panel` and `mcp` (with a new `--course` flag) bind at startup to the active lab's course, else `--course`, else the current one. They show only that course's map and labs, and starting a lab from another course fails `unknown lab` until C3. Tutor texts stay RDMA until C2. | The C1 exit criterion is separate maps and progress. One course per panel/MCP process keeps C3's switcher out of scope while still being correct. An unchanged progress schema means no migration code at all. |
| 5 | **`app` additions, images, streams, docs, ledger.** `app.Course` gains `ID` (required when `Labs` is set; `ValidCourseID`), `Title` (default `ID`) and `Images map[string]string`. `Images` maps env name to image ref, and `{version}` in a ref expands to this build's semver tag, else `edge`. `runner.Docker`'s three image fields become `Images`, passed sorted as `-e K=V` to the clab container. An env var with the same name overrides its entry. Keys that aren't declared are never passed. The `mira-host`/`mira-switch`/`mira-ibsim` repo defaults are deleted. Installed courses pin image refs in their topology files. Core version = `Build.Version` when the main module is core, else the core dependency's version from `debug.ReadBuildInfo`; `(devel)`, an empty value or a replaced module = `dev`. Streams: `Run` builds one `bufio.Reader` on `stdin`. `Engine.Confirm` reads it and prompts on `stderr`, and `Engine.Err` = `stderr`. `Run`'s exit mapping moves into `exitCode(err, stderr) int`. `gen-docs` writes `cli.md` **and** `env.md` (from one `envVars` table), so the `env.md` link resolves. `make docs-ref` regenerates `docs/reference/`, and CI fails on a diff. Retired from the README ledger: runner image names, doctor rxe/siw/rxe-netns/AF_XDP/eBPF/`rdma`-tool checks (deleted; C2 re-adds module checks from `vm.modules`), "RDMA" in the root/`lab`/`course` short help, lab-id aliases, progress keys. Still RDMA after C1: tutor texts, guard, MCP server title (C2/F4), topodash/swd telemetry (C2/F5), port-speed/DCQCN/Grafana-port env and the `colima-mira` default context (C2/F4 VM profiles), panel branding (C3). | Additive fields keep `app.Options{}` valid. Templated refs keep rdma's release-line idea without its repos. `core:` must compare against core, not against the course binary's own version. Threaded streams make the prompts testable and fix the C0 deferred minor. A generated env page can't drift from the code. |
| 6 | **Proof.** Unit tests per task (names and assertions below). A fixture under `testdata/courses/`: `alpha` (1 lab `m1-hello`, no `course:` field, `core: ">=0.1.0"`, plus C2 keys that must be ignored), `beta` (labs `m1-hello` with `course: beta` and `m2-world`), `badmatch` (a lab with `course: alpha`) and `incompat` (`core: ">=99.0.0"`). Tarballs are built inside the tests, never committed. CLI goldens go in `app/testdata/cli/`. `TestTwoCoursesSideBySide` is the C1 exit test. A **real-lab smoke on arm64** installs `alpha` (an `alpine:3.21` node, `telemetry: false`, no rdma images) on `colima-mira`, then runs `lab verify alpha/m1` and a start → check(fail) → solution → check(pass) → `course` → stop cycle, with `beta` installed beside it. amd64 and a real course move to compute K0. | Fakes prove the logic and the CLI goldens prove the surface. The alpine smoke proves the new paths (`MIRA_LAB_HOME` under `$HOME` mounted into the VM, `mira-<course>-<id>` names, the course recorded in `state.json`) against real containerlab, at no rdma cost. Both arches with real workloads are exactly K0's exit criterion, so they aren't duplicated here. |

### Public API changes (additive)

```go
// package app
type Course struct {
    ID         string            // course id (labspec.ValidCourseID); required when Labs is set; default `course:` of its labs
    Title      string            // shown by `mira course`; "" = ID
    Labs       fs.FS             // unchanged
    Dashboards fs.FS             // unchanged
    Images     map[string]string // env name -> image ref for containerlab; "{version}" = this build's semver tag, else "edge"
}

// package labspec
const CourseFile = "course.yaml"
type CourseManifest struct { // C1 subset of concept §4; other keys are ignored until C2 (F4)
    ID, Title, Version, Core string
    Requires []string
}
func LoadCourseManifest(fsys fs.FS) (*CourseManifest, error)
func ValidCourseID(id string) error
func LoadCourse(fsys fs.FS, courseID string) ([]*Lab, error) // Load + fill/verify Manifest.Course
func (l *Lab) QualifiedID() string    // "alpha/m1-hello"
func (l *Lab) QualifiedAlias() string // "alpha/m1"
// Manifest gains: Course string `yaml:"course" json:"course,omitempty"`
```

---

## Task 0: Preflight and branch (CORE, no commits)

**Files:** none. Scratch dir `$S=CORE/.superpowers/c1-scratch` (delete it in Task 16).

- [ ] **Step 1: Preflight.** Run all of these and report every gap in one message: `colima list` (profiles `default` and `mira`; record whether `mira` is Running, as `$VM_WAS_RUNNING`), `docker context ls` (`colima`, `colima-mira`), `gh auth status` (push rights on `mirastacklabs-ai/mira-lab-core`), `git -C CORE status --porcelain` (empty), `git -C CORE rev-parse origin/main` (= `7f6a36b…`), `git -C CORE tag -l v0.1.0` (present). Then `test ! -e $HOME/.mira-lab-c1smoke`.
- [ ] **Step 2: Branch.** `git -C CORE fetch origin && git -C CORE switch -c c1-runtime-courses origin/main`.
- [ ] **Step 3: Baselines.** `make DOCKER="docker --context colima" go-test` → all `ok`. `tools/golden-check.sh RDMA 5a4552a` → `OK golden-check: …`. Save `docker --context colima run --rm -v mira-go:/go -e GOPATH=/go -e GOCACHE=/go/cache -v "$PWD":/w -w /w golang:1.26.11 go list -m all > $S/golist-base.txt`.

## Task 1: `internal/semver` and focused test runs

**Files:**

- Create: `internal/semver/semver.go`, `internal/semver/semver_test.go`
- Modify: `Makefile` (`PKG ?= ./...`, `RUN ?=`; `go-test` runs `go test $(PKG) $(if $(RUN),-run '$(RUN)')`)

**Interfaces:**

```go
type Version struct{ Major, Minor, Patch int; Pre string }
func Parse(s string) (Version, error)       // "v"-prefix optional; "+build" ignored; "1.0" is an error
func Compare(a, b Version) int              // semver 2.0 precedence, prerelease < release
type Constraint []clause                    // AND of clauses
func ParseConstraint(s string) (Constraint, error) // ">=0.2.0", ">=0.2.0, <1.0.0", "=0.2.0"; "" = any
func (c Constraint) Allows(v Version) bool
func (c Constraint) String() string
```

- [ ] **Step 1: Failing tests.** `TestParse` table: `"0.2.0"`, `"v1.2.3"`, `"1.2.3-rc.1"`, `"1.2.3+abc"` ok; `"1.0"`, `"x"`, `"01.2.3"`, `""` error. `TestCompare`: `1.2.3-rc.1 < 1.2.3`, `1.2.3-alpha < 1.2.3-beta`, `1.2.3-2 < 1.2.3-10`, `0.10.0 > 0.9.9`. `TestConstraint` table: `">=0.2.0"` allows `0.2.0`, `0.3.0` and refuses `0.1.9`; `">=0.2.0, <1.0.0"` refuses `1.0.0`; `"~1.0"`, `">= "`, `"=>1.0.0"` are errors; `""` allows everything.
- [ ] **Step 2: Run** `make DOCKER="docker --context colima" go-test PKG=./internal/semver`. Expected: FAIL, `undefined: Parse` (first `PKG` use also proves the Makefile change).
- [ ] **Step 3: Implement** (about 100 lines, SPDX header).
- [ ] **Step 4: Run** the same command, then `make … go-lint`. Expected: `ok`, 0 issues.
- [ ] **Step 5: Commit** `Makefile internal/semver/semver.go internal/semver/semver_test.go`: `semver: minimal versions and constraints for course.yaml core:`.

## Task 2: `labspec`: course manifest, `course:` field, qualified ids, fixtures

**Files:**

- Create: `labspec/course.go`, `labspec/course_test.go`; `testdata/courses/alpha/{course.yaml,labs/m1-hello/{lab.yaml,README.md,solution.md,teacher.md,m1-hello.clab.yml}}`, `testdata/courses/beta/{course.yaml,labs/m1-hello/…,labs/m2-world/…}`, `testdata/courses/badmatch/…`, `testdata/courses/incompat/…`, `testdata/courses/README.md` (what each fixture proves)
- Modify: `labspec/spec.go` (`Manifest.Course` field only)

**Interfaces:** the labspec block in "Public API changes". `ValidCourseID` uses `^[a-z][a-z0-9-]{0,14}[a-z0-9]$`. `LoadCourseManifest` decodes with `KnownFields(false)` into the C1 struct, validates (`version` through `semver.Parse`, `core` through `semver.ParseConstraint`), and returns errors prefixed `course.yaml: `. `LoadCourse(fsys, id)` calls `Load`, then for each lab: empty `Course` → `id`; other → `fmt.Errorf("%s: course %q does not match course %q", l.ID, l.Course, id)`.

Fixture lab `m1-hello` (alpha and beta alike, except for `course:`): module `M1`, task `t1`, ready probe `{node: n1, cmd: "true"}`, check `hello` (`test -f /tmp/hello`, `expect: {exit: 0}`, one hint), solution `{task: t1, node: n1, cmd: "touch /tmp/hello"}`, `telemetry: false`, topology `name: m1-hello` with one node `n1: {kind: linux, image: alpine:3.21}`. The README has a `## What's real vs modelled` heading, and teacher.md has the five `TeacherHeadings`. `alpha/course.yaml` also carries `vm: {profile: default}` and `show_allowlist: ["ps"]` (C2 keys that C1 must ignore).

- [ ] **Step 1: Failing tests** in `labspec/course_test.go`, run on `os.DirFS("../testdata/courses/…")`:
  - `TestLoadCourseManifest`: alpha → `{ID:"alpha", Title:"Alpha Test Course", Version:"0.1.0", Core:">=0.1.0"}`, no error (C2 keys ignored).
  - `TestCourseManifestRejects` table over `fstest.MapFS` manifests: missing id, `id: Compute`, `id: a`, missing title, `version: "1.0"`, `core: "~1.0"`, no `course.yaml` → each error contains the field name (or `course.yaml`).
  - `TestLoadCourseFillsCourse`: alpha labs → `Course == "alpha"`, `QualifiedID() == "alpha/m1-hello"`, `QualifiedAlias() == "alpha/m1"`.
  - `TestLoadCourseKeepsMatchingField`: beta `m1-hello` (declares `beta`) loads.
  - `TestLoadCourseRejectsMismatch`: badmatch → error contains `does not match course "badmatch"`.
  - `TestLoadLeavesCourseEmpty`: plain `Load(os.DirFS("testdata/labs"))` → `Course == ""` (C0 behaviour).
  - `TestValidCourseID` table.
- [ ] **Step 2: Run** `make … go-test PKG=./labspec`. Expected: FAIL, `undefined: LoadCourseManifest`.
- [ ] **Step 3: Implement**, then write the fixtures.
- [ ] **Step 4: Run** `make … go-test go-lint` and `tools/golden-check.sh RDMA 5a4552a`. Expected: all `ok`, `OK golden-check` (`labspec/testdata` untouched).
- [ ] **Step 5: Commit** `labspec/spec.go labspec/course.go labspec/course_test.go testdata/courses`: `labspec: course.yaml (C1 subset), course: field, qualified lab ids`.

## Task 3: Core's own home (`MIRA_LAB_HOME`, `~/.mira-lab`)

**Files:**

- Modify: `internal/lab/engine.go` (`ResolveHome`), `internal/lab/lock_unix.go` (export `LockHome`), the tests that set `MIRA_HOME`, and every `MIRA_HOME` mention in `app/`, `internal/`, `cmd/` (`grep -rn MIRA_HOME app internal cmd`)
- Create: `internal/lab/home_test.go`

**Interfaces:**

```go
// ResolveHome returns $MIRA_LAB_HOME or ~/.mira-lab (C0 rules kept); MIRA_HOME is never read.
func ResolveHome(getenv func(string) string, goos string) (string, error)
// GuardHome fails if home looks like clab-mira-rdma's (a top-level progress.json). Called before any write.
func GuardHome(home string) error
// LockHome takes the exclusive flock on home/state.lock (the engine lock, now shared with catalog writes).
func LockHome(ctx context.Context, home string, wait time.Duration) (func(), error)
```

- [ ] **Step 1: Failing tests** in `home_test.go`:
  - `TestResolveHomeDefault`: `HOME=/Users/u` → `/Users/u/.mira-lab`.
  - `TestResolveHomeIgnoresMIRA_HOME`: `MIRA_HOME=/Users/u/.mira`, no `MIRA_LAB_HOME` → `/Users/u/.mira-lab`.
  - `TestResolveHomeRefusesRdmaHome`: `MIRA_LAB_HOME=/Users/u/.mira` (and `/Users/u/.mira/`) → error containing `clab-mira-rdma`.
  - `TestGuardHomeRefusesRdmaLayout`: temp dir with `progress.json` → error, and the dir's listing is unchanged afterwards; an empty dir and a missing dir → nil.
  - Existing `ResolveHome` cases keep their assertions with `MIRA_LAB_HOME` in error texts.
- [ ] **Step 2: Run** `make … go-test PKG=./internal/lab RUN='Home'`. Expected: FAIL (default still `.mira`).
- [ ] **Step 3: Implement.** The engine's `lock` calls `LockHome`. `GuardHome` runs in `app.newEngine` and in every catalog write (Tasks 5 and 7).
- [ ] **Step 4: Run** `make … go-test go-lint go-vet-darwin` and `tools/golden-check.sh RDMA 5a4552a`. Expected: all `ok`, `OK`.
- [ ] **Step 5: Commit** the files: `lab: core home is $MIRA_LAB_HOME (~/.mira-lab); never rdma's ~/.mira`.

## Task 4: `internal/catalog`: courses, current course, name resolution

**Files:**

- Create: `internal/catalog/{layout.go,catalog.go,resolve.go}`, `internal/catalog/{catalog_test.go,resolve_test.go}`

**Interfaces:**

```go
type Layout struct{ Root string }
func (l Layout) State() string; func (l Layout) Current() string
func (l Layout) CourseDir(id string) string; func (l Layout) Content(id string) string; func (l Layout) Progress(id string) string

type Embedded struct{ ID, Title string; Labs fs.FS }
type Course struct {
    ID, Title, Version string
    Embedded bool
    Manifest *labspec.CourseManifest // nil for an embedded course
    Labs     []*labspec.Lab          // LoadCourse result
    Dashboards fs.FS                 // embedded: app.Course.Dashboards; installed: nil until C2 (F5)
    Source   string                  // content/source.json "source"
    Err      error                   // broken install: listed, never resolved
}
type Catalog struct{ Layout Layout; Courses []*Course } // embedded first, then installed by id
var ErrNoCourse = errors.New("no course installed")
func Open(l Layout, emb *Embedded) (*Catalog, error)   // read-only; ignores dot-dirs under courses/
func (c *Catalog) Get(id string) (*Course, error)
func (c *Catalog) Current() (*Course, error)           // current file → embedded → sole usable course → ErrNoCourse
func (c *Catalog) SetCurrent(id string) error           // atomic write, under LockHome
func (c *Catalog) Resolve(name string) (*Course, *labspec.Lab, error) // Decision 3
```

`Open` loads each `courses/<id>/content` with `LoadCourseManifest` + `LoadCourse(content/labs, id)`. It also checks that the manifest id equals the dir name and that `lab.ValidName("mira-"+id+"-"+lab.ID)` passes. A failure sets `Err` and is not fatal. A `courses/<id>/` with only `progress.json` (removed course) is skipped.

- [ ] **Step 1: Failing tests.** Install fixtures by plain copy into `t.TempDir()` (`copyTree` test helper; Task 5's installer isn't there yet).
  - `TestOpenEmptyRoot`: missing root → `Courses` empty, `Current()` → `ErrNoCourse`, and the root is not created.
  - `TestOpenEmbeddedFirst`: embedded `fix` + installed alpha, beta → ids `[fix alpha beta]`.
  - `TestOpenBrokenCourse`: badmatch installed → listed, `Err` contains `does not match`, `Resolve("badmatch/m1")` errors.
  - `TestCurrentFallbacks`: one installed → it; two, no file → `ErrNoCourse`; file `beta` → beta; file naming a removed course → falls back, no error.
  - `TestResolveQualified`: `alpha/m1`, `ALPHA/M1-HELLO`, `beta/m2` → the right course and lab.
  - `TestResolveAmbiguous`: no current, `m1` → error equal to `ambiguous lab "m1": alpha/m1-hello, beta/m1-hello; name it as <course>/<lab>`.
  - `TestResolvePrefersCurrent`: current `beta`, `m1` → beta; current `alpha`, `m2` → beta (unique wins).
  - `TestResolveUnknown`: `nosuch/m1` → `unknown course "nosuch" (installed: alpha, beta)`; `m9` → `unknown lab "m9" (available: alpha/m1-hello, beta/m1-hello, beta/m2-world); see mira lab list --all`.
  - `TestSetCurrentAtomic`: writes `beta\n`; unknown id → error, file unchanged.
- [ ] **Step 2: Run** `make … go-test PKG=./internal/catalog`. Expected: FAIL, `no Go files` / `undefined`.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make … go-test go-lint`. Expected: `ok`. Dispatch a `qa-reviewer` (read-only) on `internal/catalog`, focused on Review Focus 3. Fix any P0/P1 it finds.
- [ ] **Step 5: Commit** `internal/catalog/*.go`: `catalog: installed + embedded courses, current course, namespaced lab resolution`.

## Task 5: `internal/catalog`: add and remove

**Files:**

- Create: `internal/catalog/{source.go,install.go,extract.go}`, `internal/catalog/{source_test.go,install_test.go}`

**Interfaces:**

```go
type SourceKind int // Dir, Tarball, URL
type Source struct{ Kind SourceKind; Ref string } // Ref: abs path or https URL
func ParseSource(arg string, stat func(string) (fs.FileInfo, error)) (Source, error)
const NameURL = "https://github.com/mirastacklabs-ai/clab-mira-%s/releases/latest/download/course.tar.gz"

type Installer struct {
    Layout      Layout
    CoreVersion string                                              // "dev" skips the core: check
    EmbeddedID  string
    Get         func(ctx context.Context, url string) (io.ReadCloser, error) // https only
    Now         func() time.Time
    MaxBytes    int64                                               // 0 = 256 MiB
    Warn        io.Writer
}
type Result struct{ Course *Course; Previous string } // Previous version on upgrade, "" on first install
func (i Installer) Add(ctx context.Context, src Source) (Result, error)
// Remove refuses while state.json has an active lab of id on any context; clears `current` if it names id.
func (i Installer) Remove(ctx context.Context, id string, purge bool) error
```

Flow of `Add`: `GuardHome`, `LockHome`. Stage into `courses/.staging-<rand>` through `os.OpenRoot`, using only the allowlist (Decision 2). For a dir source, `.git` is never copied and symlinks are errors. For a tarball, regular files and dirs only; a single top dir is stripped if `course.yaml` isn't at the root. Then validate the staged tree (`Open` rules + `core:` + not `EmbeddedID`) and write `source.json` (`{"source","version","installed"}`). Swap: rename `content` → `.old-<rand>`, staging → `content`, remove the old one. Any error removes the staging dir and leaves `content/` as it was.

- [ ] **Step 1: Failing tests.**
  - `TestParseSource` table: existing dir → Dir; `x.tar.gz`/`x.tgz` file → Tarball; `https://h/c.tar.gz` → URL; `compute` (no such path) → URL `NameURL` with `compute`; `http://h/c.tar.gz` → error `https only`; `Compute!` → error.
  - `TestAddDir`: alpha with an added `.git/HEAD` and `notes.txt` in a temp copy → `content/course.yaml` and `content/labs/m1-hello/lab.yaml` present; `content/.git` and `content/notes.txt` absent; `source.json` version `0.1.0`; `Result.Previous == ""`.
  - `TestAddTarball`: beta packed in the test under top dir `clab-mira-beta-0.1.0/` → installed, 2 labs.
  - `TestAddURL`: `httptest.NewTLSServer` serving the beta tarball, `Get` = the server client → installed. `TestAddNameShorthand`: `Get` records the URL → equals `fmt.Sprintf(NameURL, "beta")`.
  - `TestAddTarRejects` table, entries `../evil`, `/abs`, `labs/../../evil`, symlink `labs/x -> /etc`, hardlink, char device, a body over `MaxBytes` (set to 1 KiB) → each returns an error, nothing exists outside the root, and `courses/beta` doesn't exist.
  - `TestAddLeavesNoStaging`: after every failing case above, `courses/` has no `.staging-*` or `.old-*`.
  - `TestAddRejectsIncompatibleCore`: incompat, `CoreVersion: "0.2.0"` → error `incompat needs mira-lab-core >=99.0.0; this is 0.2.0`. `TestAddDevCoreWarns`: `CoreVersion: "dev"` → installed, and `Warn` contains `dev build: core version not checked`.
  - `TestAddRejectsEmbeddedID`, `TestAddRejectsBadMatch` (error and nothing installed).
  - `TestAddFailureKeepsOldInstall`: install alpha, then add a tree with id alpha and a broken lab → error; `content/course.yaml` bytes unchanged.
  - `TestUpgradeKeepsProgress`: alpha installed, `progress.json` written, re-add with `version: 0.2.0` → `Previous == "0.1.0"`, `progress.json` bytes identical.
  - `TestRemoveKeepsProgress`, `TestRemovePurge` (whole `courses/<id>` gone), `TestRemoveRefusesActive` (state.json `{"active":{"colima-mira":{"lab":"m1-hello","course":"alpha",…}}}` → error `stop the active lab alpha/m1-hello first`), `TestRemoveClearsCurrent`, `TestRemoveEmbeddedRefused`.
- [ ] **Step 2: Run** `make … go-test PKG=./internal/catalog`. Expected: FAIL, `undefined: Installer`.
- [ ] **Step 3: Implement.** The `Active.Course` field lands in Task 6. Here, read state.json through a local struct `{Active map[string]struct{Lab, Course string}}`.
- [ ] **Step 4: Run** `make … go-test go-lint go-vet-darwin`. Expected: `ok`. Dispatch `qa-reviewer` on `internal/catalog/{source,install,extract}.go`, focused on Review Focus 4. Fix any P0/P1.
- [ ] **Step 5: Commit** the five files: `catalog: course add (dir, tarball, https, name) and remove; safe extraction, atomic upgrade`.

## Task 6: Engine and runner: course-tagged state, names, declared images

**Files:**

- Modify: `internal/lab/state.go` (`Active.Course string json:"course,omitempty"`), `internal/lab/engine.go` (`Engine.Course`; default name; `active()` guard), `internal/runner/docker.go`, `internal/runner/runner.go` (delete the `*ImageRepo` constants and `HostImage`/`SwitchImage`/`IbsimImage`; add `Images`), `internal/runner/runner_test.go`, `internal/lab/lab_test.go` (new tests only)

**Interfaces:**

```go
// lab
type Engine struct{ /* … */ Course string } // "" = no course (C0 behaviour, copied tests)
var ErrOtherCourse = errors.New("the active lab belongs to another course")
// Start stores Active.Course = e.Course; default name "mira-<course>-<id>" (or "mira-<id>" when Course == "").
// active() returns ErrOtherCourse (wrapped with "<course>/<lab>") when a.Course != e.Course.

// runner
type Docker struct{ /* … */ Images map[string]string } // replaces HostImage, SwitchImage, IbsimImage
// Images resolves a course's image table: env override per key, "{version}" -> semver tag of version, else "edge".
func Images(tmpl map[string]string, version string, getenv func(string) string) map[string]string
```

- [ ] **Step 1: Failing tests.**
  - `TestImagesTemplate` table: `{"MIRA_NODE_IMAGE":"ghcr.io/x/n:{version}"}` with `v0.2.0` → `…:0.2.0`; `dev` → `…:edge`; `v0.2.0-3-gabc` (describe) → `…:edge`; env `MIRA_NODE_IMAGE=local:1` → `local:1`; nil → empty map.
  - `TestClabRunPassesDeclaredImagesOnly`: the clab args contain `-e MIRA_NODE_IMAGE=…` in sorted key order, and no arg contains `MIRA_HOST_IMAGE`, `MIRA_SWITCH_IMAGE` or `MIRA_IBSIM_IMAGE`. Replace `TestHostImage`/`TestIbsimImage`/`TestSwitchImage`.
  - `TestStartRecordsCourse` (fake exec/clab from `lab_test.go`): `Engine{Course:"beta", Progress: beta file}` starts `m1-hello` → state.json `active[ctx].course == "beta"`, `name == "mira-beta-m1-hello"`, the beta progress file has `m1-hello`, and an alpha progress path next to it doesn't exist.
  - `TestDefaultNameWithoutCourseUnchanged`: `Course: ""` → `mira-<id>`.
  - `TestActiveRefusesOtherCourse`: state written by a `beta` engine; an `alpha` engine's `Check` → `errors.Is(err, ErrOtherCourse)`, and the message names `beta/m1-hello`.
  - `TestStatusJSONGolden` (copied) still passes unchanged.
- [ ] **Step 2: Run** `make … go-test PKG=./internal/... `. Expected: FAIL (`undefined: Images`, missing field).
- [ ] **Step 3: Implement.** `app/engine.go` stops compiling here. Task 7 rewires it, so in this task only change `app/engine.go` enough to compile (`Images: runner.Images(nil, …)`).
- [ ] **Step 4: Run** `make … go-test go-lint` and `tools/golden-check.sh RDMA 5a4552a`. Expected: all `ok`, `OK`.
- [ ] **Step 5: Commit** the files: `lab, runner: course-tagged state and lab names; images declared by the course`.

## Task 7: `app`: course fields, streams, exit codes, core version, lab commands per course

**Files:**

- Modify: `app/app.go` (`Course` fields; `Run` streams; `exitCode`; ID validation), `app/engine.go` (`newEngine(o, c *catalog.Course, st streams, dockerContext, color)`), `app/lab.go` (resolution, `--course`/`--all` on `list`, `confirm` removed), `app/app_test.go`
- Create: `app/streams.go` (`type streams struct{ in *bufio.Reader; out, err io.Writer }`, `func (s streams) confirm(prompt string) bool`), `app/catalog.go` (`openCatalog(o, getenv) (*catalog.Catalog, error)`; `courseForActive(cat, ctx)`; `coreVersion(b Build, info func() (*debug.BuildInfo, bool)) string`)

**Interfaces:**

- `exitCode(err error, stderr io.Writer) int`: nil → 0; `exitError` → its code; anything else → prints `mira: <err>` and returns 2.
- `Run` with `Course.Labs != nil` and an invalid `ID` → 2 with `mira: app.Course.ID: …`.
- `lab start <name>` → `cat.Resolve` → engine for that course → `Start(lab.ID)` → `SetCurrent`. `check|hint|reset|solution|stop|status` → the course of the context's active lab (from `lab.Store` at `Layout.State()`), else the current course. `verify [lab|--all]` → resolve, or `--all` over the current (or `--course`) course. With no course at all, the lab subcommands keep the C0 messages (`no active lab`, an empty `lab list`).
- `newEngine` sets `Course`, `Labs`, `Progress` (`Layout.Progress(id)`), `Images` (`runner.Images(c.images, o.Build.Version, os.Getenv)`, where embedded = `o.Course.Images` and installed = nil), `Confirm: st.confirm`, `Err: st.err`, and `Telemetry.Dashboards = c.Dashboards`.

- [ ] **Step 1: Failing tests** (`t.Setenv("MIRA_LAB_HOME", t.TempDir())`, `NO_COLOR=1`). Switch the existing fixture to `Course{ID:"fix", Labs: os.DirFS("../labspec/testdata/labs")}`.
  - `TestExitCode` table: nil→0, `exitError{1}`→1, `exitError{3}`→3, wrapped `fmt.Errorf("x: %w", exitError{4})`→4, `errors.New("boom")`→2 with stderr `mira: boom\n`. It replaces `TestRunPassesExitErrorCode`.
  - `TestRunEmbeddedNeedsID`: `Labs` set, `ID: ""` → 2, stderr contains `app.Course.ID`.
  - `TestRunConfirmReadsStdin`: `Run(o, ["course","forget"], strings.NewReader("y\n"), &out, &errb)` → 0, errb contains `Delete ALL recorded course progress? `, out contains `Deleted`. With `"\n"` → out contains `Nothing deleted.`
  - `TestEngineConfirmAndErrWired`: `newEngine(…, streams{in: bufio.NewReader(strings.NewReader("y\n")), err: &e})` → `Confirm("p? ")` true and `e.String() == "p? "`; `Err == &e`.
  - `TestCoreVersion` table over fake `BuildInfo`: main = core with Build `v0.2.0` → `0.2.0`; a dependency `mira-lab-core v0.2.1` → `0.2.1`; dep `(devel)` → `dev`; a replaced dep → `dev`; no info → `dev`.
  - `TestEngineImagesFromCourse`: `Course{ID:"fix", Images: {"MIRA_NODE_IMAGE":"r/n:{version}"}}`, Build `v1.2.3` → `Docker.Images["MIRA_NODE_IMAGE"] == "r/n:1.2.3"`. It replaces `TestEngineImagesUseBuildVersion`.
  - `TestLabStartAmbiguousFailsBeforeDocker`: alpha and beta copied into `MIRA_LAB_HOME/courses/*/content`, `--context does-not-exist` → exit 2, stderr equals `mira: ambiguous lab "m1": alpha/m1-hello, beta/m1-hello; name it as <course>/<lab>\n` (so it failed before any docker call).
  - `TestLabListAllQualified`: `lab list --all` → rows begin `alpha/m1-hello`, `beta/m1-hello`, `beta/m2-world`; `lab list --course beta --json` → 2 objects with `"course": "beta"`.
- [ ] **Step 2: Run** `make … go-test PKG=./app`. Expected: FAIL (`undefined: exitCode`, …).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make … go-test go-lint go-vet-darwin`. Expected: all `ok`.
- [ ] **Step 5: Commit** the files: `app: courses at runtime for lab commands; Run streams for prompts; exitCode; core version`.

## Task 8: `app`: course commands

**Files:**

- Modify: `app/course.go` (backend per course; `--course`; new subcommands; header), `internal/course/map.go` (`Map.Course`, `Map.Title`, both `omitempty`; `BuildMap` unchanged), `app/course_test.go`, `app/app.go` (doctor `courses` row)

**Interfaces:**

- `mira course [--course id] [--json]`: the map of the selected course. Header `"%s (%s): %d of %d labs done"`. With no course: `No course installed. Add one with: mira course add <dir|file.tar.gz|https-url|name>` or `No course selected (installed: alpha, beta). Pick one: mira course use <id>`, exit 0.
- `mira course list [--json]`: tabwriter `  ID  TITLE  VERSION  LABS  SOURCE`, `*` before the current course, `embedded` as the source of the embedded course, and `broken: <err>` in place of `LABS` for a broken install.
- `mira course add <source>` → `Installed alpha 0.1.0 (1 lab) from <ref>` / `Updated alpha 0.1.0 -> 0.2.0 (progress kept)`. It sets current when none is set. It uses `Installer{CoreVersion: coreVersion(o.Build, debug.ReadBuildInfo), Get: https GET with a 60 s timeout, Warn: stderr}`.
- `mira course use <id>` → `Current course: beta`.
- `mira course remove <id> [--purge] [--yes]`: `--purge` asks `Delete course beta and its recorded progress? This cannot be undone. [y/N] ` unless `--yes`. Output `Removed beta (progress kept in <path>)` / `Removed beta and its progress`.
- `resume|redo|export|forget` use `--course` or the current course. `resume <lab>` resolves through the catalog and sets current.
- `doctor`: when any course is installed, append the row `courses`: Pass `2 courses, all compatible with mira-lab-core <v>` / Warn `incompat needs mira-lab-core >=99.0.0 (this is <v>)` / Warn `badmatch is broken: …`. No row when nothing is installed (the C0 doctor output is unchanged).

- [ ] **Step 1: Failing tests** in `app/course_test.go`:
  - `TestCourseText`: update the expected header to `Fixture (fix): 1 of 3 labs done` and keep the rest of the copied expectation.
  - `TestCourseNoCourse`: `Options{}` → `course` exit 0 with the `No course installed` line; with two installed and no current → the `No course selected` line.
  - `TestCourseAddListUseRemove`: `course add ../testdata/courses/alpha`, then `course add <beta.tgz built in t.TempDir()>` → output lines as above; `course list` lists both with `*` on alpha; `course use beta` → current file `beta`; `course remove alpha --yes` → `courses/alpha/progress.json` kept if present, `content/` gone.
  - `TestCourseAddRejectsIncompat`: exit 2, stderr contains `needs mira-lab-core >=99.0.0`.
  - `TestForgetScopedToCourse`: progress files for alpha and beta seeded through `course.File`; `course forget --course alpha --yes` → alpha's has no labs, beta's bytes unchanged.
  - `TestDoctorCoursesRow`: incompat installed by copy → the JSON has a `courses` check with status `warn`; with nothing installed, the check count equals `len(doctor.Checks())`.
- [ ] **Step 2: Run** `make … go-test PKG=./app`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make … go-test go-lint` and `tools/golden-check.sh RDMA 5a4552a` (`internal/course/testdata/export.md` unchanged). Expected: `ok`, `OK`.
- [ ] **Step 5: Commit** the files: `app: mira course add/list/use/remove; per-course map, progress and doctor row`.

## Task 9: Panel and MCP binding, doctor and string retirements, `env.md`

**Files:**

- Modify: `app/lab.go` (`panel` binds to a course), `app/mcp.go` (`--course`; binding), `app/app.go`/`app/lab.go`/`app/course.go` (short help: root `Run Mira course labs and track your progress`, lab `Start, check and stop course labs`, course `Show your progress through a course`), `internal/doctor/doctor.go` and `checks.go` (delete the `kernel.module.rdma_rxe`, `kernel.module.siw`, `kernel.rxe_netns`, `kernel.af_xdp`, `kernel.ebpf` and `tool.rdma` checks and their now-unused funcs), `internal/doctor/checks_test.go` (drop the tests of the deleted funcs only), `app/gendocs.go`, `app/gendocs_test.go`, `Makefile` (`docs-ref`, `docs-ref-check`), `.github/workflows/ci.yml` (run `docs-ref-check`)
- Create: `app/envdoc.go` (`var envVars = []envVar{{Name, Default, Meaning}}`: `MIRA_LAB_HOME`, `MIRA_DOCKER_CONTEXT`, `MIRA_ARCH`, `MIRA_CLAB_IMAGE`, `MIRA_PORT_SPEED`, `MIRA_DCQCN_TIME_SCALE`, `MIRA_DCQCN_STALL_MS`, `MIRA_GRAFANA_PORT`, `NO_COLOR`, plus one row "any key of the course's `images`"), `app/envdoc_test.go`, `docs/reference/cli.md`, `docs/reference/env.md` (generated)

**Interfaces:**

- `panel` and `mcp`: course = `courseForActive(cat, ctx)` → `--course` (mcp only) → `cat.Current()`. With no course, `panel` serves an empty Course view and `mcp` serves an empty curriculum. Both use that course's engine (`EngineBackend.Labs`/`Progress` from it).
- `gen-docs <dir>` writes `cli.md` and `env.md`. `make docs-ref` = `$(GO_RUN) $(GO_IMAGE) go run ./cmd/mira gen-docs /w/docs/reference`. `docs-ref-check` = `docs-ref` then `git diff --exit-code docs/reference`.

- [ ] **Step 1: Failing tests.**
  - `TestGenDocsWritesReference` (updated): both files are written; `cli.md` links `env.md`; `env.md` has one table row per `envVars` entry.
  - `TestEnvDocCoversSource`: scan non-test `.go` files in `app`, `internal/{lab,runner,telemetry,panel,mcp,course,catalog,doctor}` for the string literals `"MIRA_[A-Z_]+"` → each is in `envVars`, and `MIRA_HOME` appears in no non-test file (Review Focus 1).
  - `TestMCPBindsActiveCourse`: alpha and beta installed; state.json has an active `beta/m1-hello` on context `ctx1`; `mcp --context ctx1` → an `initialize` + `resources/read` of the course map returns beta's map (`"course": "beta"`). Reuse the framing helpers of `TestMCPCommandServesInitialize`.
  - `TestPanelCourseIsCurrent`: `panel.EngineBackend` built for current `alpha` → `Course().Course == "alpha"`, `Total == 1`.
  - `TestRootHelpHasNoRDMA`: `--help`, `lab --help` and `course --help` outputs don't contain `RDMA`.
- [ ] **Step 2: Run** `make … go-test PKG=./app`. Expected: FAIL.
- [ ] **Step 3: Implement**, then `make DOCKER="docker --context colima" docs-ref`.
- [ ] **Step 4: Run** `make … go-test go-lint lint-md docs-ref-check lint-actions` and `tools/golden-check.sh RDMA 5a4552a` (doctor `mixed.*.golden` are rendered from fixed reports, so they stay identical). Expected: all exit 0, `OK`.
- [ ] **Step 5: Commit** the files listed: `app: panel/MCP bind to one course; retire RDMA help and doctor checks; generated cli.md + env.md`.

## Task 10: CLI goldens and the C1 exit test

**Files:**

- Create: `app/cli_golden_test.go`, `app/testdata/cli/{root.help,lab.help,course.help,course-list,course-alpha,course-beta,lab-list-all}.golden`

**Interfaces:** `golden(t, name, got)` with a package-local `-update` flag that writes only under `app/testdata/cli/`. Fixed env: `MIRA_LAB_HOME=<tmp>`, `HOME=<tmp parent>`, `NO_COLOR=1`. Paths in output are replaced with `$MIRA_LAB_HOME` before comparison.

- [ ] **Step 1: Write the tests.**
  - `TestCLIGolden`: a table over `--help`, `lab --help`, `course --help`, then (after adding alpha + beta) `course list`, `course --course alpha`, `course --course beta`, `lab list --all` → equals the golden.
  - `TestTwoCoursesSideBySide` (the exit test, no docker): `course add` alpha (dir) and beta (tarball). Record a pass of `alpha/m1-hello` check `hello` through the alpha engine's progress file (`course.File{Path: Layout.Progress("alpha")}` + `RecordCheck`). Assertions: `course --course alpha --json` → `course=="alpha"`, `total==1`, `done==1`; `course --course beta --json` → `course=="beta"`, `total==2`, `done==0`; the two progress files exist at `courses/alpha/progress.json` and `courses/beta/progress.json`, and beta's has no `m1-hello`; `course forget --course beta --yes` leaves alpha's `done==1`; nothing was written outside `MIRA_LAB_HOME`.
- [ ] **Step 2: Run** `make … go-test PKG=./app RUN='TestCLIGolden'`. Expected: FAIL, golden files missing.
- [ ] **Step 3: Create the goldens** once: `docker --context colima run --rm --user $(id -u):$(id -g) -e HOME=/tmp -e GOPATH=/go -e GOCACHE=/go/cache -v mira-go:/go -v "$PWD":/w -w /w golang:1.26.11 go test ./app -run TestCLIGolden -update`. Read every golden by hand: no `RDMA`, the headers match Decision 4, and the ids are qualified in `lab-list-all`.
- [ ] **Step 4: Run** `make … go-test` (no `-update`) and `tools/golden-check.sh RDMA 5a4552a`. Expected: all `ok`, `OK`.
- [ ] **Step 5: Commit** `app/cli_golden_test.go app/testdata/cli`: `test: CLI goldens and two courses side by side (C1 exit)`.

## Task 11: Core releases `mira`

**Files:**

- Create: `.goreleaser.yaml` (rdma's, adapted: `main: ./cmd/mira`, no `dir`, `before: go mod verify`, `release.github.name: mira-lab-core`, `draft: false`, `prerelease: auto`), `.github/workflows/release.yml` (rdma's jobs and action SHAs: the ancestry guard, `make go-test`, then goreleaser with `go-version-file: go.mod`, cosign, syft, and the verify step expecting 3 archives and 3 SBOMs), `THIRD_PARTY_NOTICES` (generated)
- Modify: `Makefile` (`GORELEASER_IMAGE` and `GO_LICENSES` pins copied from RDMA's Makefile; `release-snapshot`, `third-party-notices` (`--ignore github.com/mirastacklabs-ai/mira-lab-core`, fonts from `internal/panel/static/fonts/OFL-*.txt`), `notices-check`; `go-build` gains `VERSION ?=` passed as `-X main.version=$(VERSION)`), `go.mod` (`go 1.26.11` → `go 1.26.0`; the C0 floor deferral), `.github/workflows/ci.yml` (run `notices-check`), `.gitignore` (nothing new; `dist/` is already there)

- [ ] **Step 1: Failing check.** `make DOCKER="docker --context colima" release-snapshot`. Expected: FAIL, `No rule to make target`.
- [ ] **Step 2: Write the files**, then `make … third-party-notices`.
- [ ] **Step 3: Run** `make … release-snapshot`. Expected: `dist/` has 3 `mira_*_{linux_amd64,linux_arm64,darwin_arm64}.tar.gz`, 3 `.sbom.spdx.json` and `checksums.txt`. `tar -xzf dist/mira_*_darwin_arm64.tar.gz -O mira > $S/mira-snap && chmod +x $S/mira-snap && $S/mira-snap version | head -1` prints the snapshot version (not `dev`), and `$S/mira-snap course list` exits 0 with `MIRA_LAB_HOME=$S/h`. Then `rm -rf dist $S/h`.
- [ ] **Step 4: Run** `make … lint-actions notices-check go-test go-vet-darwin go-build` and `diff <(docker … go list -m all) $S/golist-base.txt`. Expected: exit 0, and the module list is unchanged. The `go 1.26.0` floor still builds with 1.26.11.
- [ ] **Step 5: Commit** `.goreleaser.yaml .github/workflows/release.yml .github/workflows/ci.yml Makefile THIRD_PARTY_NOTICES go.mod`: `release: core ships mira (goreleaser, signed checksums, SBOMs); go 1.26.0 floor`.

## Task 12: Retire rdma-compat, harden golden-check, docs

**Files:**

- Delete: `validation/rdma-compat/` (`git rm -r`), and the `rdma-compat` target and `BASE_BIN` in `Makefile`. This drops the C0 minors about `cli-diff.sh` (no sanity check on the old binary), `BASE_BIN` not tied to `BASE`, `build.sh`'s out-dir and its unpinned image fallback.
- Modify: `tools/golden-check.sh` (also fail on any file under `labspec/testdata/` or `internal/*/testdata/` that has no BASE source, so extras are caught everywhere and not only under `testdata/labs`; new C1 test data lives elsewhere), `README.md` (status C1/v0.2.0; install `mira` from releases; `mira course add`; the layout from Decision 1; `MIRA_LAB_HOME`; the updated ledger from Decision 5; "Wiring a course" shows `ID`/`Title`/`Images`; `cmd/mira` *is* released), `CLAUDE.md` (the goldens rule: copied testdata stays byte-identical, and new goldens only in `app/testdata/cli`; stays under 100 lines), `concept.md` (F1: `courses/<id>/content/labs`; F3: progress per course, global state tagged with the course; §8: the `MIRA_LAB_HOME` mitigation; the C1 row unchanged), `testdata-SOURCE.txt` (scope note: covers the C0-copied testdata only)

- [ ] **Step 1: Failing check.** Put an extra file in a temp copy: `cp -R CORE $S/gc && touch $S/gc/internal/lab/testdata/extra && $S/gc/tools/golden-check.sh RDMA 5a4552a`. Expected today: `OK` (the gap).
- [ ] **Step 2: Edit `golden-check.sh`** and the docs, and run `git rm -r validation/rdma-compat`.
- [ ] **Step 3: Run** the temp-copy check again → `FAIL golden-check: internal/lab/testdata/extra`. Then, in CORE, `tools/golden-check.sh RDMA 5a4552a` → `OK`, and `make … lint lint-sh spdx-check`. Expected: exit 0. Then `rm -rf $S/gc`.
- [ ] **Step 4: Commit** `Makefile tools/golden-check.sh README.md CLAUDE.md concept.md testdata-SOURCE.txt` plus the staged deletion: `docs: C1 layout, release and ledger; retire rdma-compat; golden-check catches extras`.

## Task 13: Real-lab smoke, arm64 (orchestrator watches)

**Files:** none committed. `$S/c1-smoke.sh` (scratch), log `$S/c1-smoke.log`.

- [ ] **Step 1: VM.** If `$VM_WAS_RUNNING` is false: `colima start mira` (start only; the profile isn't changed). Check that `docker --context colima-mira info` works and that no `clab-` containers are running.
- [ ] **Step 2: Build.** `make DOCKER="docker --context colima" VERSION=v0.2.0-rc.0 go-build`.
- [ ] **Step 3: Run the script in the background** with **one** waiter on its log (the Global Constraints template). The script uses `set -euo pipefail`, `export MIRA_LAB_HOME=$HOME/.mira-lab-c1smoke NO_COLOR=1`, `M=bin/mira-darwin-arm64`, and runs:
  1. `$M course add testdata/courses/alpha` and `$M course add testdata/courses/beta`
  2. `$M lab verify alpha/m1 --verbose`, which must print `PASS  m1-hello`
  3. `$M lab start alpha/m1`, then `$M lab status` (names `mira-alpha-m1-hello`)
  4. `$M lab check || test $? -eq 1`, `$M lab solution --apply --yes`, `$M lab check`
  5. `$M course --course alpha | grep -q '1 of 1 labs done'` and `$M course --course beta | grep -q '0 of 2 labs done'`
  6. `grep -q '"course": "alpha"' $MIRA_LAB_HOME/state.json`, `test -f $MIRA_LAB_HOME/courses/alpha/progress.json`, `test ! -e $HOME/.mira/courses`
  7. `$M lab stop`
  8. `echo "SMOKE OK"`

  Expected: the log ends `SMOKE OK`.
- [ ] **Step 4: Tear down and check.** `docker --context colima-mira ps -a --format '{{.Names}}' | grep -E '^clab-mira-(alpha|beta|verify)'` prints nothing (leftovers: `$M lab stop --force`). `pgrep -f c1-smoke.sh` is empty. `rm -rf $HOME/.mira-lab-c1smoke bin`. If this task started the VM: `colima stop mira`.
- [ ] **Step 5: Report** the log tail to the orchestrator. On FAIL, fix it in the owning task, rerun from Step 2, and escalate after two failed fixes.

## Task 14: Gate (orchestrator watches)

- [ ] **Step 1: Full gate.** `make DOCKER="docker --context colima" lint lint-actions spdx-check go-test go-lint go-vet-darwin go-build docs-ref-check notices-check && tools/golden-check.sh RDMA 5a4552a && rm -rf bin`. Expected: every target exits 0, then `OK golden-check`.
- [ ] **Step 2: Scope checks.** `git diff --stat origin/main` touches no `*/testdata/` file copied in C0 (golden-check proves this). `go list -m all` equals `$S/golist-base.txt`. `grep -rn 'MIRA_HOME\|\.mira"' app internal cmd --include=*.go | grep -v _test` prints nothing. `git status --porcelain` is empty.
- [ ] **Step 3: Review.** Dispatch `qa-reviewer` on `git diff origin/main` against the five Review Focus items. P0/P1 findings go back to the owning task. P2/P3 findings are fixed or added to the Parking lot.

## Task 15: PR, merge, tag v0.2.0, release (controller)

- [ ] **Step 1: Push.** `git -C CORE push -u origin c1-runtime-courses`.
- [ ] **Step 2: Open the PR.** `gh pr create --repo mirastacklabs-ai/mira-lab-core --base main --head c1-runtime-courses --title "C1: runtime courses (F1-F3), core releases mira"`. Body: summary; Decisions 1–6 in one line each; the public API changes; evidence (gate output, the `TestTwoCoursesSideBySide` result, the Task 13 `SMOKE OK` log tail, the release-snapshot result); the deviations from concept (global state, `content/`, `MIRA_LAB_HOME`) and the concept edits; the Parking lot. Last line: `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.
- [ ] **Step 3: CI.** One waiter: `gh pr checks <n> --watch --fail-fast > $S/ci.log 2>&1` in the background, exiting on its own when the checks finish or fail. Expected: `ci` green on both runners. On a red check, fix it on the branch and push again (no force-push).
- [ ] **Step 4: Controller merges (squash) after CI is green and the Task 14 review is clean.** `gh pr merge <n> --squash --delete-branch`.
- [ ] **Step 5: Tag.** `git -C CORE switch main && git -C CORE pull --ff-only && git -C CORE tag -a v0.2.0 -m "mira-lab-core v0.2.0 (C1: runtime courses)" && git -C CORE push origin v0.2.0`.
- [ ] **Step 6: Release.** Watch the `release` run with one waiter (`gh run watch <id> --exit-status`). Expected: green. `gh release view v0.2.0 --repo mirastacklabs-ai/mira-lab-core --json assets -q '.assets[].name'` lists 3 tar.gz, 3 SBOMs, `checksums.txt` and `checksums.txt.sigstore.json`. Then `gh release download v0.2.0 -p '*darwin_arm64.tar.gz' -D $S/rel && tar -xzf $S/rel/*.tar.gz -C $S/rel && $S/rel/mira version | head -1` → `v0.2.0`.
- [ ] **Step 7: Module.** `docker --context colima run --rm golang:1.26.11 go list -m github.com/mirastacklabs-ai/mira-lab-core@v0.2.0` → `… v0.2.0`.

## Task 16: Clean workspace (controller)

- [ ] **Step 1: Branches.** `git -C CORE branch -D c1-runtime-courses` if it is still there locally (it was squash-merged). `git worktree list` shows only the main checkout. `git status --porcelain` is empty.
- [ ] **Step 2: Leftovers.** `rm -rf CORE/.superpowers/c1-scratch CORE/bin CORE/dist $HOME/.mira-lab-c1smoke`.
- [ ] **Step 3: VMs and Docker.** `docker --context colima-mira ps -a` shows no `clab-` containers from this work. `colima stop mira` if Task 13 started it. `pgrep -fl 'c1-smoke|until grep|gh pr checks|gh run watch'` is empty.

---

## Not blocking C2

- `course.yaml` is parsed leniently into `labspec.CourseManifest`. C2 adds the F4 fields and turns on `KnownFields(true)`.
- `content/` already carries `teacher/` and `dashboards/`. C2 wires them (`Course.Dashboards`, tutor instructions) through the catalog `Course`.
- Doctor module checks come back from `vm.modules`, and `colima-mira` and the port/DCQCN env defaults move into VM profiles.
- Compute K0 needs: `version:` and `core: ">=0.2.0"` in its `course.yaml`; labs with `telemetry: false` until F5; image refs pinned in its topology files; a `course.tar.gz` release asset for `mira course add compute`.

## Parking lot

- C0 deferred minors handled in this plan: `confirm()` streams (Task 7), `exitCode()` table test (Task 7), the rdma-compat `cli-diff.sh`/`BASE_BIN`/`build.sh` issues (deleted in Task 12), golden-check extras (Task 12), the `go 1.26.11` floor (Task 11).
- Course sources by git URL (not needed while tarballs cover GitHub). Add it only if a course can't publish tarballs.
- Signature or checksum verification of downloaded course tarballs (pairs with the hosted runner, C5).
- `mira course add` with no network: a clearer offline error, plus a cache of the last downloaded tarball.
- amd64 real-lab smoke for core itself (covered by compute K0 for now).
