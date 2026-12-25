# mira-lab-core

Engine for new Mira courses (compute first): the `mira` CLI, lab engine, panel, MCP tutor and telemetry. Go.
Copied from clab-mira-rdma@5a4552a, which keeps its own engine. Never change that repo from here.

- Design and milestones: [concept.md](concept.md). Plans: [docs/plans/](docs/plans/). Read before design work.
- **Resume from [docs/handoff.md](docs/handoff.md)**: status, next steps, rulings and deferred minors.
- Overview, course wiring and the RDMA-defaults ledger: [README.md](README.md).

## Golden rule: the main session orchestrates

- The main session dispatches, monitors and integrates subagents.
- Check every subagent that has run more than 10 minutes: progressing, healthy (no stray waiters or containers),
  in scope. Redirect or stop it when it isn't.
- If Sonnet fails to fix the same bug twice, Opus takes over.
- Never watch blind: ONE waiter per job, which exits on `FAIL|ERROR|level=fatal|Traceback|exit [1-9]`, success or
  job death. Blocked subagents report at once and stop.
- Open questions: ask with the question tool, 2–4 options each, the recommended one first.

## Golden rule: clean workspace

With no work in progress: everything committed and pushed, no stray branches or worktrees, no build outputs
(`bin/`, `dist/`) or scratch files, no waiters or containers left over.

## Containers only: install nothing on the host

- Every build, test and lint runs through `make` (`make help`).
  On this Mac: `make DOCKER="docker --context colima" lint go-test go-lint`.
- The Colima `default` profile is for builds and lint only. Never modify it.

## Rules

- Public API: only `app` and `labspec` are public; course repos import nothing else. Everything new goes under
  `internal/`.
- Testdata copied from clab-mira-rdma@5a4552a stays byte-identical: `tools/golden-check.sh` proves it and fails on
  any other file in those directories. Retired: `internal/hostexporter/testdata` (C2 deleted the RDMA collectors);
  golden-check lists it as retired.
- New goldens go only in `app/testdata/cli/`; test courses in `testdata/courses/`.
- Put an SPDX header on every source file. Contributions under DCO: `git commit -s`.
- Secrets only in gitignored `.env.local`. Stage files by name (no `git add .` / `-A`). Branch off `main`;
  confirm before pushing.
