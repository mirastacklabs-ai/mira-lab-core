# C2: Course Manifest (F4) and Pluggable Telemetry (F5) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A content-only course gets its own tutor (teacher text, server title, `show` allowlist), its own Grafana dashboards fed by a generic host exporter, and a declared VM profile, all from `course.yaml`. Every change is additive: a course that is valid on v0.2.0 loads, verifies and runs unchanged on v0.3.0.

**Architecture:** `labspec.CourseManifest` gains optional F4/F5 fields, validated only when present; absent fields mean exactly the v0.2.0 behaviour. A new `internal/allowlist` package parses and matches `show` patterns (used by `labspec` to validate and by `mcp` to guard). `catalog.Course` carries the resolved teacher text, allowlist, exporters, dashboards and VM needs to `app`, which hands them to the MCP server and the engine's `TelemetryConfig`. `internal/hostexporter` is rewritten as a generic `/proc` + cgroup v2 exporter (its RDMA collectors and copied fixtures are retired), shipped as a multi-arch image that `telemetry.Inject` adds as one sidecar node when a course declares `exporters: [host]`. Core ships one VM profile (`default`) and a thin `mira vm` command around an embedded Colima script.

**Tech Stack:** Go 1.26 (builds pinned to 1.26.11), cobra, MCP go-sdk, standard library only for `/proc` and cgroup parsing (no new modules), Docker buildx (multi-arch image, no QEMU: the Go stage cross-compiles), distroless static base pinned by digest, goreleaser v2.20.5, golangci-lint v2.15.0, Colima, Containerlab on the existing `colima-mira` lab VM (arm64 smoke only).

**Spec:** [../../concept.md](../../concept.md) (§3 F4, F5; §4; §7 C2; §8 "Tutor allowlist widened unsafely", "Course/core version drift"). Format model: [2026-12-25-c1-runtime-courses.md](2026-12-25-c1-runtime-courses.md). Deferred minors: [../handoff.md](../handoff.md). First real course: `/Users/aarvee/repos/github/public/clab-mira-compute/concept.md` (§5 course.yaml, §7 telemetry). Below, `CORE` = `/Users/aarvee/repos/github/public/mira-lab-core`, `RDMA` = `/Users/aarvee/repos/github/public/clab-mira-rdma` (read-only reference, never changed).

## Global Constraints

