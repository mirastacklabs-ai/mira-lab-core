# rdma-compat CLI diff

Checks that core's `app`, given the labs and dashboards of clab-mira-rdma at a commit, behaves on the command line
like clab-mira-rdma's own `mira` at that commit. Local only (it needs that repository and a Mac), not part of CI.
clab-mira-rdma does not depend on core; it is only read, with `git archive`.

## Run

1. Build the old binary from an exported copy of clab-mira-rdma, so that repository stays untouched:

   ```sh
   mkdir -p .superpowers/rdma-base
   git -C ../clab-mira-rdma archive 5a4552a | tar -x -C .superpowers/rdma-base
   make -C .superpowers/rdma-base go-build VERSION=c0-diff COMMIT=none BUILD_DATE=unknown
   ```

2. Build core's binary with the same labs and diff the two:

   ```sh
   make RDMA=../clab-mira-rdma BASE=5a4552a \
     BASE_BIN=.superpowers/rdma-base/cli/bin/mira-darwin-arm64 rdma-compat
   ```

Set `DOCKER="docker --context <name>"` on both `make` calls if needed.

## What it does

- `build.sh <rdma-dir> <base-sha> <out-dir>` builds `mira-compat-darwin-arm64` with `main.version=c0-diff`.
- `cli-diff.sh <old-mira> <new-mira>` compares stdout, stderr and exit code of 11 read-only commands.
