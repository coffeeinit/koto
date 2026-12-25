# Firecracker official API/config vs koto audit

Source: Firecracker swagger (local 1.20.0-dev; koto targets 1.19.0,
no new 1.20 feature listed). One `firecracker.yml`: official
FullVmConfiguration keys + exactly 2 koto extras `build:` (ext4/
squashfs builder) and `networking.firewall:` (host nft). Guest own
`/sbin/init`, no guest agent/daemon. No `exec`/`cp`: bare VM, user
SSH/SCP themselves (`ssh root@<vm-ip>`, default user root);
`stats`/`top`/`health`/`debug` = host-side.

| Official path | Methods | yml key | koto cmd | Host state / ID | Status |
|---|---|---|---|---|---|
| `/` | GET | — | `koto vm instance-info VM`, `koto inspect` | vm.json `ID` | matched |
| `/version` | GET | — | `koto version`, `koto firecracker version VM` | — | matched |
| `/actions` | PUT | — | `koto vm action VM FlushMetrics\|InstanceStart\|SendCtrlAltDel`; start/stop | vm record state | matched |
| `/vm` | PATCH | — | `koto pause/unpause VM` (Paused/Resumed) | vm record state | matched |
| `/vm/config` | GET | all FullVmConfiguration | `koto vm config full VM`; show/export/validate stored | vm.json | matched |
| `/machine-config` | GET (+PUT/PATCH pre-boot via config) | `machine-config` | `koto vm machine-config show\|set\|patch VM` | vm.json CPUs/MemoryMiB/... | matched |
| `/boot-source` | PUT | `boot-source` (`/var/koto/vmlinux`) | `koto vm boot-source show\|set VM`, `boot-args`, `kernel` | vm.json Kernel/BootArgs | matched |
| `/cpu-config` | PUT | `cpu-config` | `koto vm cpu-config show\|set VM`, `koto cpu-template ...` | vm.json CustomCPUConfig | matched |
| `/drives/{drive_id}` | PUT/PATCH/DELETE | `drives` | `koto vm drive ls\|attach\|update\|rate-limit\|detach\|inspect VM` | vm.json Mounts[].DriveID | matched |
| `/network-interfaces/{iface_id}` | PUT/PATCH/DELETE | `network-interfaces` | `koto vm network-interface ls\|add\|set\|rm\|mac VM`; TAP/nft host | vm.json IP/MAC/Eth0HostDev, tap name | matched |
| `/vsock` | PUT | `vsock` | `koto vm vsock ls\|inspect\|set\|rm\|connect\|listen VM` (official device only, your own guest app protocol; no koto agent, ssh root@vm-ip yourself) | vm.json VsockCID/Path | matched |
| `/balloon` | GET/PUT/PATCH | `balloon` | `koto vm balloon show\|set\|resize VM` | vm.json Balloon | matched |
| `/balloon/statistics` | GET/PATCH | `balloon.stats_polling_interval_s` | `koto vm balloon statistics VM` | vm.json Balloon | matched |
| `/balloon/hinting/{start,status,stop}` | PATCH/GET/PATCH | `balloon.free_page_hinting` | `koto vm balloon hinting start\|status\|stop VM` | vm.json Balloon | matched |
| `/hotplug/memory` | GET/PUT/PATCH | `memory-hotplug` | `koto vm hotplug-memory show\|set\|resize VM` | vm.json MemoryHotplug | matched |
| `/entropy` | PUT | `entropy` | `koto vm entropy show\|set VM` (show = stored record; no official GET) | vm.json Entropy | matched |
| `/serial` | PUT | — (not a FullVmConfiguration key) | `koto vm serial show\|set VM`, `console attach`, `logs` | vm.json Serial, console.log | matched |
| `/logger` | PUT | `logger` | `koto vm logger show\|set VM` | vm.json Logger, firecracker.log | matched |
| `/metrics` | PUT | `metrics` | `koto vm metrics VM [--watch\|--json]`, `metrics set\|show`, `koto metrics firecracker VM`, `stats/top` | metrics.json per VM | matched |
| `/mmds/config` | PUT | `mmds-config` | `koto vm mmds enable\|disable\|config VM` | vm.json MMDS | matched |
| `/mmds` | PUT/PATCH/GET | — (data seeded at boot) | `koto vm mmds show\|set\|patch\|get VM` | vm.json MMDS.Data | matched |
| `/pmem/{id}` | PUT/PATCH/DELETE | `pmem` | `koto vm pmem ls\|add\|inspect\|rate-limit\|rm VM` (PATCH = rate_limiter) | vm.json Pmem[].ID | matched |
| `/device-passthrough/{id}` | PUT/DELETE | `device-passthrough` | `koto vm device-passthrough ls\|add\|inspect\|rm VM` | vm.json Passthrough[].ID | matched |
| `/enclave` | GET/PUT | `enclave` | `koto vm enclave show\|set VM` | vm.json Enclave | matched |
| `/snapshot/create` | PUT | — | `koto snapshot create VM --label L` | snapshot meta `ID`, `snapshot ls` ID column | matched |
| `/snapshot/load` | PUT | — | `koto snapshot restore VM --label L` | snapshot meta `ID` | matched |

