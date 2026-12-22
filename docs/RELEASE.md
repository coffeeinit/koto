# Koto v1 Release Roadmap (`0.1.0` -> `0.15.0` -> `1.0.0`)

Target runtime: **Firecracker `v1.19.0` Swagger/API** (`1` Linux host, `/dev/kvm`, single static `koto` binary + `/koto-init` vsock agent on port `5000`).

---

## Staged Release Progression

| Version | Milestone | Key Deliverables | Status |
|---|---|---|---|
| **0.1.0** | Preview Runtime | Single-host VM lifecycle (`run`, `ps`, `logs`, `exec`, `cp`, `stats`), ext4 volumes, `10.44.0.0/16` bridge + nftables NAT, squashfs build (`v1.18.0`) | Shipped |
| **0.3.0** | Typed Firecracker `v1.19.0` Client | Replace untyped `fc.Client.Do` maps with typed structs in `internal/fc/`: `MachineConfiguration` (`pcie_hotplug_ports`, `huge_pages`, `cpu_template` incl. `C3`), `CpuConfig`, `Drive` (`num_queues`, `blk_size`, `discard`, `image_format`, `dmb_size_mib`), `NetworkInterface`, `Vsock`, `SnapshotCreateParams` / `SnapshotLoadParams` | Implemented |
| **0.6.0** | 1.19.0 Devices & PCIe Hotplug | `vm enclave`, `vm pmem` (`PUT/PATCH/DELETE`), `vm device-passthrough` (`PUT/DELETE`), `vm drive attach/detach --force`, `vm network-interface rm --force`, PCIe-aware `bootcfg.BuildBootArgs` (automatically omits `pci=off` when `pcie_hotplug_ports > 0` or passthrough is set) | Implemented |
| **0.9.0** | Memory, Balloon, MMDS, Entropy & Serial | `vm balloon hinting <status|start|stop>`, `vm balloon reporting enable|disable`, `vm hotplug-memory set/resize` (`total_size_mib`, `slot_size_mib`, `block_size_mib`, `requested_size_mib`), `vm entropy set`, `vm serial set`, `vm mmds set/patch/get/config` (`disable_host_get`) | Implemented |
| **0.11.0** | Advanced Snapshot & Restore | `snapshot create --diff --sync-files`, `snapshot restore --mem-backend File|Uffd|SharedMemfd --clock-realtime --huge-pages --track-dirty-pages --drive-override --pmem-override --network-override --vsock-override` | Implemented |
| **0.13.0** | Chained Sandbox Images & Rootfs Formats | Persistent base layers (`from: agent-sandbox-base:latest` -> Python 3.12), `/init -> /sbin/tini` symlink preservation, `template.*` metadata retention, `--rootfs-format squashfs|ext4`, `koto convert` / `koto image convert` | Shipped |
| **0.15.0** | Full `koto.yml` (`koto: 1`) & Declarative CLI | `internal/image/kotoyml.go` aligned with `koto.schema.json` (`koto: 1`, `networks`, `volumes`, `kernels`, `images`, `services`, Firecracker `vm`/`boot`/`drives`/`pmem`/`devices`/`enclave`), `koto apply -f`, `koto diff -f`, `koto delete -f`, `koto get`, `koto run` OCI/FC flags (`-u`, `-w`, `--entrypoint`, `--stop-signal`, `--cpu-template`, `--smt`, `--huge-pages`, `--pcie-hotplug-ports`, `--balloon`, `--mem-hotplug`, `--entropy`, `--mmds`) | Shipped |
| **1.0.0-beta** | Beta (not GA until KVM checklist green) | Pure `koto.yml`-only microVM image builder (`koto build`, zero Dockerfiles/daemons), two-step build vs auto-resolving `koto run` (local -> `koto.yml` build -> pure-Go OCI v2 pull), `koto-registry` v2 companion server (`koto-registry/`), end-to-end test suite (`e2e_test.go`), Firecracker `v1.19.0` Unix socket parity | Beta; see docs/BETA-CHECKLIST.md |

---

## Firecracker `v1.19.0` Verification Checklist (`[verify]`)

- [x] `koto version` reports `1.0.0-beta` and Firecracker `v1.19.0` target
- [x] `koto build -f koto.yml` builds microVM images strictly from `koto.yml` recipes (preserving `/init -> /sbin/tini` and `template.*` labels) without touching Dockerfiles or external daemons
- [x] `koto run` checks local store first, else builds from `koto.yml`, else pulls via pure-Go OCI Distribution v2
- [x] `koto run --pcie-hotplug-ports 2 ...` omits `pci=off` in `/boot-source` kernel args and allows `koto vm drive detach VM vol0 --force`
- [x] `koto vm machine-config set VM --cpu-template C3 --huge-pages 2M --track-dirty-pages` validates against Firecracker `/machine-config`
- [x] `koto vm enclave`, `koto vm pmem`, `koto vm device-passthrough`, `koto vm balloon hinting`, `koto vm hotplug-memory`, and `koto vm mmds config --disable-host-get` match Firecracker `1.19.0` Swagger schemas
- [x] `koto snapshot create VM --diff --sync-files` and `koto snapshot restore VM --mem-backend SharedMemfd --clock-realtime` match Firecracker `v1.19.0`
- [x] `koto apply -f koto.yml`, `koto diff -f koto.yml`, `koto get vm`, and `koto delete -f koto.yml` reconcile all declared resources cleanly
