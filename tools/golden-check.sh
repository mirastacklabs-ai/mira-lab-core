#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Prove that every testdata file and fixture moved from clab-mira-rdma is byte-identical to its source, and that
# labspec/testdata and internal/*/testdata hold nothing else.
# Usage: tools/golden-check.sh <rdma-dir> <base-sha>   (runs on the host: git, cmp and find only)
set -euo pipefail

if [ $# -ne 2 ]; then
  echo "usage: $0 <rdma-dir> <base-sha>" >&2
  exit 2
fi
rdma=$1
base=$2
cd "$(dirname "$0")/.."

n=0
checked=$'\n' # every core path that has been compared with its source
check() { # <path in rdma at base> <path in core>
  if [ ! -f "$2" ] || ! git -C "$rdma" show "$base:$1" | cmp -s - "$2"; then
    echo "FAIL golden-check: $2"
    exit 1
  fi
  n=$((n + 1))
  checked+="$2"$'\n'
}

# Topology fixtures (snapshots of rdma's labs/ and gui/, which are no longer next door).
fixtures=()
for id in m0-rdma-basics m1-lossy-roce m2-traffic-classes m3-pfc-lossless m4-pfc-failure-modes \
  m5-ecn-dcqcn m6-ai-fabric-design m7-ai-traffic m8-iwarp-vs-roce m10-troubleshooting; do
  fixtures+=("$id/$id.clab.yml" "$id/$id.clab.yml.annotations.json")
done
for f in "${fixtures[@]}"; do
  check "labs/$f" "internal/topodash/testdata/labs/$f"
done
for id in m3-pfc-lossless m5-ecn-dcqcn; do
  check "labs/$id/$id.clab.yml" "internal/telemetry/testdata/labs/$id/$id.clab.yml"
done
check gui/grafana/dashboards/fabric.json internal/telemetry/testdata/fabric.json

# Any other file under a fixture directory must have a source too.
listed=" ${fixtures[*]} m3-pfc-lossless/m3-pfc-lossless.clab.yml m5-ecn-dcqcn/m5-ecn-dcqcn.clab.yml "
while IFS= read -r f; do
  rel=${f#*/testdata/labs/}
  case $listed in
    *" $rel "*) ;;
    *) check "labs/$rel" "$f" ;;
  esac
done < <(find internal/*/testdata/labs -type f 2>/dev/null)

# Every testdata file of the moved packages (ibfab stays in rdma).
files=$(git -C "$rdma" ls-tree -r --name-only "$base" -- cli/internal)
while IFS= read -r src; do
  case $src in
    cli/internal/ibfab/*) continue ;;
    cli/internal/labspec/testdata/*) check "$src" "${src#cli/internal/}" ;;
    cli/internal/*/testdata/*) check "$src" "${src#cli/}" ;;
  esac
done <<<"$files"

# No file may sit in a copied testdata directory without a source; test data of core's own lives elsewhere.
while IFS= read -r f; do
  case $checked in
    *$'\n'"$f"$'\n'*) ;;
    *)
      echo "FAIL golden-check: $f"
      exit 1
      ;;
  esac
done < <(find labspec/testdata internal/*/testdata ! -type d)

echo "OK golden-check: $n files identical"
