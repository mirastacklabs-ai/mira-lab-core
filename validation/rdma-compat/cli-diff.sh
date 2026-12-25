#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Run the same CLI commands with two mira binaries and diff stdout, stderr and exit code. Runs on the host.
# Usage: validation/rdma-compat/cli-diff.sh <old-mira> <new-mira>
set -euo pipefail

if [ $# -ne 2 ]; then
  echo "usage: $0 <old-mira> <new-mira>" >&2
  exit 2
fi
for bin in "$@"; do
  if [ ! -x "$bin" ]; then
    echo "FAIL cli-diff: not an executable: $bin" >&2
    exit 1
  fi
done

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# run <binary> <result-file> <args...>: both binaries get the same, freshly emptied MIRA_HOME and HOME, so a path
# printed in the output cannot differ.
run() {
  local bin=$1 result=$2 code=0
  shift 2
  rm -rf "${tmp:?}/home"
  mkdir -p "$tmp/home/mira"
  HOME="$tmp/home" MIRA_HOME="$tmp/home/mira" NO_COLOR=1 "$bin" "$@" </dev/null >"$tmp/stdout" 2>"$tmp/stderr" || code=$?
  { echo "--- stdout"; cat "$tmp/stdout"; echo "--- stderr"; cat "$tmp/stderr"; echo "--- exit $code"; } >"$result"
}

# `version` is compared in full, including the commit:, date: and go: lines: both binaries are built with
# VERSION=c0-diff, no commit or date, and the same Go image, so no line differs for build reasons.
commands=(
  "--help"
  "version"
  "doctor --help"
  "lab --help"
  "lab list"
  "lab start --help"
  "lab solution --help"
  "course"
  "course --help"
  "course export"
  "mcp --help"
)

for cmd in "${commands[@]}"; do
  read -ra args <<<"$cmd"
  run "$1" "$tmp/old" "${args[@]}"
  run "$2" "$tmp/new" "${args[@]}"
  if ! diff -u "$tmp/old" "$tmp/new" >"$tmp/diff"; then
    echo "FAIL cli-diff: $cmd"
    cat "$tmp/diff"
    exit 1
  fi
done

echo "OK cli-diff: ${#commands[@]} commands identical"
