# Firecracker API coverage — v1.19.0 swagger

Source of truth: official `firecracker-microvm/firecracker` repo,
`src/firecracker/swagger/firecracker.yaml` at tag **v1.19.0**
(28 paths, 45 operations, 52 definitions). Checked 2026-12-18.

Every operation has a typed client method in `internal/fc` and a
functioning CLI command. `internal/fc/swagger_coverage_test.go`
(`TestSwagger119AllEndpoints`) exercises all 45 against a mock
`api.sock` and fails if any is missing. A vendored copy of the
official swagger (`internal/fc/testdata/firecracker.yaml`,
Apache-2.0) backs the drift guard
(`internal/fc/swagger_drift_test.go` +
`internal/image/swagger_drift_test.go`): all 52 definitions /
192 properties must match fc JSON tags exactly (or a listed N/A),
every `FullVmConfiguration` hyphen key must be accepted by the
`firecracker:` YAML strict list, and every Swagger enum must equal
its hardcoded validation list. `koto vm api raw VM METHOD
PATH [--allow-write] [-f file]` remains as an escape hatch, but no
endpoint depends on it.

| Swagger operation | CLI command | Typed client |
|---|---|---|
| GET / | `koto vm instance-info NAME` | GetInstanceInfo |
| PUT /actions | `koto vm action VM FlushMetrics\|InstanceStart\|SendCtrlAltDel` | PutAction |
| GET /balloon | `koto vm balloon show VM` | GetBalloon |
| PUT /balloon | `koto vm balloon set VM …` / start path | PutBalloon |
| PATCH /balloon | `koto vm balloon resize VM …` | PatchBalloon |
| GET /balloon/statistics | `koto vm balloon stats VM` | GetBalloonStats |
| PATCH /balloon/statistics | `koto vm balloon stats VM --interval S` | PatchBalloonStats |
| PATCH /balloon/hinting/start | `koto vm balloon hinting start VM` | StartBalloonHinting |
| GET /balloon/hinting/status | `koto vm balloon hinting status VM` | GetBalloonHintingStatus |
| PATCH /balloon/hinting/stop | `koto vm balloon hinting stop VM` | StopBalloonHinting |
| PUT /boot-source | `koto vm boot-source set VM …` / start path | PutBootSource |
| PUT /cpu-config | `koto vm cpu-config set VM -f file` | PutCpuConfig |
| GET /enclave | `koto vm enclave show VM` | GetEnclave |
| PUT /enclave | `koto vm enclave set VM -f file` | PutEnclave |
| PUT /drives/{id} | `koto vm drive attach VM …` / start path | PutDrive |
| PATCH /drives/{id} | `koto vm drive update VM …` / `koto vm drive rate-limit set VM …` | PatchDrive |
| DELETE /drives/{id} | `koto vm drive detach VM ID [--force]` | DeleteDrive |
| PUT /device-passthrough/{id} | `koto vm device-passthrough add VM --id ID --sbdf SBDF` | PutDevicePassthrough |
| DELETE /device-passthrough/{id} | `koto vm device-passthrough rm VM ID` | DeleteDevicePassthrough |
| PUT /pmem/{id} | `koto vm pmem add VM …` | PutPmem |
| PATCH /pmem/{id} | `koto vm pmem rate-limit set VM …` | PatchPmem |
| DELETE /pmem/{id} | `koto vm pmem rm VM ID` | DeletePmem |
| PUT /logger | `koto vm logger set VM …` / start path | PutLogger |
| GET /machine-config | `koto vm machine-config show\|get VM [--json]` | GetMachineConfig |
| PUT /machine-config | start path (from VM record incl. mem_backend) | PutMachineConfig |
| PATCH /machine-config | `koto vm machine-config set VM [--vcpus --memory --smt --cpu-template --huge-pages --track-dirty-pages --pcie-hotplug-ports --mem-backend]` | PatchMachineConfig |
| PUT /metrics | start path; read via `koto vm metrics NAME [--json]`, `koto metrics firecracker NAME` | PutMetrics |
| PUT /mmds | `koto vm mmds set VM …` | PutMMDS |
| PATCH /mmds | `koto vm mmds patch VM …` | PatchMMDS |
| GET /mmds | `koto vm mmds show VM` | GetMMDS |
| PUT /mmds/config | `koto vm mmds config show|set VM …` / start path | PutMMDSConfig |
| PUT /entropy | `koto vm entropy set VM …` | PutEntropy |
| PUT /serial | `koto vm serial set VM …` | PutSerial |
| PUT /hotplug/memory | `koto vm hotplug-memory set VM …` | PutHotplugMemory |
| PATCH /hotplug/memory | `koto vm hotplug-memory resize VM …` | PatchHotplugMemory |
| GET /hotplug/memory | `koto vm hotplug-memory show VM` | GetHotplugMemory |
| PUT /network-interfaces/{id} | `koto vm network-interface add VM …` / start path | PutNetworkInterface |
| PATCH /network-interfaces/{id} | `koto vm network-interface rate-limit set VM …` | PatchNetworkInterface |
| DELETE /network-interfaces/{id} | `koto vm network-interface rm VM ID` | DeleteNetworkInterface |
| PUT /snapshot/create | `koto snapshot create VM …` | CreateSnapshot |
| PUT /snapshot/load | `koto snapshot restore VM …` | LoadSnapshot |
| GET /version | `koto firecracker version VM` | GetVersion |
| PATCH /vm | `koto pause\|unpause VM` | SetState |
| GET /vm/config | `koto vm config full VM` | GetVmConfig |
| PUT /vsock | start path (guest agent channel) | PutVsock |

