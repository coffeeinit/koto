# Firecracker API coverage — v1.19.0 swagger

Source of truth: official `firecracker-microvm/firecracker` repo,
`src/firecracker/swagger/firecracker.yaml` at tag **v1.19.0**
(28 paths, 45 operations, 52 definitions). Checked 2026-12-18.

Every operation has a typed client method in `internal/fc` and a
functioning CLI command. `internal/fc/swagger_coverage_test.go`
(`TestSwagger119AllEndpoints`) exercises all 45 against a mock
`api.sock` and fails if any is missing. `koto vm api raw VM METHOD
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
| PUT /drives/{id} | `koto vm drive add VM …` / start path | PutDrive |
| PATCH /drives/{id} | `koto vm drive update/rate-limit VM …` | PatchDrive |
| DELETE /drives/{id} | `koto vm drive rm VM ID [--force]` | DeleteDrive |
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
| PUT /mmds/config | `koto vm mmds config VM …` / start path | PutMMDSConfig |
| PUT /entropy | `koto vm entropy set VM …` | PutEntropy |
| PUT /serial | `koto vm serial set VM …` | PutSerial |
| PUT /hotplug/memory | `koto vm hotplug-memory set VM …` | PutHotplugMemory |
| PATCH /hotplug/memory | `koto vm hotplug-memory resize VM …` | PatchHotplugMemory |
| GET /hotplug/memory | `koto vm hotplug-memory show VM` | GetHotplugMemory |
| PUT /network-interfaces/{id} | `koto vm network-interface add VM …` / start path | PutNetworkInterface |
| PATCH /network-interfaces/{id} | `koto vm network-interface rate-limit VM …` | PatchNetworkInterface |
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
