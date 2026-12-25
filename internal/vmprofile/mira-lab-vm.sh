#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# mira-lab-core's lab VM: a Colima VM on the stock Ubuntu kernel. Usage: mira-lab-vm.sh up|status|down
# Run by `mira vm`, which sets the MIRA_VM_* variables. MIRA_VM_DRY_RUN=1 prints the commands and runs none.
# Keep it bash 3.2 compatible (macOS).
set -euo pipefail

die() { echo "mira vm: $*" >&2; exit 1; }

# Only core's own profiles: never 'default', and never the VMs of another lab (mira, mira-amd64).
P="${MIRA_VM_PROFILE:-}"
case "$P" in
  mira-lab|mira-lab-amd64) ;;
  *) echo "mira vm: refusing to use the Colima profile '$P' (only mira-lab and mira-lab-amd64)" >&2; exit 2 ;;
esac

ACTION="${1:-}"
case "$ACTION" in
  up|status|down) ;;
  *) echo "usage: $0 up|status|down" >&2; exit 2 ;;
esac

DRY="${MIRA_VM_DRY_RUN:-0}"
ARCH="${MIRA_VM_ARCH:?}"
VMTYPE="${MIRA_VM_TYPE:?}"
CPU="${MIRA_VM_CPU:?}"
MEM="${MIRA_VM_MEMORY:?}"
DISK="${MIRA_VM_DISK:?}"
SWAP="${MIRA_VM_SWAP:-0}"
MODS="${MIRA_VM_MODULES:-}"
SYSCTLS="${MIRA_VM_SYSCTLS:-}"

# These go into a root shell in the VM: nothing but the expected characters.
[[ "$SWAP" =~ ^[0-9]+$ ]] || die "bad swap size '$SWAP'"
[[ "$MODS" =~ ^[a-z0-9_\ ]*$ ]] || die "bad module list '$MODS'"
[[ "$SYSCTLS" =~ ^[a-z0-9_.=\ ]*$ ]] || die "bad sysctl list '$SYSCTLS'"

# run executes a command that changes something; a dry run prints it.
run() {
  if [ "$DRY" = 1 ]; then printf '%s\n' "$*"; else "$@"; fi
}
vm() { colima ssh -p "$P" -- "$@"; }                  # read in the VM
vmroot() { run colima ssh -p "$P" -- sudo sh -euc "$1"; } # change the VM

# colima start and stop switch the docker context: put the user's back.
PREV_CTX=""
# Without DOCKER_CONTEXT and DOCKER_HOST, which would hide the context that is set.
dctx() { env -u DOCKER_CONTEXT -u DOCKER_HOST docker context "$@"; }
restore_ctx() {
  if [ -n "$PREV_CTX" ]; then dctx use "$PREV_CTX" >/dev/null 2>&1 || true; fi
}
save_ctx() {
  [ "$DRY" = 1 ] && return 0
  PREV_CTX="$(dctx show 2>/dev/null || true)"
  trap restore_ctx EXIT
}

# A dry run asks colima nothing: it shows the commands for a new VM.
running() { [ "$DRY" != 1 ] && colima list 2>/dev/null | awk -v p="$P" '$1==p && $2=="Running"{f=1} END{exit !f}'; }
exists() { [ "$DRY" != 1 ] && colima list 2>/dev/null | awk -v p="$P" '$1==p{f=1} END{exit !f}'; }

check_host() {
  [ "$DRY" = 1 ] && return 0
  command -v colima >/dev/null || die "colima not found; install Colima first (https://github.com/abiosoft/colima)"
  command -v docker >/dev/null || die "docker CLI not found"
}

start_vm() {
  if ! exists; then
    run colima start -p "$P" --cpu "$CPU" --memory "$MEM" --disk "$DISK" --vm-type "$VMTYPE" --arch "$ARCH" --runtime docker
    return
  fi
  # Columns: PROFILE STATUS ARCH CPUS MEMORY DISK ... Sizes are only ever raised, and only on a stopped VM: a
  # running one may hold a lab.
  local cur_cpu cur_mem
  read -r cur_cpu cur_mem < <(colima list 2>/dev/null | awk -v p="$P" '$1==p{print $4, $5+0}')
  if [ "${cur_cpu:-0}" -lt "$CPU" ] || [ "${cur_mem:-0}" -lt "$MEM" ]; then
    local cpu=$CPU mem=$MEM
    [ "${cur_cpu:-0}" -gt "$cpu" ] && cpu=$cur_cpu
    [ "${cur_mem:-0}" -gt "$mem" ] && mem=$cur_mem
    if running; then
      die "$P has ${cur_cpu} CPU / ${cur_mem} GiB and needs ${cpu} CPU / ${mem} GiB: stop your lab and run mira vm down first, then mira vm up"
    fi
    echo "Resizing $P: ${cur_cpu} CPU / ${cur_mem} GiB -> ${cpu} CPU / ${mem} GiB (same disk)"
    run colima start -p "$P" --cpu "$cpu" --memory "$mem"
  elif ! running; then
    run colima start -p "$P"
  fi
}

# Every step is idempotent, so `up` also repairs a VM.
provision() {
  local list m
  list=""
  for m in $SYSCTLS; do list="$list '$m'"; done
  if [ -n "$list" ]; then
    vmroot "printf '%s\n' $list > /etc/sysctl.d/90-mira-lab.conf; sysctl -q -p /etc/sysctl.d/90-mira-lab.conf"
  fi
  if [ -n "$MODS" ]; then
    vmroot "printf '%s\n' $MODS > /etc/modules-load.d/mira-lab.conf; for m in $MODS; do modprobe \$m; done"
  else
    vmroot "rm -f /etc/modules-load.d/mira-lab.conf"
  fi
  if [ "$SWAP" -gt 0 ]; then
    vmroot "f=/swapfile-mira
      if [ \"\$(stat -c %s \$f 2>/dev/null || echo 0)\" -lt $((SWAP * 1073741824)) ]; then
        if swapon --show=NAME --noheadings | grep -qx \$f; then swapoff \$f; fi
        rm -f \$f; fallocate -l ${SWAP}G \$f; chmod 600 \$f; mkswap \$f
      fi
      swapon --show=NAME --noheadings | grep -qx \$f || swapon \$f
      grep -q \"^\$f \" /etc/fstab || echo \"\$f none swap sw 0 0\" >> /etc/fstab"
  fi
}

cmd_up() {
  check_host
  save_ctx
  start_vm
  provision
  [ "$DRY" = 1 ] && return 0
  echo "Lab VM $P is ready (docker context colima-$P)."
}

cmd_status() {
  check_host
  if [ "$DRY" = 1 ]; then run colima list; return 0; fi
  if ! running; then
    echo "profile $P: not running"
    exists || echo "(does not exist; run: mira vm up)"
    return 0
  fi
  echo "profile $P: running"
  echo "context: colima-$P"
  echo "kernel:  $(vm uname -r)"
  # shellcheck disable=SC2016 # an awk program
  echo "memory:  $(vm awk '/^MemTotal:/{m=$2} /^SwapTotal:/{s=$2} END{printf "%.1f GiB, swap %.1f GiB", m/1048576, s/1048576}' /proc/meminfo)"
}

cmd_down() {
  check_host
  save_ctx
  run colima stop -p "$P"
}

"cmd_$ACTION"