Notes / intentional shape decisions:

- No endpoint is left unexposed. GET /boot-source, /cpu-config and
  /entropy are not in the 1.19.0 swagger (PUT-only); koto still
  offers read helpers for them, harmless if Firecracker 400s.
- Schema fields added in this pass to match swagger exactly:
  `mem_backend` on machine-config, balloon statistics/hinting types,
  typed cpu-config modifiers, drive `socket` + block topology,
  enclave config (cpu_ids/debug/direct/overcommit/accounting/
  hotplug/numa), device-passthrough reduced to swagger `id`+`sbdf`
  (previous invented fields removed), logger `module`, metrics
  `emit_id`/`properties`, hotplug `plugged_size_mib`.
- Bug fixed: balloon hinting start/stop are **PATCH** in swagger,
  koto was sending POST.
- Live proof still needs a KVM host; the mock-socket test proves
  method/path/body shape for all 45 operations.

## Main branch check (2026-12-18)

Upstream `main` swagger `info.version` is **1.20.0-dev**. Compared
against the pinned v1.19.0 table above: same **28 paths, 45
operations** (operationIds identical, verified in the raw
`src/firecracker/swagger/firecracker.yaml` on main), and the upstream
CHANGELOG `[Unreleased]` section is empty. No new endpoints or fields
to adopt yet; koto target remains **Firecracker 1.19.0 stable** —
do not pin `-dev`. Re-run this diff when 1.20.0 is tagged: new
optional endpoints/fields are non-breaking upstream (minor bump),
deprecated fields (e.g. `cpu_template`, vsock `vsock_id`) may be
removed only at a major bump. CI patterns from upstream `.buildkite`
are tracked in `docs/CI.md`.

## Audit 2026-12-18 (test-all expansion)

Re-verified against the table above: **45/45 operations have a typed
client method and a CLI command; none missed.** Proof layers:

1. `internal/fc/swagger_coverage_test.go` — all 45 method/path/body
   shapes against a mock `api.sock` (runs in `go test ./...`).
2. `scripts/koto-test-all.sh` swagger section — safe live subset on a
   real KVM VM: GET /, /version, /vm/config, /machine-config,
   /balloon, /balloon/statistics, PATCH /balloon/statistics, GET
   /mmds, PUT /actions FlushMetrics, PATCH /vm pause/resume, plus
   `vm api raw` GET / and /version.
3. Pre-boot PUTs (boot-source, cpu-config, drives, network-interfaces,
   vsock, logger, metrics, machine-config, mmds/config, entropy,
   serial, hotplug/memory, enclave, pmem, device-passthrough, balloon)
   are exercised by every VM start with the matching flags; Firecracker
   rejects most of them after InstanceStart, so they are not re-run
   against a running VM. Destructive DELETEs (drives/pmem/
   network-interfaces/device-passthrough) need throwaway devices and
   stay mock-tested until a dedicated hotplug test VM exists.

Known limit, not a missed endpoint: no live KVM proof yet for
enclave/device-passthrough/pmem/hotplug-memory (needs specific host
hardware/config); CLI + typed client + mock test exist for each.

## Field-level audit vs main 1.20.0-dev (2026-12-18)

Pinned target stays **1.19.0 stable** (never pin `-dev`). Fields below
are in the 1.19.0 swagger already unless marked 1.20-only; all are
`omitempty` typed fields, omitted when unset, so 1.19 hosts never see
unknown keys.