## Lists and IDs (host state, no daemon)

| List | Cmd | ID shown | Stored |
|---|---|---|---|
| Images | `koto images` | IMAGE ID (short digest) | image store manifest/digest |
| VMs | `koto ps` | ID (short), full in inspect | `$KOTO_HOME/vms/<name>/vm.json` `ID` |
| Snapshots | `koto snapshot ls [VM]` | ID (short), full in inspect | snapshot meta `ID` |
| Volumes | `koto volume ls` | ID | volume record |
| Networks | `koto network ls` | ID | network record |

## Missing / honest limits

- No official guest exec/cp/stats API and no koto exec/cp wrapper:
  bare VM, user SSH/SCP themselves (default root) + host metrics.
- `serial` has no yml key in FullVmConfiguration; cmd/record only.
- `entropy`/`cpu-config`/`boot-source`/`logger`/`metrics`/`vsock`
  have no official GET; `show` reads the stored host record.
- Enclave/pmem/passthrough parser-valid; boot needs host support.
- Full-config example: `examples/full-firecracker/firecracker.yml`
  (15 official keys + build + networking.firewall), tested by
  `TestFullFirecrackerYML`. Little necessary config:
  machine-config + boot-source + drives (+ 2 extras).

## Missed/add audit (on beta.2 + SSH patch)

- Invented `GET /cpu-config`, `GET /boot-source`, `GET /entropy`
  removed: official PUT-only, reads now via `GET /vm/config`.
- Duplicate/extra surface cut with clear errors: `container`,
  compose/apply/checkpoint/events/diff/commit/preset/profile/os/
  diagnose/node/host/install/uninstall/upgrade, metrics
  prometheus/node, security profile + kernel CRUD, port/DNAT.
  Swarm/daemon groups also clear-error (daemonless, one machine).
- Root help exec/cp removed line: bare VM ssh root@<vm-ip> yourself.
- Builder: trusted firecracker.yml chroot only; packer/autobuild and builder-VM removed.

## Copy/tar audit (real microVM)

- No `exec`/`cp`/`volume cp` wrapper, no host in-place edit of
  guest/rootfs/volume files; live copy = user `scp root@<vm-ip>`.
- Image/volume host mount/cat/ls-files removed: no host guest-file read/edit.
- Tar host-side whole offline files only: image save/load/export/
  import (rootfs.ext4/squashfs + image.json, OCI form repacks a
  copy), VM export/import + clone (stopped VM rootfs.ext4/
  overlay.ext4 + volumes with format preserved), snapshot
  export/import (vmstate+mem only, disk not in Firecracker
  snapshot), volume backup/restore/clone (whole file, stopped/
  detached guards).
- `commit`/`diff` removed (clear error): image change = edit
  firecracker.yml + rebuild; guest files via ssh yourself.
