# Firecracker upstream docs audit (1.19.0)

Credit: Janarthanan (@coffeeinit, Black Lover Tech).

Upstream `docs/` (firecracker-microvm/firecracker, v1.19.0) audited
against koto CLI/docs in 26 grouped rows below (43 named .md files +
api_requests/block-*, cpu_templates/*, nitro-sandboxes/* globs +
schema.json). Exhaustive re-verification 2026-12-18: 207 atomic
claims checked one by one; false/overstated claims found and fixed
(describe-snapshot passthrough, balloon resize PATCH CLI, doctor
hugetlb check, snapshot passthrough guard, cpu-template strict
validate) or corrected in this table. Swagger field
coverage: docs/FIRECRACKER-API-COVERAGE.md (28 paths, 45 operations).
Node/host metrics: `koto node metrics|logs|detail`, `koto metrics
host|node` — host RAM/CPU/load/uptime/disk/net, per-VM aggregate +
Firecracker process RSS/CPU, jailer, bridge/tap, storage breakdown,
human grouped + JSON numeric, no subset.

| Upstream doc | Koto coverage | Gap / status |
|---|---|---|
| jailer.md | Default-on when a usable jailer binary is present (warned unjailed fallback otherwise), uid/gid/chroot/netns/pid-ns/daemonize/cgroup-version, cpu/memory/pids/cpuset/weight, no-file/fsize, parent-cgroup + cpuset-mems (NUMA) | Covered |
| seccomp.md, seccompiler.md | Firecracker built-in filter by default (advanced); embedded basic JSON must be compiled with seccompiler-bin before use; `--no-seccomp`, `--seccomp-filter` compiled .bpf, profile validation + seccompiler guidance. No `--seccomp-level` exists upstream; koto level = logger | Covered, documented |
| snapshotting/snapshot-support.md | Create/restore/diff, overrides (network/vsock/drive/pmem), clock-realtime, huge-pages, sync, track-dirty | Covered |
| snapshotting/handling-page-faults…, shared-memfd.md | mem-backend File/Uffd/SharedMemfd flags | UFFD handler process is operator-provided; SharedMemfd experimental |
| snapshotting/snapshot-editor.md, versioning.md | `snapshot-editor` passthrough, `firecracker describe-snapshot`, restore pre-validation | Covered |
| snapshotting/network-for-clones.md, random-for-clones.md | Restore overrides (network/vsock/drive/pmem); restore is same-VM, reusing its TAP/IP/MAC/ports | Clone-to-new-VM (new IP/MAC/TAP, MMDS re-seed, guest UUID/host-key rotation) is not in v1; rotation is workload duty |
| network-setup.md, network-performance.md, api_requests/patch-network-interface.md | TAP/bridge/NAT/IPAM/DNS/port publish/multi-NIC/MTU, rx/tx rate limiters live PATCH, localhost isolation | Covered |
| vsock.md | Guest agent, CID, uds_path, vsock_override, `vm vsock connect VM PORT` host→guest stream | Raw generic vsock listen not in v1 |
| mmds/mmds-user-guide.md, mmds-design.md | MMDS V1/V2, disable_host_get, `--metadata` seed file, `--mmds-size-limit` | Covered |
| ballooning.md | amount/deflate/stats interval/hinting/reporting, stats show/PATCH, `vm balloon resize` PATCH amount | Covered; balloon is not a hard limit (cgroup memory is) |
| block.md, api_requests/block-*.md, patch-block.md | cache/io-engine/discard/num-queues/blk-size/topology/partuuid/socket vhost-user, live PATCH, hot-unplug force | Covered; known limit: jailed vhost-user socket not staged into chroot (socket drives need --no-jailer) |
| entropy.md | Entropy device + rate limiter | Covered |
| device-api.md (serial) | Serial path + rate limiter, console logs tail/rotation | Covered |
| pmem.md | Pmem add/rate-limit/override/hot-unplug | Covered |
| memory-hotplug.md | virtio-mem total/slot/block, requested PATCH, status | Covered |
| device-hotplug.md | pcie_hotplug_ports, `--enable-pci`, DELETE force | Covered, experimental upstream |
| device-passthrough.md | id+sbdf CLI, `--enable-pci`, snapshot create refuses while attached | VFIO host binding is operator setup |
| cpu_templates/*.md + schema.json | cpu-template list/show/init/validate (strict fields, register + bitmap checks)/helper, cpu-config modifiers | Covered (validate is structural, not full schema.json) |
| getting-started.md, rootfs-and-kernel-setup.md, kernel-policy.md, initrd.md, pvh.md | install.sh kernel pin+sha256, rootfs ext4/squashfs, boot args pci=off omitted when PCI on | PVH/FreeBSD not supported v1 |
| hugepages.md | huge-pages None/Transparent/2M + snapshot selection, doctor hugetlb pool check | Hugetlb pool sizing is host setup |
| logger.md, metrics.md, api_requests/actions.md | Logger/metrics persist/show/boot, emit_id/properties, FlushMetrics, vm metrics all fields, node metrics, SendCtrlAltDel via `vm action` (koto stop = guest SIGTERM via agent) | Covered |
| prod-host-setup.md, design.md | doctor preflight, jailer/seccomp defaults, egress isolation, metrics log cap (console rotation only with --log-max-size) | Covered |
| nitro-sandboxes/*.md | Enclave typed config + CLI | Nitro hardware/attestation deferred, not KVM-equivalent |
| gdb-debugging.md, tracing.md | — | Custom-build only, deferred |
| RELEASE_POLICY.md | Firecracker pinned 1.19.0, docs/COMPATIBILITY.md freeze policy | Covered |
| api-change-runbook.md, dev-machine-setup.md, formal-verification.md, fuzzing.md | — | Upstream contributor docs, N/A |

Process flags (outside swagger): `--api-sock --config-file --no-api
--metadata --mmds-size-limit --http-api-max-payload-size --boot-timer
--enable-pci --log-path --level --metrics-path --seccomp-filter
--no-seccomp` via `koto firecracker start VM`; `--describe-snapshot`
via `koto firecracker describe-snapshot FILE`; `--id` is the VM name
(jailer id). Companion binaries: jailer, snapshot-editor,
cpu-template-helper discovered on PATH with clear errors.

Remaining proof is host/KVM only: jailed boot, builder VM, DB matrix,
GitHub builds, balloon/hotplug/passthrough/enclave hardware.
