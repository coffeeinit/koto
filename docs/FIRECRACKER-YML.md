# firecracker.yml — run VM only, full schema

> **Plain truth:** Firecracker itself has **no build step and no
> YAML** — upstream it takes a JSON `--config-file` (or API calls)
> and a prebuilt ext4 rootfs. This `firecracker.yml` run file is
> koto's YAML spelling of that Firecracker schema: the
> `firecracker:` block accepts the Swagger `FullVmConfiguration`
> hyphen keys same-to-same (`machine-config`, `boot-source`, …),
> field names verbatim, plus a short honest list of koto-only
> additions (below). Image building is a separate koto CLI
> layer (`firecracker-build.yml`, like Docker build), not a
> Firecracker feature.

Two canonical files, split by purpose:

| File | Purpose | Command |
|---|---|---|
| `firecracker-build.yml` | Image build only (see [FIRECRACKER-BUILD-YML.md](FIRECRACKER-BUILD-YML.md)) | `koto build -f firecracker-build.yml -t name:tag .` |
| `firecracker.yml` | Run VM only: ALL Firecracker schema same-to-same + jailer + networks + mutable firewall | `koto run -f firecracker.yml` / `koto apply -f firecracker.yml` |

`koto.yml` is the deprecated legacy mixed alias — still accepted
everywhere, one-time warning; discovery is canonical first, then
`koto.yml`. CLI flags are overrides only. Unknown keys are an
**error** in both files. Build keys (`from`, `packages`, `images`,
…) in this file are accepted as carry-over — old mixed `koto.yml`
content moved as-is still loads here, nothing lost; canonical
placement is `firecracker-build.yml`. Old->new field mapping table:
[FIRECRACKER-BUILD-YML.md](FIRECRACKER-BUILD-YML.md#old-kotoyml---new-files-nothing-lost).
`x-*` extension keys are allowed anywhere.

Single VM: top-level fields (`name`, `image:` rootfs ref, `cpus`,
`firecracker:`, `jailer:`, `networking:`). Multi-VM: `koto: 1` +
`services:` / `defaults:` / `networks:` / `volumes:` / `kernels:`.

Koto is a CLI for Firecracker microVMs, like Docker CLI for
containers. Every field below maps to a Firecracker API call, a
jailer flag, or host setup (image/rootfs/TAP/bridge/nft/DNS).
Koto-only additions (no Swagger counterpart) are listed honestly
under "Koto-only additions" — the big one is the
`networking.firewall` allowlist.

## Why the name `networking:`

`networking` = where the VM may talk. `mode: allowlist` = the VM
may talk **only** to the listed sites/IPs. This feature exists for
AI agents: traffic must not go out except to listed destinations
(e.g. a Python agent only to PyPI, a Rust agent only to crates.io).
The baseline is baked into the image at build time
(`firecracker-build.yml`); the copy in this run file is the
host-operator mutable layer. The guest can never mutate either.

```yaml
networking:
  firewall:
    mode: allowlist        # deny | allowlist | allow-all
    allow_out: ["pypi.org:443", "files.pythonhosted.org:443"]  # egress
    allow_in: ["10.0.0.0/8:8080"]                             # ingress
```

Naming follows Firecracker/host terms: FC API is
`network-interfaces` (iface_id, host_dev_name, guest_mac,
rx/tx rate_limiter); FC docs say filtering guest egress traffic
with host **firewall rules** (nft recommended), ingress/egress.
FC itself has no allowlist/firewall config — it does not perform
network traffic filtering. Koto's `networking.firewall` allowlist
is a koto addition, enforced by host nft + DNS filter.

| mode | Meaning |
|---|---|
| `deny` (default, also when omitted) | No in/out at all. apt/apk/pip/npm/DNS fail. Baked into image. |
| `allowlist` | Only `allow_out`/`allow_in` entries (domain, `*.wildcard`, URL→host:port, IP, CIDR[:port[/proto]]). |
| `allow-all` | Explicit user decision: outbound open, inbound still deny, metadata/LAN/loopback still blocked. Baked `OPEN`, warnings. |

Legacy `firewall:`/`egress:` keys are a hard migration error
pointing here.

## Firecracker configuration: `firecracker:` block

Raw Firecracker config mirroring the official Swagger. The
canonical keys are the `FullVmConfiguration` hyphen keys,
same-to-same; underscore spellings are accepted aliases (spelling
one block both ways in one `firecracker:` is an error). Per
service, also under `defaults:` (inherited, service wins).
Worked example: `examples/swagger-hyphen/firecracker.yml`.

| Canonical (Swagger `FullVmConfiguration`) | Underscore alias | Notes |
|---|---|---|
| `machine-config` | `machine_config` | `cpu_template` ∈ `C3\|T2\|T2S\|T2CL\|T2A\|V1N1\|None` (or a `cpu_templates:` custom name) |
| `boot-source` | `boot_source` | |
| `cpu-config` | `cpu_config` | nested modifier keys strict (below) |
| `balloon` | — (same) | |
| `memory-hotplug` | `memory_hotplug` | + koto `requested_size_mib` (PATCH size) |
| `mmds-config` | `mmds` | + koto `data` seed |
| `network-interfaces` (array) | `network_interfaces`, singular `network_interface` (eth0) | entries carry `iface_id` + `host_dev_name`; eth0 applied, extras applied on their user-managed host TAPs |
| `drives` (array) | service `drives[]` | folded into the service drive list, applied at boot |
| `pmem` (array) | service `pmem[]` / `devices.pmem[]` | folded likewise |
| `device-passthrough` (array) | `device_passthrough`, service `devices.passthrough[]` | folded likewise; warns |
| `enclave`, `logger`, `metrics`, `vsock`, `entropy` | — (same) | |

The big example below uses the underscore aliases; both spellings
parse identically.

```yaml
services:
  agent:
    image: python-pypi:latest
    networking:
      firewall:
        mode: allowlist
        allow_out: ["pypi.org:443", "files.pythonhosted.org:443"]
    firecracker:
      machine_config:
        vcpu_count: 2
        mem_size_mib: 512
        smt: false
        cpu_template: C3          # C3|T2|T2S|T2CL|T2A|V1N1|None (or cpu_templates: custom name)
        huge_pages: "2M"          # None | Transparent | 2M
        track_dirty_pages: true
        pcie_hotplug_ports: 0
        mem_backend: {backend_type: SharedMemfd, backend_path: /dev/shm/vm}  # warns: guest memory shared with that process
      boot_source:
        kernel_image_path: /var/lib/koto/kernels/vmlinux
        boot_args: "console=ttyS0 reboot=k panic=1"
        initrd_path: ""
      cpu_config: {}              # inline custom CPU config (Swagger CpuConfig)
      balloon:
        amount_mib: 128
        deflate_on_oom: true
        stats_polling_interval_s: 5
        free_page_reporting: true
        free_page_hinting: false
      memory_hotplug:
        total_size_mib: 1024
        slot_size_mib: 128
        block_size_mib: 2
        requested_size_mib: 512
      entropy:
        enabled: true
        rate_limiter: {bandwidth: {size: 1048576, refill_time: 1000}, ops: {size: 100, refill_time: 1000}}
      serial:
        serial_out_path: /var/lib/koto/vms/agent/serial.log
        rate_limiter: {size: 1048576, refill_time: 1000}  # Swagger TokenBucket (single bucket)
      logger:
        log_path: /var/lib/koto/vms/agent/firecracker.log
        level: Info               # Error|Warning|Info|Debug|Trace|Off (case-insensitive, normalized)
        show_level: true
        show_log_origin: false
        module: ""
      metrics:
        metrics_path: /var/lib/koto/vms/agent/metrics.log
        emit_id: true
        properties: {service: agent}
      mmds:
        version: V2               # V1 | V2
        ipv4_address: 169.254.169.254
        network_interfaces: [eth0]
        imds_compat: false
        disable_host_get: true
        data: {agent: {role: python}, latest: {meta-data: {hostname: agent}}}
      vsock:
        guest_cid: 3
        uds_path: ""              # default: per-VM vsock.sock
        vsock_id: vsock0
        dmb_size_mib: 0
        disabled: false
      enclave:                    # Swagger EnclaveConfig fields directly
        cpu_ids: [0, 1]           # (presence implies enabled; enabled: false opts out)
        debug_mode: false
        direct_mode: false
        cpu_overcommit: false
        cpu_accounting: false
        hotplug_mode: false
        numa_nodes: []
      network_interface:          # eth0 (or network-interfaces: [{iface_id: eth0, ...}, {iface_id: eth1, host_dev_name: tap1}])
        iface_id: eth0            # singular block is eth0 only
        host_dev_name: ""         # default: koto-generated TAP name; set to override
        guest_mac: "06:00:AC:10:00:02"
        mtu: 1500                 # 0 (unset) or 68..65535
        dmb_size_mib: 0           # 0 or even 2..256 (also vsock/drives)
        rx_rate_limiter: {bandwidth: {size: 12500000, refill_time: 1000}}
        tx_rate_limiter: {bandwidth: {size: 12500000, refill_time: 1000}}
      root_drive:
        rate_limiter: {bandwidth: {size: 104857600, refill_time: 1000}, ops: {size: 1000, refill_time: 1000}}
      jailer:                     # also top-level / per-service jailer:, or shorthand jailer: true|false
        enabled: true
        id: agent                 # --id (default VM name)
        exec_file: /usr/local/bin/firecracker
        uid: auto                 # auto | nonzero uid (never root)
        gid: 10001                # nonzero
        chroot_base_dir: /srv/jailer   # absolute
        netns: /var/run/netns/agent
        new_pid_ns: true
        daemonize: false
        cgroup_version: 2
        parent_cgroup: ""
        resource_limits: {nofile: 1024, fsize: 0}
        cgroups: ["memory.max=536870912", "pids.max=512"]  # or map form
        extra_args: ["--cgroup", "cpu.weight=200"]  # allowlist: --cgroup/--resource-limit/--parent-cgroup/--netns/--cgroup-version/--new-pid-ns/--daemonize only
      seccomp:
        mode: advanced            # advanced | basic | off
        filter_path: ""
      # Firecracker process flags (argv, flat in firecracker:):
      api_sock: /run/agent/api.sock
      config_file: ""             # --config-file (FC JSON config)
      seccomp_filter: ""          # --seccomp-filter FILE
      enable_pci: false           # required for PCIe hotplug/passthrough
      log_path: ""                # --log-path (logger.log_path is the API form)
      metrics_path: ""
      level: Info                 # requires log_path
      show_level: false
      show_log_origin: false
      boot_timer: false
      http_api_max_payload_size: 1M
      mmds_size_limit: 512K
      no_api: false               # requires config_file
      metadata: ""                # --metadata FILE (MMDS seed)
```

Field names above are the Swagger names verbatim (`vcpu_count`,
`mem_size_mib`, `amount_mib`, `guest_cid`, `serial_out_path`, …).
Nested shapes are strict too: `cpu-config.cpuid_modifiers[]`
`{leaf, subleaf, flags, modifiers[{register: eax|ebx|ecx|edx,
bitmap}]}`, `msr_modifiers[]`/`reg_modifiers[]` `{addr, bitmap}`,
`vcpu_features[]` `{index, bitmap}`, `kvm_capabilities[]`, and
`enclave.numa_nodes[]` `{parent_numa, vcpu_count, mem_size_mib}` —
an unknown nested key is an error, never silently dropped.
Validations: `vcpu_count`/`cpus` ≤ 64, drive `num_queues` ≤
vCPUs, `huge_pages` ∈ None|Transparent|2M, `mtu` 0 or 68..65535,
`dmb_size_mib` (vsock/network/drive) 0 or even 2..256, logger
`level` case-insensitive normalized to the Swagger spelling
(incl. `Off`).

### Koto-only additions (no Swagger counterpart)

Honest list — everything else in `firecracker:` is Swagger:

- `networking.firewall` allowlist (`mode`, `allow_out`, `allow_in`)
  and `networks:` plumbing (driver/subnet/gateway/…) — host
  nft/DNS/bridge setup; Firecracker has no traffic filtering.
- `image:` (rootfs reference) and the service fields (`command`,
  `env`, `ports`, `volumes`, `replicas`, `ttl`, …) — Docker-like
  run config around the VM.
- `jailer:` block and `seccomp:` block — jailer/Firecracker argv,
  not API config.
- Flat process flags in `firecracker:` (`api_sock`, `config_file`,
  `seccomp_filter`, `enable_pci`, `log_path`, `metrics_path`,
  `level`, `show_level`, `show_log_origin`, `boot_timer`,
  `http_api_max_payload_size`, `mmds_size_limit`, `no_api`,
  `metadata`) — Firecracker argv, not Swagger.
- `entropy.enabled`, `vsock.disabled`, `enclave.enabled`/`config`,
  `mmds.data` (seed), `memory_hotplug.requested_size_mib` (the
  PATCH size), `root_drive.rate_limiter` convenience,
  `firecracker.serial` (Swagger has `PUT /serial` but
  `FullVmConfiguration` omits it), drive `volume`/`mount` and the
  `id`/`path`/`read_only`/`pci_address` aliases, passthrough
  extras (`type`, `host_device`, `iommu_group`, `msi_vectors`,
  `bar_size_mib`).

Device-API matrix: balloon / memory_hotplug / entropy / serial /
mmds / vsock endpoints require the device configured before boot —
on a running VM without it, koto errors naming the missing device
instead of forwarding an opaque Firecracker 400. Live hotplug
add/delete (drives, network interfaces, pmem, device-passthrough)
requires `machine_config.pcie_hotplug_ports > 0` (+ `enable_pci`).

Rate limiter shape everywhere (Firecracker `RateLimiter`):
`{bandwidth: {size, refill_time, one_time_burst}, ops: {size,
refill_time, one_time_burst}}` — bytes/ops per `refill_time` ms.

## Service fields (Docker-familiar + hardware)

```yaml
koto: 1
defaults: {cpus: 2, memory: 512M, networking: {firewall: {mode: deny}}}
services:
  app:
    image: app:latest
    command: ["/app"]
    entrypoint: ["/entry"]
    env: {KEY: value}
    env_file: [.env]
    user: "1000:1000"
    working_dir: /app
    hostname: app
    ports: ["127.0.0.1:8080:80"]
    volumes: ["data:/data:rw"]
    tmpfs: ["/tmp:size=64M"]
    networks: [app-net]
    ip: 172.24.0.10
    dns: [1.1.1.1]
    depends_on: [db]
    restart: always            # no | on-failure | always (supervisor restart policy)
    labels: {team: core}
    profile: ai-agent
    replicas: 3
    ttl: 30m
    cpus: 2
    memory: 512M
    kernel: vmlinux-6.1
    boot: {kernel: vmlinux-6.1, args: "console=ttyS0", initrd: "", init: /koto-init}
    drives:                       # Swagger Drive fields
      - drive_id: data
        path_on_host: /srv/data.img   # or volume: data + mount: /data (koto plumbing)
        is_root_device: false
        is_read_only: false
        discard: false
        num_queues: 2             # <= vcpu_count
        io_engine: Async          # Sync | Async
        cache_type: Unsafe        # Unsafe | Writeback
        image_format: Raw         # Raw | Vmdk
        blk_size: 512
        partuuid: ""
        socket: ""                # vhost-user-block socket instead of path_on_host
        dmb_size_mib: 0
        topology: {physical_block_exp: 0, alignment_offset: 0, min_io_size: 0, opt_io_size: 0}
        rate_limiter: {bandwidth: {size: 104857600, refill_time: 1000}}
    pmem:                         # Swagger Pmem fields (warns: device handed to guest)
      - id: pmem0
        path_on_host: /srv/pmem.img
        read_only: true
        root_device: false
    devices:
      passthrough:                # Swagger DevicePassthrough: id + sbdf only (warns)
        - id: gpu0
          sbdf: "0000:01:00.0"
    networking:
      firewall:
        mode: allowlist
        allow_out: ["api.openai.com:443"]
        allow_in: ["172.24.0.0/24:8080"]
```

Flat hardware shortcuts (`cpus`, `memory`, `vm: {smt, cpu_template,
cpu_config, huge_pages, track_dirty_pages, pcie_hotplug_ports}`,
`balloon: {amount_mib}`, `memory_hotplug: {total_size_mib}`,
`entropy: {enabled}`, `enclave: {enabled}`,
`metadata: {mmds: {version, disable_host_get}}`, `jailer:`,
`security:`, `seccomp:`) remain supported; `firecracker:` is the
complete form and wins on conflict within its block.

## Images (build) — other file

Image recipes live in `firecracker-build.yml`, not here:
`koto build -f firecracker-build.yml -t python-pypi:latest .`
bakes the networking baseline into the image. This file only
references the built image (`image: python-pypi:latest`).
See [FIRECRACKER-BUILD-YML.md](FIRECRACKER-BUILD-YML.md).

## boot-source defaults (kernel + boot_args)

`firecracker.boot_source` may be omitted entirely:

- `kernel_image_path` default is static: the koto-installed kernel
  `$KOTO_HOME/kernels/default/vmlinux`
  (`/var/lib/koto/kernels/default/vmlinux` unless `KOTO_HOME` is
  set; `$KOTO_KERNEL` and the host-config kernel override it, and
  `$KOTO_HOME/vmlinux` is the fallback when no default kernel is
  installed). Set `kernel_image_path:` per-VM to override, or
  `kernel: <name>` for a named installed kernel.
- `boot_args` default (assembled by koto):
  `console=ttyS0 reboot=k panic=1 pci=off i8042.noaux i8042.nomux i8042.nopnp i8042.dumbkbd ro root=/dev/vda rootfstype=squashfs init=/koto-init`
  (`pci=off` omitted when PCIe hotplug/passthrough is on,
  `rootfstype`/`rw` follow the rootfs, plus the static `ip=` arg
  when the VM has one). User `boot_args:` are **appended** to the
  default, never replace console/root/init; override the init path
  with `boot: {init: /path}`.
- `initrd_path` is optional; omitted = no initrd.

## Full Firecracker field table (vs Swagger)

Every in-scope Swagger definition, same-to-same field names.
`firecracker:` block per service (also `defaults:`, and top-level
for a single VM) with canonical hyphen keys (underscore aliases in
parentheses); drives/pmem/passthrough also work as service lists.
A vendored copy of the official swagger
(`internal/fc/testdata/firecracker.yaml`, Apache-2.0) plus drift
tests guard this table: every definition property must have an
exact fc JSON tag or a listed N/A, every `FullVmConfiguration`
key must be accepted above, and every Swagger enum must equal its
validation list.

| Swagger | firecracker.yml | Fields |
|---|---|---|
| MachineConfiguration | `firecracker.machine-config` (`machine_config`) | `vcpu_count` (≤64), `mem_size_mib`, `smt`, `cpu_template` (C3\|T2\|T2S\|T2CL\|T2A\|V1N1\|None), `huge_pages` (None\|Transparent\|2M), `track_dirty_pages`, `pcie_hotplug_ports` (0..31), `mem_backend {backend_type: SharedMemfd, backend_path}` (machine-config is SharedMemfd only; File\|Uffd are snapshot-load; warns) |
| BootSource | `firecracker.boot-source` (`boot_source`) | `kernel_image_path` (default above), `boot_args` (appended), `initrd_path` |
| Drive[] | `firecracker.drives[]` / service `drives[]` | `drive_id`, `path_on_host`, `is_root_device`, `is_read_only`, `partuuid`, `cache_type`, `discard`, `num_queues` (≤vcpus), `io_engine`, `image_format`, `blk_size`, `topology {physical_block_exp, alignment_offset, min_io_size, opt_io_size}`, `socket`, `dmb_size_mib`, `rate_limiter` (+ koto `volume`/`mount`) |
| NetworkInterface | `firecracker.network-interfaces[]` / singular `network_interface` (eth0) | `iface_id`, `host_dev_name`, `guest_mac`, `mtu` (0 or 68..65535), `dmb_size_mib` (0 or even 2..256), `rx_rate_limiter`, `tx_rate_limiter`; eth0 `host_dev_name` overrides koto's TAP name, extra interfaces need their user-managed `host_dev_name` |
| Vsock | `firecracker.vsock` | `guest_cid`, `uds_path`, `vsock_id`, `dmb_size_mib` (+ koto `disabled`) |
| Balloon | `firecracker.balloon` | `amount_mib`, `deflate_on_oom`, `stats_polling_interval_s`, `free_page_hinting`, `free_page_reporting` |
| EntropyDevice | `firecracker.entropy` | `rate_limiter` (+ koto `enabled`) |
| MmdsConfig + data | `firecracker.mmds-config` (`mmds`) | `version`, `network_interfaces`, `ipv4_address`, `imds_compat`, `disable_host_get` (+ koto `data` seed) |
| Logger | `firecracker.logger` | `log_path`, `level` (Error\|Warning\|Info\|Debug\|Trace\|Off, case-insensitive), `show_level`, `show_log_origin`, `module` |
| Metrics | `firecracker.metrics` | `metrics_path`, `emit_id`, `properties` |
| CpuConfig | `firecracker.cpu-config` (`cpu_config`) | `kvm_capabilities`, `cpuid_modifiers[{leaf, subleaf, flags, modifiers[{register: eax\|ebx\|ecx\|edx, bitmap}]}]`, `msr_modifiers[{addr, bitmap}]`, `reg_modifiers[{addr, bitmap}]`, `vcpu_features[{index, bitmap}]` (strict nested keys) |
| Pmem[] | `firecracker.pmem[]` / `pmem[]` / `devices.pmem[]` | `id`, `path_on_host`, `root_device`, `read_only`, `rate_limiter` |
| MemoryHotplugConfig | `firecracker.memory-hotplug` (`memory_hotplug`) | `total_size_mib`, `slot_size_mib`, `block_size_mib` (+ koto `requested_size_mib` PATCH size) |
| SerialDevice | `firecracker.serial` | `serial_out_path`, `rate_limiter` (TokenBucket `{size, refill_time, one_time_burst}`) |
| EnclaveConfig | `firecracker.enclave` | `cpu_ids`, `debug_mode`, `direct_mode`, `cpu_overcommit`, `cpu_accounting`, `hotplug_mode`, `numa_nodes [{parent_numa, vcpu_count, mem_size_mib}]` (strict nested keys) |
| DevicePassthrough[] | `firecracker.device-passthrough[]` / `devices.passthrough[]` | `id`, `sbdf` (warns: host PCI device handed to guest) |
| RateLimiter/TokenBucket | everywhere | `{bandwidth: {size, refill_time, one_time_burst}, ops: {...}}` |
| Process flags (argv) | flat in `firecracker:` | `api_sock`, `config_file`, `seccomp_filter`, `enable_pci`, `log_path`, `metrics_path`, `level`, `show_level`, `show_log_origin`, `boot_timer`, `http_api_max_payload_size`, `mmds_size_limit`, `no_api`, `metadata` |
| Jailer (argv) | `jailer:` top/service/`firecracker.jailer`, or `jailer: true\|false` | `enabled`, `id`, `exec_file`, `uid` (auto\|nonzero), `gid` (nonzero), `cgroup_version`, `cgroups[]`, `parent_cgroup`, `chroot_base_dir`, `netns`, `resource_limits {nofile, fsize}`, `daemonize`, `new_pid_ns`, `extra_args` (allowlisted) |
| — koto additions | `networking.firewall`, `networks:`, `image:`, `jailer:`, `seccomp:`, flat process flags, `entropy.enabled`, `vsock.disabled`, `mmds.data`, `root_drive` | see "Koto-only additions" above; firewall = mutable host-only layer over the baked baseline |

## apply: split-example auto-build + applied fields

`koto apply -f firecracker.yml` builds first when a wanted image
(single-VM `image:` or any service `image:`) is missing locally
and the sibling `firecracker-build.yml` defines it — no manual
build step, no registry pull for a locally-defined image.
`--dry-run` prints the planned `image/<ref> build` line. A service
`build: <context>` likewise builds from
`<context>/firecracker-build.yml` when its image is missing
(error if that file is absent). Images defined in the manifest's
own `images:` are built by the images step as before.

Fields apply now honours (previously parsed but dropped):
service `env_file:` (read relative to the manifest;
precedence env_file < top `env:` < service `env:`), service
`build:`, extra `networks:` entries beyond the first (eth1+ via
`--extra-network`), legacy `egress:` + `egress_deny:`,
`networks.<name>.labels` (persisted on the network record),
`kernels.<name>.url` (downloaded), `.sha256` (verified before
install; mismatch refuses), `.arch` (checked against the host).
`networks.<name>.ipv6_cidr` is parsed but **not supported**
(host networking is IPv4-only): apply fails loud naming the field
instead of silently dropping it. `volumes.<name>.mount` in
`koto: 1` warns — attach from a service `volumes:` instead.

Supervisor fields (`restart`, `ttl`, `stop_timeout`,
`protected`, `locked`) and vhost-user drive `socket:` are parsed,
validated and applied to the VM record / drive config; socket
drives must use an absolute path and cannot also set a
volume/host path, and `path_on_host`/`is_read_only` are omitted
on the wire for them.

## Swagger fields with no YAML spelling (N/A, by design)

Every *configurable* Swagger field has a YAML spelling above
(106/106 config properties, incl. `NetworkInterface.iface_id` /
`host_dev_name`).
The rest are runtime operations or response-only, not boot
config, so they are CLI/API only:

| Swagger | Why no YAML |
|---|---|
| `InstanceInfo`, `FirecrackerVersion`, `Error` | GET responses |
| `BalloonStats`, `BalloonHintingStatus`, `MemoryHotplugStatus` | GET responses (stats/status) |
| `BalloonUpdate`, `BalloonStatsUpdate`, `BalloonStartCmd`, `MemoryHotplugSizeUpdate` | live PATCH ops (`koto vm balloon/hotplug ...`); initial values are `firecracker.balloon` / `memory_hotplug.requested_size_mib` |
| `PartialDrive`, `PartialNetworkInterface`, `PartialPmem` | live PATCH ops (rate-limiter/path updates on a running VM) |
| `SnapshotCreateParams` (`snapshot_type` Full\|Diff), `SnapshotLoadParams` (snapshot `mem_backend` File\|Uffd\|SharedMemfd), `NetworkOverride`, `VsockOverride`, `DriveOverride`, `PmemOverride` | snapshot create/restore ops, not VM boot config |
| `InstanceActionInfo`, `Vm`, `UnplugParams` | action/state/unplug ops |
| `FullVmConfiguration` | GET /vm/config aggregate response — its hyphen keys are exactly the canonical `firecracker:` block keys above (note: upstream omits `serial` here too; koto adds `firecracker.serial`) |
| `CpuTemplate`, `DmbSizeMib`, `MmdsContentsObject` | enum/scalar/free-form types, spelled inline (`cpu_template:`, `dmb_size_mib:`, `mmds.data:`) |

## UI contract

List/inspect/status commands accept `--json` (stable fields, `[]`
when empty), exit codes 0/1/2/3/4/5, `KOTO_JSON_ERRORS=1` for
structured errors. See docs/UI-READINESS.md. A UI shells out to
`koto ... --json`; it never touches `api.sock` directly.


## networks: (plumbing) vs networking.firewall (policy)

Two different things, both in firecracker.yml, working together:

- `networks:` (plural) = IP plumbing: driver, subnet, gateway,
  isolate_localhost; service attaches with `networks: [name]` and
  optional static `ip:`.
- `networking.firewall` = policy allowlist: where the VM may talk.

```yaml
koto: 1
networks:
  app-net:
    driver: nat
    subnet: 172.24.0.0/24
    gateway: 172.24.0.1
    isolate_localhost: true
services:
  agent:
    image: python-pypi:latest
    networks: [app-net]
    ip: 172.24.0.10
    networking:
      firewall:
        mode: allowlist
        allow_out: ["pypi.org:443", "files.pythonhosted.org:443"]
        allow_in: []
```

Flow (outbound; inbound is reverse via allow_in/published ports):

```
guest eth0 -> TAP -> bridge app-net (172.24.0.0/24, gw .1)
  -> host firewall allowlist (per-VM nft chain, deny default)
  -> DNS filter (only allowlisted names resolve)
  -> NAT -> internet (only listed domain:port / IP)
```

Baked image networking.firewall = baseline. Host operator may
mutate the live per-VM firewall allowlist via CLI
(`koto network firewall allow add/remove/list <vm>`,
`mode`, `reset`); guest/AI can never mutate it. See SECURITY.md.