| Field | Where | Typed | CLI |
|---|---|---|---|
| enclave `cpu_ids/debug_mode/direct_mode/cpu_overcommit/cpu_accounting/hotplug_mode/numa_nodes` | PUT/GET /enclave | `fc.EnclaveConfig` | `vm enclave set --cpu-ids --debug-mode --direct-mode --cpu-overcommit --cpu-accounting --hotplug-mode` or `-f` JSON (numa_nodes via `-f`) |
| `dmb_size_mib` | drives, network-interfaces, vsock | yes | `vm drive attach --dmb-size-mib`, `vm network-interface add --dmb-size-mib`, `vm vsock set --dmb-size-mib` |
| `sync_snapshot_files` | PUT /snapshot/create | yes | `snapshot create --sync-files` |
| `clock_realtime` | PUT /snapshot/load | yes | `snapshot restore --clock-realtime` |
| snapshot `huge_pages` (Snapshot\|None\|Transparent\|2M) | PUT /snapshot/load | yes | `snapshot restore --huge-pages` |
| `mtu` | PUT /network-interfaces | yes | `vm network-interface add --mtu` |
| `discard`, `image_format` Raw\|Vmdk, `blk_size`, `num_queues`, topology, socket | PUT /drives | yes | `vm drive attach --discard --image-format --blk-size --num-queues` |
| serial `rate_limiter` | PUT /serial | yes | `vm serial set --bw-bytes --bw-burst --bw-refill --ops-size --ops-refill` |
| machine `mem_backend` SharedMemfd only (File\|Uffd are snapshot-load only) | PUT/PATCH /machine-config | yes | `vm machine-config set --mem-backend SharedMemfd:/path` |
| `pcie_hotplug_ports` 0..31 | PUT/PATCH /machine-config | yes | `run --pcie-hotplug-ports`, `vm machine-config set --pcie-hotplug-ports` |
| snapshot `mem_backend` File\|Uffd\|SharedMemfd, `snapshot_type` Full\|Diff, drive/pmem/network/vsock overrides | PUT /snapshot/load, PUT /snapshot/create | yes | `snapshot restore --mem-backend --drive-override --pmem-override --network-override --vsock-override` |

1.20-only: nothing in the audited field list is 1.20-only — every
field above exists in 1.19.0. If 1.20.0 adds fields, they land here
marked **1.20-only** and stay omitted on 1.19 hosts until the pin
moves. Re-diff on 1.20.0 tag.

## Field-level audit 2026-12-18 (one-by-one, all definitions)

Every swagger definition property checked: typed struct + CLI
show/set + persisted record + boot/live apply. Gaps found and fixed:
enclave hotplug_mode bool, balloon hinting status ints, serial
rate_limiter TokenBucket shape, UnplugParams DELETE body, Error
fault_message decode, network queues removed (non-swagger), drive
socket end-to-end + mount is_root_device boot, logger/metrics
emit_id+properties persist/show/boot, balloon statistics PATCH CLI,
stopped shows in swagger shape (boot-source/cpu-config/enclave/
balloon/logger/metrics/vsock/serial/hotplug/entropy/mmds), eth0
mtu/dmb + extra-iface limiters, vsock_id, machine unset + File
mem_backend rejected, mmds unset, hotplug requested persist,
entropy burst/refill, checkpoint flag passthrough, snapshot
sync_snapshot_files explicit false.

| Definition | Properties | Typed | CLI show/set | Persist | Boot/live |
|---|---|---|---|---|---|
| Balloon/Update/Stats/StartCmd/HintingStatus/StatsUpdate | all | yes | yes | yes | yes |
| BootSource | kernel/boot_args/initrd | yes | yes | yes | yes |
| CpuConfig + modifiers | all | yes | -f JSON + template | yes | yes |
| Drive/PartialDrive/BlockTopology | all incl socket | yes | yes | yes | yes |
| Pmem/PartialPmem | all | yes | yes | yes | yes |
| DevicePassthrough | id/sbdf | yes | yes | yes | yes |
| EnclaveConfig/NumaNode | all | yes | flags + -f numa | yes | yes |
| Logger | all 5 | yes | yes | yes | yes |
| MachineConfiguration/MemoryBackend | all 8+2 | yes | show/set/patch | yes | yes |
| Metrics | path/emit_id/properties | yes | yes | yes | yes |
| MmdsConfig | all 5 | yes | yes | yes | yes |
| NetworkInterface/Partial | all | yes | eth0+extra | yes | yes |
| RateLimiter/TokenBucket | all | yes | yes | yes | yes |
| Entropy/Serial | all | yes | yes | yes | yes |
| MemoryHotplug Config/Update/Status | all | yes | yes | yes | yes |
| Vsock | cid/uds/id/dmb | yes | yes | yes | yes |
| SnapshotCreate/Load + overrides | all | yes | yes | transient opts | yes |
| FullVmConfiguration | 15 sections | yes | vm config full raw | record | live |
| InstanceInfo/Action/Version/Vm/Unplug/Error | all | yes | yes | n/a | yes |

Known limits: jailed vhost-user socket not staged into chroot;
live balloon full PUT needs real-FC proof; enclave/passthrough/pmem
hardware proof pending.
