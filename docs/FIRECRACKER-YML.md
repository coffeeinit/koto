# firecracker.yml

One file: koto's two extras plus the official Firecracker
`FullVmConfiguration` keys (Firecracker v1.19.0 swagger,
`src/firecracker/swagger/firecracker.yaml`, vendored for the drift
test at `internal/fc/testdata/firecracker.yaml`).

- `build:` — ext4/squashfs image creation (koto extra).
- `networking.firewall:` — host nft allowlist, deny by default
  (koto extra; the guest cannot bypass it).
- Official keys: `balloon`, `drives`, `boot-source`, `cpu-config`,
  `enclave`, `logger`, `machine-config`, `metrics`,
  `memory-hotplug`, `mmds-config`, `network-interfaces`, `pmem`,
  `vsock`, `entropy`, `device-passthrough`.

`cpu-config` takes either an inline map or a string path to a JSON
file holding one `CpuConfig` object
(`cpu-config: cpu-config.json`, resolved relative to the yml file;
an unreadable or invalid file is a load error). `cpu-config` and
`machine-config.cpu_template` are alternatives — setting both is an
error.

See `examples/full-firecracker/`: `firecracker.yml` is the runnable
compatible subset; `catalogue-enclave.yml` and
`catalogue-passthrough.yml` carry the conflicting keys in runnable
shapes; `catalogue-all-keys.yml` is a labelled NON-RUNNABLE
all-15-keys catalogue that validation rejects.

## Defaults

Values applied when a field is omitted. "koto" defaults are filled
by koto before boot; "Firecracker" defaults are the v1.19.0 swagger
defaults Firecracker itself applies.

| Field | Default | Source |
|---|---|---|
| `machine-config.vcpu_count` | `1` | koto |
| `machine-config.mem_size_mib` | `256` | koto |
| `machine-config.smt` | `false` | Firecracker |
| `machine-config.cpu_template` | `None` (x86_64: `C3`/`T2`/`T2S`/`T2CL`/`T2A`; aarch64: `V1N1`) | Firecracker |
| `machine-config.huge_pages` | `None` (`Transparent`/`2M` need even `mem_size_mib`) | Firecracker |
| `machine-config.track_dirty_pages` | `false` | Firecracker |
| `machine-config.pcie_hotplug_ports` | `0` (range `0..31`) | Firecracker |
| `machine-config.mem_size_mib` cap | `1048576` (1 TiB) on x86_64, `1046528` (1022 GiB, Firecracker `DRAM_MEM_MAX_SIZE`) on aarch64 | koto / Firecracker |
| `drives[].cache_type` | `Unsafe` | Firecracker |
| `drives[].io_engine` | `Sync` | Firecracker |
| `drives[].image_format` | `Raw` (`Vmdk` must be read-only + `Sync`) | Firecracker |
| `drives[].blk_size` | `512` | Firecracker |
| `drives[].discard` | `false` | Firecracker |
| `drives[].num_queues` | single queue (max `vcpu_count`) | Firecracker |
| `balloon.amount_mib` | required when `balloon` is present (no default) | Firecracker |
| `balloon.deflate_on_oom` | `false` (koto fills the swagger-required field) | koto |
| `balloon.stats_polling_interval_s` | `0` (statistics off) | Firecracker |
| `balloon.free_page_reporting` / `free_page_hinting` | `false` | Firecracker |
| `memory-hotplug.slot_size_mib` | `128` | Firecracker |
| `memory-hotplug.block_size_mib` | `2` | Firecracker |
| `memory-hotplug.requested_size_mib` | `0` | Firecracker |
| `logger.level` | `Info` | Firecracker |
| `logger.show_level` / `show_log_origin` | `false` | Firecracker |
| `metrics.emit_id` | `false` | Firecracker |
| `metrics.properties` | none; values must be strings | Firecracker |
| `mmds-config.version` | `V1` | Firecracker |
| `mmds-config.ipv4_address` | `169.254.169.254` | Firecracker |
| `mmds-config.imds_compat` / `disable_host_get` | `false` | Firecracker |
| `network-interfaces[].mtu` | unset (guest default; range `68..65535`) | Firecracker |
| `vsock.guest_cid` | `3` | koto |
| `vsock.vsock_id` | `vsock0` | koto |
| `enclave.debug_mode` / `direct_mode` / `cpu_overcommit` / `cpu_accounting` / `hotplug_mode` | `false` (confidential mode is the default) | Firecracker |
| `*.dmb_size_mib` | `16` at attachment, confidential enclave only | Firecracker |
| `entropy` rate limiter | none (unlimited) | Firecracker |
| `networking.firewall` | deny by default (allowlist) | koto |

## Incompatibilities (rejected at load and at boot)

Firecracker v1.19.0 rejects these combinations at `InstanceStart`;
koto rejects them earlier, naming both fields:

- `enclave` vs `balloon`, `pmem`, `memory-hotplug`,
  `device-passthrough`, vhost-user (`socket`) drives, `huge_pages`,
  `track_dirty_pages`, `cpu_template`, `cpu-config`, `smt`,
  `pcie_hotplug_ports`, `mem_backend`. Enclave also needs even
  `mem_size_mib`; `enclave.cpu_ids` count must equal `vcpu_count`
  and `enclave.numa_nodes` totals must equal the machine config.
- Confidential enclave (default, `direct_mode: false`) vs `entropy`.
- `device-passthrough` vs `balloon`, `pmem`, `memory-hotplug`
  (virtio-mem).
- `dmb_size_mib` anywhere except a confidential enclave (not KVM,
  not `direct_mode: true`).
- `cpu_template` together with `cpu-config`.

## Clear errors instead of silent drops

These have no Firecracker equivalent in koto's build, so they are
errors naming the field, never no-ops:

- `machine-config.gdb_socket_path` — needs a custom Firecracker
  build with `--features gdb`; koto's Firecracker does not have it.
- `device-passthrough[].type` / `host_device` / `iommu_group` /
  `msi_vectors` / `bar_size_mib` — swagger `DevicePassthrough` is
  `id` + `sbdf` only.
- `entropy: {enabled: false, rate_limiter: ...}` — the limiter
  would never apply.
- vhost-user (`socket`) drives accept only `drive_id`, `partuuid`,
  `is_root_device`, `cache_type`, `socket`. `io_engine`,
  `num_queues`, `blk_size`, `image_format`, `rate_limiter`,
  `dmb_size_mib`, `discard`, `topology`, `is_read_only` and
  `path_on_host` on a socket drive are errors.
- Unknown keys anywhere, including inside `enclave.config`.
