#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Build core's app with the labs and dashboards of clab-mira-rdma at a given commit, as darwin/arm64.
# Reads <rdma-dir> with `git archive` only and commits nothing. Runs on the host; the build runs in a container.
# Usage: validation/rdma-compat/build.sh <rdma-dir> <base-sha> <out-dir>
# Environment: DOCKER (default "docker"), GO_IMAGE (default golang:1.26.11).
set -euo pipefail

if [ $# -ne 3 ]; then
  echo "usage: $0 <rdma-dir> <base-sha> <out-dir>" >&2
  exit 2
fi
rdma=$1
base=$2
read -ra docker <<<"${DOCKER:-docker}"
image=${GO_IMAGE:-golang:1.26.11}
core=$(cd "$(dirname "$0")/../.." && pwd)
mkdir -p "$3" "$core/.superpowers"
out=$(cd "$3" && pwd)

# The temp dir is inside core because the Colima VM shares only /Users.
tmp=$(mktemp -d "$core/.superpowers/rdma-compat.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

git -C "$rdma" archive "$base" labs gui | tar -x -C "$tmp"

cat >"$tmp/main.go" <<'GO'
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io/fs"

	"github.com/mirastacklabs-ai/clab-mira-rdma/gui"
	"github.com/mirastacklabs-ai/clab-mira-rdma/labs"
	"github.com/mirastacklabs-ai/mira-lab-core/app"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func dashboards() fs.FS {
	sub, err := fs.Sub(gui.Dashboards, "grafana/dashboards")
	if err != nil {
		return nil
	}
	return sub
}

func main() {
	app.Main(app.Options{Course: app.Course{Labs: labs.FS, Dashboards: dashboards()},
		Build: app.Build{Version: version, Commit: commit, Date: date}})
}
GO

printf 'module rdma-compat\n\ngo 1.26.11\n' >"$tmp/go.mod"
printf 'go 1.26.11\n\nuse (\n\t.\n\t./gui\n\t./labs\n\t/core\n)\n' >"$tmp/go.work"

"${docker[@]}" run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -e GOPATH=/go -e GOCACHE=/go/cache \
  -e CGO_ENABLED=0 -e GOOS=darwin -e GOARCH=arm64 \
  -v mira-go:/go -v "$core":/core:ro -v "$tmp":/w -v "$out":/out -w /w "$image" \
  go build -trimpath -buildvcs=false -ldflags "-X main.version=c0-diff" -o /out/mira-compat-darwin-arm64 .