- **Additive only; compute ships today on v0.2.0, in parallel with C2.** Every change to `course.yaml` or `lab.yaml` is additive. A v0.2.0-valid course (no `teacher`/`vm`/`show_allowlist`/`telemetry` keys, labs with `telemetry: false`) must load, verify and run unchanged on v0.3.0: same lab ids, same container names, same extracted topology, same `state.json` and `progress.json` shapes, same default docker context. Unknown `course.yaml` keys stay ignored (no strict parse). `TestV020CourseUnchanged` (Task 2) and `TestV020CourseRunsUnchanged` (Task 8) pin this. Compute K0 never waits on C2.
- **Containers only. Install nothing on the host.** Every build, test and lint runs through `make DOCKER="docker --context colima" <target>`. Host tools you may use: git, gh, make, shasum, cmp, diff, tar, curl, colima (read-only: `list`, `ssh`), the docker CLI, and the `bin/mira-*` binaries this plan builds.
- **Never modify the Colima `default` profile, and never create, edit or delete a Colima profile.** `default` is for builds and lint only. The one lab run (Task 9) uses the existing `colima-mira` context. `mira vm up` is tested with a stub `colima` only; its first real run is a K0 step that needs the user's go-ahead.
- **Core is standalone; clab-mira-rdma stays untouched**: no edits, branches, tags or runs from its tree, and never its `~/.mira` home. Reading its files at `5a4552a` (golden-check, action SHAs) is fine.
- **Copied goldens stay byte-identical.** `tools/golden-check.sh RDMA 5a4552a` prints `OK` at every gate. The only retirement is `internal/hostexporter/testdata/` (Task 5: its RDMA collectors are deleted, so their fixtures have no consumer); golden-check lists it as retired with that reason. The legacy telemetry path (`swd`) keeps `internal/telemetry/testdata/*.golden` and `internal/topodash/testdata` identical.
- **No new Go modules.** `go list -m all` gains no entry (Decision 7).
- **Course content stays content-only.** Everything a course declares is data in `course.yaml`, `labs/`, `teacher/`, `dashboards/`. No course ever needs Go, a Dockerfile or a core change to use F4/F5.
- **Branch `c2-manifest-telemetry`, cut from `origin/main` at v0.2.0.** One PR. The controller squash-merges after green CI and a clean review, then tags `v0.3.0`.
- **Stage files by name.** Never `git add .`, `-A` or `commit -a`. Every commit: `git commit -s -m "<subject>" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"`. The PR body ends with `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.
- **One background waiter per long job** (Task 9's smoke, Task 10's CI and release watch). It tails the log and exits on `FAIL|ERROR|level=fatal|Traceback|exit [1-9]`, on success, or when the job dies: `until grep -qE "FAIL|ERROR|level=fatal|Traceback|exit [1-9]|^SMOKE OK" "$LOG" || ! pgrep -f c2-smoke.sh >/dev/null; do sleep 30; done`. Never a plain `sleep`.
- **After the lab run:** `docker --context colima-mira ps -a --format '{{.Names}}' | grep '^clab-mira-'` prints nothing.
- **Scratch** goes in `CORE/.superpowers/c2-scratch/` (gitignored; the VM shares only `/Users`). Smoke home: `$HOME/.mira-lab-c2smoke`.
- **Blocked? Report at once and stop** (SendMessage to the orchestrator). Never sleep on a decision.
- **Model routing and parallelism:** Tasks 1–8 go to `sonnet`. Two lanes run in parallel after Task 1: **A** = 2 → 3 → 4 (manifest, catalog, tutor); **B** = 5 → 6 (exporter, telemetry); Task 7 (VM) runs beside them once Task 2 is in. Task 8 joins the lanes. Tasks 4 and 5 get a read-only `qa-reviewer` pass before commit. Escalate to `opus` after two failed fixes of one bug. The orchestrator runs Tasks 9–10.

## Review Focus

1. **A v0.2.0 course changes behaviour on v0.3.0.** No F4/F5 keys must mean: no exporter node, no course dashboards, the legacy telemetry path exactly as v0.2.0, the same default docker context, an unknown key still ignored. Tests: `TestV020CourseUnchanged` (Task 2), `TestInjectLegacyUnchanged` (Task 6), `TestResolveContextCompat` (Task 7), `TestV020CourseRunsUnchanged` (Task 8).
2. **The `show` allowlist widened unsafely.** Shell metacharacters, globs that escape (`/proc/../etc/shadow`), a pattern or argument that runs or writes (`sh`, `timeout`, `pidstat -e`, `-o file`), an absolute command path. Tests: `TestRegistryRefuses`, `TestCourseCannotWiden` (Task 1); `TestCourseManifestRejectsAllowlist` (Task 2); `TestShowUsesCourseAllowlist` (Task 4).
3. **Course text and files escape the course.** `teacher:` or `telemetry.dashboards:` pointing outside the content (`../x`, `/etc/passwd`, a symlink), an oversized teacher file, a dashboard that isn't JSON. Tests: `TestCourseManifestRejectsPaths` (Task 2), `TestOpenResolvesCourseFiles` (Task 3).
4. **Exporter misreads or explodes.** A missing `/proc/pressure` (kernel without PSI), a cgroup v1 host, hundreds of cgroups, a scrape that hangs on sysfs. Expected: the family is absent and `mira_host_source_up{source=…} 0`, never a failed scrape; cgroup series only for container scopes. Tests: `TestCollectMissingPSI`, `TestCollectCgroupScopesOnly`, `TestCollectTimeout` (Task 5).
5. **The VM helper touches a profile it doesn't own.** `mira vm up` against `default`, `mira` or `mira-amd64` (rdma's VMs). Tests: `TestVMScriptDryRun`, `TestVMRefusesForeignProfiles` (Task 7).

---

## Decisions

| # | Decision | Rationale |
|---|---|---|
| 1 | **Manifest, additive.** `course.yaml` keeps the lenient decode (unknown keys ignored, as in v0.2.0). New optional fields, validated only when present: `teacher` (path), `show_allowlist` ([]string), `vm` (`profile`, `memory_gib`, `swap_gib`, `modules`), `telemetry` (`exporters` []string, `dashboards` path). Absent = v0.2.0 behaviour: no course tutor text, core built-in allowlist only, legacy telemetry, no VM needs. Paths are relative, cleaned, inside the content root, no symlinks; `teacher` is a regular file ≤ 64 KiB of UTF-8; `dashboards` is a dir of `*.json` (≤ 64 files, ≤ 1 MiB each, `json.Valid`). `vm.profile` ∈ {`default`}; `memory_gib` 0 or 2–64; `swap_gib` 0–16; `modules` match `^[a-z0-9_]{1,32}$`. `exporters` ⊆ {`host`, `swd`}, no duplicates, non-empty when `telemetry` is given. The `core:` check still runs before field validation, so a course for a newer core says `needs mira-lab-core >=X`, not a field error. | The coordinator's compatibility rule. Lenient decode is what v0.2.0 shipped; making it strict would break a course that carries harmless extra keys. Validating only present fields keeps every v0.2.0 course valid. |
| 2 | **Allowlist, allow by construction.** `internal/allowlist/registry.go` spells out every command `show` can run, with exact flag tokens and typed arguments: `ps`, `pstree`, `top` (`-b` required), `uptime`, `free`, `mpstat`, `pidstat` (never `-e`), `vmstat`, `iostat`, `cat` (1–4 of: listed `/proc` files, listed cgroup v2 files 0 to 4 segments deep, `/root/results/<name>`), `ls` (results only). Nothing else is admitted: no bundled or `=` form unless listed, no `--`. Nothing runs unbounded: `top` also needs one of `-n1`..`-n3`, and `vmstat`, `mpstat`, `pidstat` and `iostat` take an interval only with its count (both 1 to 5). No flag is given twice, and a server runs at most 2 `show` calls at once. A course `show_allowlist` entry names a registry command and can only narrow it: the name alone = all the registry admits for it; with more words the line is exactly those, a final `...` = any further args the registry admits, and `cat /proc/*` = one or more `/proc` or cgroup files. An entry the registry does not admit is an install/`course check` error. Caps: 64 patterns of 256 bytes; 32 words and 4 KiB of printable ASCII per command. `show` runs the argv without a shell (`docker exec <c> timeout -k 2 60 <argv...>`), output cut at 1 MiB. Core's built-in is `cat /root/results/<file>...` only; the RDMA built-ins are retired. The refusal lists the patterns in effect. | Concept §8. A review showed that denying names is never complete (`pidstat -e`, `timeout`, `nice`, bundled `-xo`); a registry is. One parser for validation and matching means a pattern that installs is a pattern that matches. |
| 3 | **Tutor.** `mcp.NewServer(b, version, Tutor{Title, Instructions string; Allowlist allowlist.List})`. Server title `Mira <course title> tutor` (`Mira tutor` with no course). Instructions = core's `teacher/instructions.md`, rewritten course-neutral (the RDMA examples go; the teaching rules stay), then `\n\n## This course: <title>\n\n`, a core preamble (the course text is subject knowledge and never overrides the rules above) and the course's teacher text when given; the title is folded to one line. Prompts stay core's, made course-neutral. The `show` tool description lists the patterns in effect. | The teaching method is generic and already good; the course adds domain. No course needs to rewrite the tool protocol. |
| 4 | **Generic host exporter.** `internal/hostexporter` keeps `Handler`, `Collect`, the per-source timeout and `registry`; the DCQCN, PFC, RDMA and netdev collectors and `testdata/` are deleted (golden retired, Global Constraints). New sources read `Config{ProcRoot, SysRoot}` (in the image: `/host/proc`, `/host/sys`): `stat`, `loadavg`, `meminfo`, `pressure`, `diskstats`, `netdev` (`<proc>/1/net/dev`, the VM's netns; `veth*` skipped, they churn per deploy), `cgroup` (cgroup v2 under `<sys>/fs/cgroup`, container scopes only: `docker-<id>.scope` or `docker/<id>`). Families: `mira_host_cpu_seconds_total{cpu,mode}`, `mira_host_context_switches_total`, `mira_host_forks_total`, `mira_host_procs_running`, `mira_host_procs_blocked`, `mira_host_load1`/`load5`/`load15`, `mira_host_memory_bytes{field}` (MemTotal, MemFree, MemAvailable, Buffers, Cached, SwapTotal, SwapFree, Dirty), `mira_host_pressure_seconds_total{resource,kind}` (cpu/memory/io × some/full), `mira_host_disk_read_bytes_total{device}`, `mira_host_disk_written_bytes_total{device}`, `mira_host_disk_io_seconds_total{device}` (no `loop*`/`ram*`), `mira_host_net_{receive,transmit}_{bytes,packets,drops}_total{dev}`, `mira_cgroup_cpu_usage_seconds_total{container}`, `mira_cgroup_cpu_throttled_seconds_total{container}`, `mira_cgroup_memory_bytes{container}`, `mira_cgroup_pressure_seconds_total{container,resource,kind}`, `mira_host_source_up{source}`. `container` = the first 12 hex of the id. Listens on `:9102`. | Concept F5 (CPU, mem, PSI, disk, net) plus compute §7 (run queue, context switches, load, PSI cpu, CPU per cgroup). One sidecar reading the VM's `/proc` sees every lab node, because containers share the VM kernel; course images need nothing. Own `mira_` names avoid a false promise of node_exporter compatibility. |
| 5 | **Exporter image and injection.** Image `ghcr.io/mirastacklabs-ai/mira-host-exporter`, built from `cmd/mira-host-exporter/Dockerfile` (golang 1.26.11 build stage on `$BUILDPLATFORM`, distroless `static-debian12:nonroot` final stage, both pinned by digest), pushed by `release.yml` for linux/amd64 + linux/arm64 as `:<semver>`, cosign-signed by digest and verified; `:latest` is then pointed at that digest, for tags without `-` only (never a prerelease). Ref: `MIRA_HOST_EXPORTER_IMAGE` if set, else `:<release tag>` for a release build, else `:latest`. `telemetry.Options.Exporters`: nil = legacy (the v0.2.0 path: image-name targets, topodash, `WithPortSpeed`; the one change is that a topology without `defaults.kind` now gets `kind: linux` on the appended nodes, which fixes a v0.2.0 deploy failure); `host` appends node `mira-host-exporter` (binds `/proc:/host/proc:ro`, `/sys:/host/sys:ro`) and scrape job `host`; `swd` = the legacy targets and topodash. Course dashboards are copied as is (no `WithPortSpeed` unless `swd`). | The exporter must exist as a linux image for both arches, and core is the only place that can build it. A sidecar keeps the course content-only. `nil` = legacy is what keeps v0.2.0 courses running and the copied goldens unchanged. |
| 6 | **VM profiles.** Core ships one profile, `default`: stock Colima Ubuntu kernel (cgroup v2), sysctls `kernel.perf_event_paranoid=1` and `kernel.kptr_restrict=0`, sizes arm64 `vz` 4 CPU / 8 GiB / 40 GiB and amd64 `qemu` 4 / 8 / 40. `vm/colima/mira-lab-vm.sh` (embedded in `mira`, adapted from RDMA's `mira-vm.sh` without the kernel pin) does `up`, `status` and `down`, raising memory to the largest `memory_gib`, creating a swapfile of the largest `swap_gib`, and loading the union of `modules` over the installed courses. Its profiles are `mira-lab` (arm64) and `mira-lab-amd64`; it refuses `default`, `mira` and `mira-amd64`. `mira vm up`, `mira vm status` and `mira vm down` (flags `--arch aarch64` or `--arch x86_64`, `--dry-run`) writes the script to a temp file and runs it with bash. **Default docker context (compat):** flag → `MIRA_DOCKER_CONTEXT` → `colima-mira-lab[-amd64]` if that docker context exists → `colima-mira[-amd64]` (v0.2.0). `mira doctor` (in the VM) adds `kernel.module.<m>` and `vm.memory`/`vm.swap` rows for the current course's `vm`. Grafana ports: `colima-mira-lab` 13010, `colima-mira-lab-amd64` 13011. | Concept F4 and compute §9 (perf needs `perf_event_paranoid`). Own profile names keep core away from rdma's VMs. The context fallback keeps today's compute setup (rdma's `colima-mira`) working, so K0 is unaffected. Separate Grafana ports let an rdma lab and a core lab run at once. |
| 7 | **No new modules.** `/proc` and cgroup parsing use the standard library; the image's base layers are not Go modules. | Global Constraints. |
| 8 | **Deferred minors (handoff).** Fixed here: semver prerelease numeric/leading-zero rules (Task 1); catalog restore message, `TestAddURL` `?query#frag`, `cleanName` only on installed paths, a test of the body deadline (Task 3); a panel/MCP started with no course reporting a broken course instead of the restart message (Task 4); `docs-ref-check`/`notices-check` false failure on staged files, and `gen-docs` removing pages it no longer writes (Task 8). Parked: the home guard's symlinked-ancestor case (no rdma data at risk), and the container-name collision `a`+`b-c` vs `a-b`+`c` (harmless). Closed: the embedded-course `ValidName` check (done in `077752c`). | Each fix sits in the task that already edits that file. |

### Public API changes (additive)

```go
// package labspec
type CourseManifest struct {
    ID, Title, Version, Core string
    Requires      []string
    Teacher       string           `yaml:"teacher"`        // "" = none
    ShowAllowlist []string         `yaml:"show_allowlist"` // nil = core built-ins only
    VM            *VMNeeds         `yaml:"vm"`             // nil = no needs
    Telemetry     *CourseTelemetry `yaml:"telemetry"`      // nil = legacy telemetry (v0.2.0)
}
type VMNeeds struct { Profile string; MemoryGiB, SwapGiB int; Modules []string } // yaml: profile, memory_gib, swap_gib, modules
type CourseTelemetry struct { Exporters []string; Dashboards string }        // yaml: exporters, dashboards
var VMProfiles = []string{"default"}

// package app
type Course struct { /* C1 fields unchanged */
    Content fs.FS // optional course root (course.yaml, teacher/, dashboards/) of an embedded course; nil = C1 behaviour
}
```

---

## Task 0: Preflight and branch (CORE, no commits)

- [ ] **Step 1: Preflight.** Report every gap in one message: `colima list` (`default` and `mira` exist; record whether `mira` is Running as `$VM_WAS_RUNNING`), `docker context ls` (`colima`, `colima-mira`), `gh auth status` (push to `mirastacklabs-ai/mira-lab-core`, `write:packages`), `git status --porcelain` (empty apart from this plan), `git tag -l v0.2.0`, `test ! -e $HOME/.mira-lab-c2smoke`.
- [ ] **Step 2: Branch.** `git fetch origin && git switch c2-manifest-telemetry && git rebase origin/main` (the branch holds only this plan).
- [ ] **Step 3: Baselines.** `make DOCKER="docker --context colima" go-test` → all `ok`. `tools/golden-check.sh RDMA 5a4552a` → `OK`. Save `go list -m all` (via the C1 command) to `$S/golist-base.txt`.

## Task 1: `internal/allowlist` and semver minors

**Files:** Create `internal/allowlist/{allowlist.go,registry.go,allowlist_test.go}`. Modify `internal/semver/semver.go`, `internal/semver/semver_test.go`.

**Interfaces:**

```go
type Pattern struct{ /* words */ }
type List []Pattern
type ArgKind int                                // NoArg, Int, Word, Unit, ProcFile, ResultsFile, ...
type Spec struct{ Flags map[string]ArgKind; Pos ArgKind; MinPos, MaxPos int; Required []string }
func ParsePattern(entry string) (Pattern, error) // Decision 2
func Parse(entries []string) (List, error)       // errors.Join of "show_allowlist[i] %q: <why>"
func (l List) Match(argv []string) bool
func (l List) Strings() []string
var Builtin List // cat /root/results/<file>...
```

- [ ] **Step 1: Failing tests.** `TestRegistryRefuses` (`pidstat -e sh`, `timeout 1 rm x`, `nice ps`, `python3.12 -m http.server`, `busybox rm x`, `sort -mo /tmp/x`, `ps -xo f`, `tar --to-command=sh`, `cat /proc/kcore|kmsg|kallsyms`, `cat /proc/1/environ`, `cat /proc/1/root/etc/shadow`, `cat /root/results/../x`, `ps -- -e`, non-ASCII, 33 words, a 5 KiB word, `cat /sys/fs/cgroup/../../etc/x`), `TestRegistryAdmits` (`ps -ef`, `ps -eo pid,ppid,stat,cmd`, `pstree -p 1`, `top -b -n1`, `mpstat -P ALL 1 1`, `pidstat -u 1 3`, `cat /proc/loadavg /proc/1/status`, `cat /sys/fs/cgroup/lab/cpu.stat`, `cat /root/results/answer.txt`), `TestCourseCannotWiden`, `TestBuiltin`. `TestParse` semver additions: `1.2.3-01` error, `1.2.3--5` ok and alphanumeric (`1.2.3--5 > 1.2.3-9`), build metadata dot-separated and non-empty.
- [ ] **Step 2: Run** `make DOCKER="docker --context colima" go-test PKG='./internal/allowlist ./internal/semver'`. Expected: FAIL (`undefined: registry`, semver cases).
- [ ] **Step 3: Implement** both.
- [ ] **Step 4: Run** the same plus `go-lint`. Expected: `ok`, 0 issues.
- [ ] **Step 5: Commit** the four files: `allowlist: show patterns for course tutors; semver: prerelease rules`.

## Task 2: `labspec`: F4/F5 fields (additive), fixtures, the v0.2.0 compat test

**Files:** Modify `labspec/course.go`, `labspec/course_test.go`. Create `testdata/courses/hostonly/` (`course.yaml` with every new field; `teacher/instructions.md`; `dashboards/cpu-overview.json`; `labs/m1-observe/` with `lab.yaml` (`telemetry` unset = on), README, teacher.md, solution.md, `m1-observe.clab.yml` with one `alpine:3.21` node `n1`), `testdata/courses/v020/` (a v0.2.0-shaped course: `id`, `title`, `version`, `core: ">=0.2.0"`, `requires: []`, plus an unknown key `x-notes: kept for compat`; lab `m1-hello` with `telemetry: false`, copied from alpha's), and update `testdata/courses/README.md`.

**Interfaces:** the labspec block in "Public API changes". `LoadCourseManifest(fsys)` keeps its signature; validation of `teacher`/`dashboards` paths needs `fsys`, so it stays one call. New helper `(m *CourseManifest) Exporters() []string` (nil when `Telemetry` is nil).

- [ ] **Step 1: Failing tests.**
  - `TestLoadCourseManifestHostOnly`: hostonly → `Teacher == "teacher/instructions.md"`, `ShowAllowlist` has 7 entries, `VM.Profile == "default"`, `Telemetry.Exporters == ["host"]`, `Telemetry.Dashboards == "dashboards"` (cleaned).
  - `TestV020CourseUnchanged`: v020 → no error; `Teacher == ""`, `ShowAllowlist == nil`, `VM == nil`, `Telemetry == nil`; `LoadCourse` labs equal (by `reflect.DeepEqual` on `Manifest`) to what the v0.2.0 parse yields, with `TelemetryEnabled() == false`. Same for `alpha` (it carries `vm` and `show_allowlist: ["ps"]`, both valid).
  - `TestCourseManifestRejectsPaths` (`fstest.MapFS`): `teacher: ../x`, `teacher: /etc/passwd`, `teacher: teacher/missing.md`, a 65 KiB teacher, `dashboards: ../d`, a dashboard `bad.json` with `{` → each error names the field.
  - `TestCourseManifestRejectsAllowlist`: `show_allowlist: ["sh -c id"]` → error contains `show_allowlist[0]`.
  - `TestCourseManifestRejectsVMAndTelemetry` table: `profile: big`, `memory_gib: 1`, `swap_gib: 17`, `modules: ["Bad-Mod"]`, `exporters: []`, `exporters: [host, host]`, `exporters: [prom]`.
  - `TestCoreCheckedBeforeFields`: `core: ">=99.0.0"` with `exporters: [future]` → `LoadCourseManifest` returns a non-nil manifest with the C1 fields filled and an error for which `errors.As(err, new(*FieldError))` holds (`type FieldError struct{ Err error }` wraps every F4/F5 problem; C1 field problems stay plain errors). Task 3's catalog checks `core:` before it looks at a `*FieldError`.
- [ ] **Step 2: Run** `make … go-test PKG=./labspec`. Expected: FAIL.
- [ ] **Step 3: Implement** and write the fixtures. The hostonly allowlist is the compute K0 list: `["ps", "pstree", "top -b -n1", "cat /proc/*", "uptime", "pidstat", "mpstat"]`.
- [ ] **Step 4: Run** `make … go-test go-lint` and `tools/golden-check.sh RDMA 5a4552a`. Expected: `ok`, `OK`.
- [ ] **Step 5: Commit** `labspec/course.go labspec/course_test.go testdata/courses`: `labspec: optional teacher, show_allowlist, vm and telemetry in course.yaml (additive)`.

## Task 3: `catalog`: resolved course files, `mira course check`, catalog minors

**Files:** Modify `internal/catalog/catalog.go`, `install.go`, `extract.go`, `catalog_test.go`, `install_test.go`, `app/course.go`, `app/catalog.go` (embedded `Content`), `app/app.go` (`Course.Content`), `app/course_test.go`.

**Interfaces:**

```go
// catalog.Course gains (zero values = v0.2.0 behaviour)
Teacher    string         // the teacher text, "" = none
Allowlist  allowlist.List // course patterns (Builtin is added by mcp)
Exporters  []string       // nil = legacy telemetry
Dashboards fs.FS          // existing field, now also set for installed courses: os.DirFS(content/<telemetry.dashboards>); embedded: Content's, else app.Course.Dashboards
VM         *labspec.VMNeeds
// Check validates a course source exactly as Add would and installs nothing.
func (i Installer) Check(ctx context.Context, src Source) (*Course, error)
// Installer gains BodyTimeout time.Duration (0 = 10 min), for the test of the download deadline.
```

`mira course check <source>` prints `OK <id> <version>: N labs, teacher yes|no, allowlist K, exporters host|legacy, dashboards D` and exits 0, or the errors and exits 2. It needs no `MIRA_LAB_HOME` (stages in a temp dir).

- [ ] **Step 1: Failing tests.**
  - `TestOpenResolvesCourseFiles`: hostonly installed by copy → `Teacher` starts with the fixture's first line, `Allowlist.Strings()` has 7 entries, `Exporters == ["host"]`, `fs.ReadFile(Dashboards, "cpu-overview.json")` ok. A teacher file replaced by a symlink after install → `Err` set, course listed as broken.
  - `TestOpenV020Course`: v020 → `Teacher == ""`, `Allowlist == nil`, `Exporters == nil`, `Dashboards == nil`, `VM == nil`.
  - `TestAddRejectsIncompatibleCoreFirst`: a course with `core: ">=99.0.0"` and `exporters: [future]` → error starts `… needs mira-lab-core >=99.0.0`.
  - `TestCheckInstallsNothing`: `Check` on hostonly (dir and tarball) → ok; `courses/` doesn't exist afterwards. `TestCourseCheckCommand` (app): `course check ../testdata/courses/hostonly` → exit 0, line `OK hostonly 0.1.0: 1 lab, teacher yes, allowlist 7, exporters host, dashboards 1`; `course check ../testdata/courses/badmatch` → exit 2.
  - Minors: `TestAddURL` uses `…/c.tar.gz?token=s3cret#frag` and asserts `s3cret` appears in no output or error; `TestAddBodyDeadline` (`BodyTimeout: 50ms`, a server that stalls) → error contains `deadline`; `TestAddTarIgnoresColonOutsideAllowlist` (`docs/a:b` in the tarball) → installs; the restore-failure message no longer names a `.old-*` path that the next add sweeps (it names the kept `content/`).
  - `TestRunEmbeddedContent` (app): `Course{ID:"fix", Labs:…, Content: fstest.MapFS{course.yaml with id fix + teacher}}` → the catalog course has `Teacher` set; `Content` with `id: other` → exit 2 `app.Course.Content: id "other" does not match "fix"`.
- [ ] **Step 2: Run** `make … go-test PKG='./internal/catalog ./app'`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make … go-test go-lint go-vet-darwin`. Expected: `ok`.
- [ ] **Step 5: Commit** the files: `catalog: teacher, allowlist, exporters, dashboards and vm per course; mira course check`.

## Task 4: MCP tutor per course

**Files:** Modify `internal/mcp/server.go`, `guard.go`, `tools.go`, `prompts.go`, `teacher/instructions.md`, `teacher/prompts/{start,quiz}.md`, `guard_test.go`, `server_test.go`, `app/mcp.go`, `app/binding.go`, `app/app_test.go`.

**Interfaces:**

```go
type Tutor struct {
    Title        string         // course title; "" = no course
    Instructions string         // course teacher text; "" = none
    Allowlist    allowlist.List // course patterns; Builtin is always added
}
func NewServer(b Backend, version string, t Tutor) *mcp.Server
func ParseReadOnly(cmd string, l allowlist.List) ([]string, error) // safeChars, Fields, then (l + Builtin).Match; no shell runs it
```

- [ ] **Step 1: Failing tests.**
  - `TestServerTitleAndInstructions`: `Tutor{Title:"Linux Compute", Instructions:"Teach CFS."}` → `initialize` result title `Mira Linux Compute tutor`; instructions contain `## This course: Linux Compute` then `Teach CFS.`; `Tutor{}` → title `Mira tutor`, no `## This course`.
  - `TestCoreTeacherTextIsNeutral`: `instructions()` and every prompt file contain none of `RDMA`, `RoCE`, `PFC`, `DCQCN`, `InfiniBand`, `fabric`, `mira-cli`.
  - `TestShowUsesCourseAllowlist` (fake Backend): with hostonly's patterns, `show {node:n1, cmd:"ps -ef"}` reaches `Exec` with `["ps","-ef"]`; `rdma statistic show`, `sh -c id`, `cat /etc/shadow`, `ps -ef | head` → error text equals the new `ErrNotReadOnly` and `Exec` isn't called; `cat /root/results/x` reaches `Exec` with no course patterns.
  - `TestParseReadOnly` (updated): the RDMA rows become refusals; the metacharacter rows keep their assertions.
  - `TestMCPServesCourseTutor` (app): hostonly installed; `mcp --course hostonly` `initialize` → title `Mira Host Only Test Course tutor`.
  - Minor: `TestMCPNoCourseThenBrokenCourse`: start with no course, then make `current` name a broken course → the next tool call says `restart mira mcp`, not the course's error.
- [ ] **Step 2: Run** `make … go-test PKG='./internal/mcp ./app'`. Expected: FAIL.
- [ ] **Step 3: Implement.** Rewrite `instructions.md` course-neutral (rule 9 becomes "Be honest about what the lab models: read the README's `What's real vs modelled` section"). `app/mcp.go` builds `Tutor` from the bound `catalog.Course`.
- [ ] **Step 4: Run** `make … go-test go-lint`. Expected: `ok`. Dispatch `qa-reviewer` on `internal/allowlist` + `internal/mcp/guard.go` + `tools.go` (Review Focus 2). Fix P0/P1.
- [ ] **Step 5: Commit** the files: `mcp: course tutor text, title and show allowlist; core teacher text course-neutral`.

## Task 5: Generic host exporter, image, golden retirement

**Files:** Rewrite `internal/hostexporter/exporter.go` (keep `metrics.go`), `exporter_test.go`; delete `internal/hostexporter/testdata/` (`git rm -r`) and create new fixtures `internal/hostexporter/testdata/{proc,sys}/` plus `golden.txt`. Modify `cmd/mira-host-exporter/main.go` (flags `--listen :9102`, `--proc /proc`, `--sys /sys`, `--timeout`; the RDMA flags go). Create `cmd/mira-host-exporter/Dockerfile`, `.dockerignore`. Modify `tools/golden-check.sh` (a `retired=(hostexporter)` list, with the reason in a comment, skipped by both loops), `Makefile` (`host-exporter-image`: `$(DOCKER) build -f cmd/mira-host-exporter/Dockerfile --build-arg VERSION=$(VERSION) -t $(HOST_EXPORTER_IMAGE) .`, default `mira-host-exporter:dev`), `.github/workflows/ci.yml` (a `docker buildx build --platform linux/amd64,linux/arm64` job without push), `.github/workflows/release.yml` (job `image` after publish: buildx with RDMA's pinned `setup-buildx`/`login`/`build-push` action SHAs, push `:<semver>`, `cosign sign` by digest, verify that `imagetools inspect` lists both platforms, then tag `:latest` (tags without `-` only); `permissions: packages: write`).

**Interfaces:**

```go
type Config struct{ ProcRoot, SysRoot string; Timeout time.Duration } // DefaultConfig: /host/proc, /host/sys, 1s
func Handler(c Config) http.Handler                                   // unchanged contract: GET/HEAD /metrics, else 404
func Collect(ctx context.Context, c Config) []byte                     // sources: stat loadavg meminfo pressure diskstats netdev cgroup
```

- [ ] **Step 1: Failing tests** (fixtures copied from a real Colima VM by hand, trimmed: 2 CPUs, one disk `vda`, one `loop0`, `eth0` + `lo`, two docker scopes and one `user.slice`).
  - `TestCollectGolden`: `Collect` on the fixtures equals `testdata/golden.txt` (the package's own golden; `-update` flag local to the package).
  - `TestCollectFamilies`: output has every family of Decision 4 with `# TYPE` (counter for `_total`, gauge otherwise).
  - `TestCollectMissingPSI`: no `proc/pressure` → no `mira_host_pressure_seconds_total`, `mira_host_source_up{source="pressure"} 0`, every other source `1`.
  - `TestCollectCgroupScopesOnly`: `user.slice` has no series; containers are labelled with 12 hex chars; a cgroup v1 layout (no `cgroup.controllers`) → `source_up{source="cgroup"} 0`.
  - `TestCollectTimeout`: a `ProcRoot` whose `stat` is a FIFO nobody writes → `Collect` returns within `Timeout + 200ms` with `source_up{source="stat"} 0`.
  - `TestDiskSkipsLoopAndRam`.
- [ ] **Step 2: Run** `make … go-test PKG=./internal/hostexporter`. Expected: FAIL.
- [ ] **Step 3: Implement**, then the Dockerfile (pin both bases by digest from `docker buildx imagetools inspect`), the Makefile target, golden-check and workflows.
- [ ] **Step 4: Run** `make … go-test go-lint lint-actions lint-sh`, `tools/golden-check.sh RDMA 5a4552a` (expected `OK`, with fewer files: note the new count), and `make DOCKER="docker --context colima" VERSION=v0.3.0-rc.0 host-exporter-image` then `docker --context colima run --rm -v /proc:/host/proc:ro -v /sys:/host/sys:ro -p 127.0.0.1:19102:9102 -d --name c2-hx mira-host-exporter:dev && sleep 2 && curl -s 127.0.0.1:19102/metrics | grep -c '^mira_host_' ; docker --context colima rm -f c2-hx`. Expected: a count > 30. (A port published in the `colima` VM is forwarded to the Mac.) Dispatch `qa-reviewer` on the package (Review Focus 4). Fix P0/P1.
- [ ] **Step 5: Commit** the files plus the staged deletion: `hostexporter: generic /proc and cgroup v2 exporter; multi-arch image; retire RDMA collectors`.

## Task 6: Pluggable telemetry in the engine

**Files:** Modify `internal/telemetry/telemetry.go`, `telemetry_test.go` (new tests only), `internal/lab/engine.go` (`TelemetryConfig.Exporters`, `HostExporterImage`), `internal/lab/telemetry_test.go` (new tests only), `app/engine.go`, `app/envdoc.go` (`MIRA_HOST_EXPORTER_IMAGE`).

**Interfaces:**

```go
// telemetry
type Options struct{ /* unchanged */ Exporters []string; HostImage string } // nil Exporters = legacy (v0.2.0) path
const HostNode = "mira-host-exporter"
func HostExporterImage(version string, getenv func(string) string) string // Decision 5
// Port: colima-mira-lab 13010, colima-mira-lab-amd64 13011 (others unchanged)
// lab
type TelemetryConfig struct{ /* unchanged */ Exporters []string; HostImage string }
```

`Inject` with `host`: reject a topology node named `mira-host-exporter`; append it after `vm`/`grafana` with `image`, `binds` (`/proc:/host/proc:ro`, `/sys:/host/sys:ro`); scrape job `host` → `clab-<lab>-mira-host-exporter:9102`. Without `swd`, no image-name scan, no topodash, no `WithPortSpeed`, and no "no mira-switch or mira-host nodes" warning. `Engine.inject` skips its default topodash generator unless the exporters are nil or contain `swd`.

- [ ] **Step 1: Failing tests.**
  - `TestInjectLegacyUnchanged`: `Exporters: nil` on `testdata/labs/m3-pfc-lossless` → every written file equals the copied `*.golden` (the existing `TestGolden` stays green as well).
  - `TestInjectHost`: hostonly's topology, `Exporters: ["host"]`, `HostImage: "r/x:1"`, course `Dashboards` → topology has node `mira-host-exporter` with `image: r/x:1` and both binds; `scrape.yml` has `job_name: host` and target `clab-mira-hostonly-m1-observe-mira-host-exporter:9102`; `grafana/dashboards/` holds `cpu-overview.json` byte-identical and no `topology.json`; `Warnings` is empty.
  - `TestInjectHostAndSwd`: both jobs present.
  - `TestHostExporterImage` table: env set → env; `v0.3.0` → `ghcr.io/mirastacklabs-ai/mira-host-exporter:0.3.0`; `dev`, `v0.3.0-2-gabc`, a snapshot → `…:latest`.
  - `TestPort`: new rows for 13010 and 13011; old rows unchanged.
  - `TestStartHostOnlyInjectsExporter` (engine, fake clab): `Engine{Telemetry: {Enabled: true, Exporters: ["host"], …}}` starting hostonly's lab → the deployed topology has the exporter node; with the v020 lab (`telemetry: false`) → the deployed topology is byte-identical to the source.
- [ ] **Step 2: Run** `make … go-test PKG='./internal/telemetry ./internal/lab'`. Expected: FAIL.
- [ ] **Step 3: Implement.** `app/engine.go` sets `Exporters`, `Dashboards` from `catalog.Course` and `HostImage` from `HostExporterImage(coreVersion(o.Build.withDefaults(), readBuildInfo), os.Getenv)`: the core version, since `o.Build.Version` is the course's in a course binary.
- [ ] **Step 4: Run** `make … go-test go-lint` and `tools/golden-check.sh RDMA 5a4552a`. Expected: `ok`, `OK`.
- [ ] **Step 5: Commit** the files: `telemetry: per-course exporters (host, swd) and course dashboards; legacy path unchanged`.

## Task 7: VM profiles: `mira vm`, doctor rows, docker context fallback

**Files:** Create `internal/vmprofile/{vmprofile.go,mira-lab-vm.sh,vmprofile_test.go}` (the script is the single source, `//go:embed`), `vm/colima/README.md` (user doc, links the script), `app/vm.go`, `app/vm_test.go`. Modify `internal/runner/runner.go` (`ResolveContext` gains `exists func(string) bool`), `internal/runner/runner_test.go` (new cases), `internal/doctor/doctor.go` (`ChecksFor(needs *labspec.VMNeeds) []Check`; `Checks()` = `ChecksFor(nil)`, unchanged), `internal/doctor/checks.go`, `internal/doctor/checks_test.go`, `app/app.go` (doctor uses the current course's `VM`), `app/envdoc.go` (`MIRA_DOCKER_CONTEXT` default text).

**Interfaces:**

```go
// vmprofile
type Plan struct{ Profile, Arch, VMType string; CPU, MemoryGiB, DiskGiB, SwapGiB int; Modules []string; Sysctls map[string]string }
func Resolve(profile, arch string, needs []*labspec.VMNeeds) (Plan, error) // max memory/swap, union of modules; arch aarch64|x86_64
func (p Plan) Env() []string                                              // MIRA_VM_PROFILE, MIRA_VM_CPU, … for the script
var Script []byte                                                         // embedded mira-lab-vm.sh
// runner
func ResolveContext(flag string, getenv func(string) string, goos string, exists func(string) bool) string
```

`mira vm up|status|down [--arch] [--dry-run]`: needs = the `VM` of every installed course; `--dry-run` prints the plan and the script's commands (`MIRA_VM_DRY_RUN=1`) without running colima.

- [ ] **Step 1: Failing tests.**
  - `TestResolvePlan`: two courses `{memory_gib: 6, modules: [sch_netem]}` and `{swap_gib: 2, modules: [sch_netem, br_netfilter]}` → arm64 `mira-lab`, `vz`, 4 CPU, 8 GiB (the profile floor wins over 6), swap 2, modules `[br_netfilter sch_netem]`, sysctls `kernel.perf_event_paranoid=1`, `kernel.kptr_restrict=0`; `x86_64` → `mira-lab-amd64`, `qemu`.
  - `TestVMScriptDryRun`: run `bash` on `Script` with `MIRA_VM_DRY_RUN=1`, the plan's env, and a `PATH` whose `colima` and `docker` are stubs that append their args to a log → the log has `colima start -p mira-lab --cpu 4 --memory 8 --disk 40 --vm-type vz --arch aarch64` and the provisioning `colima ssh -p mira-lab -- sudo …` lines (modules-load, sysctl.d, swapfile); no line has `-p default`, `-p mira` (followed by a space) or `-p mira-amd64`.
  - `TestVMRefusesForeignProfiles`: `MIRA_VM_PROFILE` = `default`, `mira`, `mira-amd64` → exit 2, stderr `refusing to use`.
  - `TestResolveContextCompat` table: flag → flag; env → env; darwin, `exists("colima-mira-lab") == false` → `colima-mira` (v0.2.0); true → `colima-mira-lab`; `MIRA_ARCH=x86_64` → `colima-mira-lab-amd64` / `colima-mira-amd64`; linux → `""`.
  - `TestChecksForVMNeeds` (fake probe): needs `{memory_gib: 8, modules: [sch_netem]}` → rows `kernel.module.sch_netem` (Pass when `/sys/module/sch_netem` exists, else Fail with fix `mira vm up`), `vm.memory` (Warn under 8 GiB × 0.94); `ChecksFor(nil)` equals `Checks()` (C1 doctor output unchanged, goldens identical).
  - `TestVMDryRunCommand` (app): hostonly installed → `vm up --dry-run` prints `profile mira-lab (aarch64, vz): 4 CPU, 8 GiB, swap 0 GiB, disk 40 GiB; modules: none`.
- [ ] **Step 2: Run** `make … go-test PKG='./internal/vmprofile ./internal/runner ./internal/doctor ./app'`. Expected: FAIL.
- [ ] **Step 3: Implement.** The script adapts RDMA's `mira-vm.sh` (context save/restore, `running`/`exists`, the profile refusal) without the kernel block. `app/catalog.go`'s `dockerContextFor` passes `exists` = `docker context inspect <name>` exit 0 (1 s timeout).
- [ ] **Step 4: Run** `make … go-test go-lint go-vet-darwin lint-sh` and `tools/golden-check.sh RDMA 5a4552a`. Expected: `ok`, `OK`.
- [ ] **Step 5: Commit** the files: `vm: core's default profile and mira vm (mira-lab VMs); doctor rows from vm needs; context fallback keeps colima-mira`.

## Task 8: Exit tests, CLI goldens, docs

**Files:** Create `app/c2_exit_test.go`. Modify `app/cli_golden_test.go` and `app/testdata/cli/*.golden` (root help gains `vm`; `course.help` gains `check`; help texts of `--context`), `app/gendocs.go` (remove `*.md` it no longer writes), `app/gendocs_test.go`, `Makefile` (`docs-ref-check`/`notices-check`: `git diff --exit-code HEAD -- <path>` plus untracked check, so staged files pass), `docs/reference/{cli.md,env.md}` (generated), `README.md` (status C2/v0.3.0; "Writing a course" section = the K0 contract below; host metrics table from Decision 4; the RDMA-defaults ledger: tutor, guard, title, host exporter and VM rows retired, topodash/swd and port/DCQCN variables now live only under `exporters: [swd]`, panel branding stays C3), `concept.md` (§4: the additive rule, `vm.profile: default` with core's `mira-lab` VMs, the `show_allowlist` pattern syntax, `exporters: host | swd`; custom images parked), `CLAUDE.md` (the retired-golden rule; stays under 100 lines), `docs/handoff.md` (C2 status, parked minors).

- [ ] **Step 1: Failing tests.**
  - `TestHostOnlyCourse` (the C2 exit test, no docker): `course add ../testdata/courses/hostonly`; `mcp` `initialize` → title and `## This course` text; `tools/call show {cmd:"ps -ef"}` with no lab → `no active lab` (the guard passed), `{cmd:"rm -rf /"}` → the `ErrNotReadOnly` text; an engine Start on `hostonly/m1` with a fake clab and telemetry on → the deployed topology has `mira-host-exporter`, the Grafana dashboards dir has `cpu-overview.json` and no `topology.json`.
  - `TestV020CourseRunsUnchanged`: `course add ../testdata/courses/v020` → `Installed v020 0.1.0 (1 lab)`; `lab list --json`, `course --course v020 --json` and the fake-clab Start's `state.json` (`name == "mira-v020-m1-hello"`, `course == "v020"`) equal the expectations written from v0.2.0's behaviour; the deployed topology is byte-identical to the fixture; `ResolveContext` with no `colima-mira-lab` context → `colima-mira`.
  - `TestGenDocsRemovesStalePages`: a stray `docs/reference/old.md` is removed by `gen-docs`.
- [ ] **Step 2: Run** `make … go-test PKG=./app`. Expected: FAIL, then regenerate the goldens with the C1 `-update` command and read each diff by hand (only `vm`, `check` and the `--context` text change).
- [ ] **Step 3: Implement**, `make … docs-ref`, edit the docs.
- [ ] **Step 4: Run** `make … go-test go-lint lint docs-ref-check notices-check spdx-check` and `tools/golden-check.sh RDMA 5a4552a`. Expected: all exit 0, `OK`.
- [ ] **Step 5: Commit** the files: `test: host-only course and v0.2.0 compat exit tests; docs: C2 course contract`.

## Task 9: Gate and real-lab smoke, arm64 (orchestrator)

**Files:** none committed. `$S/c2-smoke.sh`, log `$S/c2-smoke.log`.

- [ ] **Step 1: Gate.** `make DOCKER="docker --context colima" lint lint-actions spdx-check go-test go-lint go-vet-darwin go-build docs-ref-check notices-check && tools/golden-check.sh RDMA 5a4552a`. `go list -m all` equals `$S/golist-base.txt`. Dispatch `qa-reviewer` on `git diff origin/main` against the five Review Focus items; P0/P1 go back to the owning task.
- [ ] **Step 2: Image into the lab VM.** Build on `colima` (Task 5's target, `HOST_EXPORTER_IMAGE=mira-host-exporter:c2-smoke`), then `docker --context colima save mira-host-exporter:c2-smoke | docker --context colima-mira load`. If `$VM_WAS_RUNNING` is false, `colima start mira` (start only).
- [ ] **Step 3: Smoke in the background, one waiter.** `set -euo pipefail`, `MIRA_LAB_HOME=$HOME/.mira-lab-c2smoke`, `MIRA_DOCKER_CONTEXT=colima-mira`, `MIRA_HOST_EXPORTER_IMAGE=mira-host-exporter:c2-smoke`, `M=bin/mira-darwin-arm64`:
  1. Compat: `gh release download v0.2.0 -p '*darwin_arm64.tar.gz'` into `$S/v020`; with a second home, `$S/v020/mira course add testdata/courses/v020` and `$S/v020/mira lab list --all --json > $S/old.json`; the same with `$M` → `$S/new.json`; `diff $S/old.json $S/new.json` is empty. Then `$M lab verify v020/m1` → `PASS`.
  2. `$M course add testdata/courses/hostonly`, `$M lab start hostonly/m1`.
  3. Grafana: `curl -sf http://127.0.0.1:13000/api/search?query=` lists the fixture's dashboard title; the datasource proxy query `mira_host_load1` and `mira_cgroup_cpu_usage_seconds_total` return non-empty `result` arrays (retry up to 20 s).
  4. Tutor: pipe `initialize`, `notifications/initialized` and `tools/call show {node:"n1", cmd:"cat /proc/loadavg"}` frames into `$M mcp`; the reply has three numbers; `{cmd:"sh -c id"}` is refused.
  5. `$M lab stop`, `echo "SMOKE OK"`.
- [ ] **Step 4: Tear down.** No `clab-mira-` containers; `docker --context colima-mira rmi mira-host-exporter:c2-smoke`; `pgrep -f c2-smoke.sh` empty; `rm -rf $HOME/.mira-lab-c2smoke $S/v020 bin`; `colima stop mira` only if this task started it. On FAIL, fix in the owning task and rerun from Step 2.

## Task 10: PR, merge, tag v0.3.0, release, clean-up (controller)

- [ ] **Step 1: PR.** `git push -u origin c2-manifest-telemetry`; `gh pr create --title "C2: course manifest (F4) and pluggable telemetry (F5)"`. Body: Decisions 1–8 one line each, the API additions, the gate and smoke evidence (the compat diff included), the retired golden, the parking lot, the K0 contract. Last line `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.
- [ ] **Step 2: CI** with one waiter (`gh pr checks <n> --watch --fail-fast`). Green on both runners and the image build job.
- [ ] **Step 3: Before tagging, confirm the `ghcr.io` package `mira-host-exporter` is public.** The release's `publish` job enforces it with an anonymous pull check and leaves the release a draft otherwise. On the first release the package does not exist yet, so that job is expected to fail once: **ask the user** to make the package public (Package settings → Change visibility; it is outward-facing), then re-run failed jobs.
- [ ] **Step 4: Merge and tag.** `gh pr merge <n> --squash --delete-branch`; `git switch main && git pull --ff-only && git tag -a v0.3.0 -m "mira-lab-core v0.3.0 (C2: course manifest, pluggable telemetry)" && git push origin v0.3.0`.
- [ ] **Step 5: Release.** One waiter on the `release` run. Expected: the C1 assets, plus `ghcr.io/mirastacklabs-ai/mira-host-exporter:0.3.0` and `:latest` for both platforms (`docker buildx imagetools inspect`). `docker --context colima logout ghcr.io; docker --context colima pull ghcr.io/mirastacklabs-ai/mira-host-exporter:0.3.0` must work anonymously. If it doesn't, the package is private: **stop and ask the user** to make it public (Package settings → Change visibility); it is outward-facing.
- [ ] **Step 6: Clean.** Delete the local branch; `rm -rf .superpowers/c2-scratch bin dist`; no `clab-` containers, no waiters (`pgrep -fl 'c2-smoke|until grep|gh pr checks|gh run watch'` empty); `git status --porcelain` empty.

---

## K0 contract: what a course declares (compute)

**Today, on v0.2.0 (K0 ships now, independent of C2):** `course.yaml` with `id: compute`, `title`, `version`, `core: ">=0.2.0"`, `requires: []`. **Leave out `teacher`, `vm`, `show_allowlist` and `telemetry`**: v0.2.0 ignores them, but v0.3.0 validates whatever is present, so a half-ready value would break the install later. Labs `telemetry: false`, image refs pinned in the topology files, a `course.tar.gz` release asset (top level only `course.yaml`, `labs/`, `teacher/`, `dashboards/`, `LICENSE`, `README.md`), run on `colima-mira` / `colima-mira-amd64`.

**After v0.3.0 (a compute point release, `core: ">=0.3.0"`):**

```yaml
teacher: teacher/instructions.md          # ≤ 64 KiB markdown: domain notes; core supplies the teaching method
show_allowlist: ["ps", "pstree", "top -b -n1", "cat /proc/*", "uptime", "pidstat", "mpstat"]
vm: {profile: default}                    # stock kernel, cgroup v2, perf_event_paranoid=1, kptr_restrict=0
telemetry: {exporters: [host], dashboards: dashboards/}
```

Labs drop `telemetry: false`. Dashboards (`cpu-overview.json`, `per-process.json`) query datasource uid `mira-vm` and the `mira_host_*` / `mira_cgroup_*` families (README table). Nodes that run `perf` are `privileged`. Validate in CI with core's released `mira course check .` (no Go). Arm64 and amd64 VMs: `mira vm up` and `mira vm up --arch x86_64` create `mira-lab` / `mira-lab-amd64` (first run needs the user's go-ahead); until then `MIRA_DOCKER_CONTEXT=colima-mira` keeps working.

## Parking lot

- Custom exporter images (`exporters: [{name, image, port}]`, concept §4 "custom image"): no course needs one yet.
- Per-cgroup series labelled with the lab node name (needs a post-deploy id → node map). Until then `container` is the short id; compute's M5 (K2) is the first consumer.
- Per-process metrics for compute's `per-process.json` (pid-level); cgroup-level covers K0–K1.
- Port-speed and DCQCN variables stay as they are: they only matter under `exporters: [swd]`.
- Home guard with a symlinked ancestor; container-name collision across `a`+`b-c` / `a-b`+`c` (handoff).
- Dependabot PRs #2 and #3 are outside C2.
