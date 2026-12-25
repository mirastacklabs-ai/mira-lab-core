<!-- SPDX-License-Identifier: Apache-2.0 -->

# The lab VM on macOS

`mira vm` runs the labs in a Colima VM of its own, on the stock Ubuntu kernel. The script behind it is
[mira-lab-vm.sh](../../internal/vmprofile/mira-lab-vm.sh), embedded in `mira`. You need Colima and the docker CLI.

```sh
mira vm up --dry-run   # the plan and the commands for a new VM, nothing changes
mira vm up             # create or start the VM
mira vm status
mira vm down           # stop it
```

`--arch x86_64` (or `MIRA_ARCH=x86_64`) selects the emulated VM.

| Arch | Colima profile | VM type | CPU | Memory | Disk |
|---|---|---|---|---|---|
| aarch64 | `mira-lab` | vz | 4 | 8 GiB | 40 GiB |
| x86_64 | `mira-lab-amd64` | qemu | 4 | 8 GiB | 40 GiB |

`up` also:

- sets `kernel.perf_event_paranoid=1` and `kernel.kptr_restrict=0`;
- raises memory to the largest `vm.memory_gib` of the installed courses;
- creates a swapfile of the largest `vm.swap_gib`;
- loads every `vm.modules` of the installed courses.

Run it again after adding a course. It never touches another Colima profile, and it never stops a running VM: if
the VM is too small, stop your lab, run `mira vm down`, then `mira vm up`.

Once the docker context `colima-mira-lab` exists, `mira` uses it by default; before that it uses `colima-mira`.
`--context` and `MIRA_DOCKER_CONTEXT` override both.

Inside the VM, `mira doctor` checks the modules, memory and swap the current course needs.
