# Koto CLI — Docker-Style Command Reference (Release 1)

**Release:** v1
**Target runtime:** Firecracker v1.19.0
**Status:** Implemented in large part; verification in progress (2026-12-18). Most commands exist in code; a command counts as implemented only when its tests pass (Appendix D). KVM/Firecracker 1.19 e2e verification is pending on a KVM host — do not call this GA until §30 passes there.
**Scope:** Single-host Firecracker microVM runtime.

Koto provides a Docker-style CLI for managing Firecracker microVMs.

It manages:

- Host setup and runtime processes.
- OCI images and image conversion.
- Linux kernels and root filesystems.
- Virtual machines.
- Firecracker configuration.
- Drives and persistent volumes.
- Host networking and VM networking.
- Vsock and guest-agent communication.
- Snapshots and checkpoints.
- Logs, metrics, and diagnostics.

Kubernetes-style resources and multi-node scheduling are reserved for v2.

Command inventory: **376 commands** (pull from public registries
such as docker.io/ghcr.io; koto has no registry of its own —
no push/login/logout/search).

---

# 1. CLI design rules

1. A VM represents one Firecracker microVM.
2. All VM resources use the `koto vm` namespace.
3. There is no `koto machine` command group.
4. Firecracker resource names are retained where useful.
5. Docker-style aliases map to one canonical command.
6. Command names and flags are separate.
7. Host operations and guest operations are separate.
8. Firecracker API operations must match the pinned runtime version.
9. Commands that require the guest agent must report an error when the agent is unavailable.
10. No command is considered implemented until its tests pass.

### Command tags

| Tag | Meaning |
|---|---|
| `[agent]` | Requires the Koto guest agent. |
| `[verify]` | Requires validation against the pinned Firecracker v1.19.0 binary. |
| `[host]` | Runs on the host. |
| `[runtime]` | Controls the Firecracker process or VM. |

---

# 2. Host setup

```text
koto init
koto install
koto uninstall
koto upgrade
koto version
koto doctor
koto diagnose
koto help

koto completion bash
koto completion zsh
koto completion fish

koto system info
koto system status
koto system start
koto system stop
koto system restart
koto system logs
koto system prune
koto system df

koto host top
```

### Responsibilities

- Detect KVM support.
- Detect the host kernel and architecture.
- Locate the Firecracker binary.
- Validate permissions.
- Prepare Koto state directories.
- Validate TAP and bridge support.
- Check Jailer requirements.
- Report missing dependencies.

---

# 3. Declarative resources

```text
koto apply -f <file>
koto diff -f <file>
koto delete -f <file>
koto get vm
```

Use these commands to manage declarative Koto configuration.

The bare `koto create` command is reserved for the Docker-style VM creation alias.

---

# 4. Images and builds

```text
koto build

koto build cache ls
koto build cache prune

koto image ls
koto image inspect <image>
koto image verify <image>
koto image tag <source> <target>
koto image rm <image>
koto image history <image>
koto image diff <image-a> <image-b>

koto image export <image>
koto image import <file>
koto image save <image>
koto image load <file>

koto image prune
koto image mount <image>
koto image unmount <image>

koto image convert <image>
koto image pull <image>
koto pull <image>
```

### Image responsibilities

Koto must manage:

- Pull from public OCI registries the user names (`docker.io/`
  default, `ghcr.io/`, `quay.io/`, ...) plus local OCI
  layouts/archives and Docker-save tarballs. Koto has no registry
  of its own: push/login/logout/search/registry/manifest are
  removed and error plainly.
- Manifest inspection (local layouts).
- Layer extraction.
- Image configuration.
- Root filesystem generation.
- Kernel compatibility.
- Image metadata.
- Image verification.
- Image export and import.

An OCI image is not automatically a Firecracker bootable image.

Koto must prepare a compatible root filesystem and boot configuration.

---

# 5. Kernels and root filesystems

```text
koto kernel ls
koto kernel add <path>
koto kernel inspect <name>
koto kernel rm <name>

koto vm rootfs set <name> <image>
koto vm rootfs inspect <name>
```

A Firecracker VM requires a compatible Linux kernel.

Koto must manage kernel images separately from application root filesystems.

---

# 6. Virtual machines

```text
koto vm create <name>
koto vm run <image>
koto vm up <name>

koto vm ls
koto vm inspect <name>
koto vm config <name>

koto vm start <name>
koto vm stop <name>
koto vm restart <name>
koto vm pause <name>
koto vm unpause <name>
koto vm hibernate <name>
koto vm wake <name>
koto vm kill <name>

koto vm rm <name>
koto vm rename <name> <new-name>
koto vm update <name>
koto vm resize <name>
koto vm clone <name> <new-name>

koto vm commit <name> <image>
koto vm diff <name>
koto vm export <name>
koto vm wait <name>
koto vm events <name>

koto vm logs <name>
koto vm stats <name>
koto vm metrics <name>
koto vm metrics export <name>
koto vm health <name>
koto vm top <name>

koto vm exec <name> <command>
koto vm cp <source> <destination>
koto vm attach <name>
koto vm console <name>
koto vm debug <name>

koto vm network ls <name>
koto vm network add <name> <network>
koto vm network remove <name> <network>

koto vm volume ls <name>
koto vm volume add <name> <volume>
koto vm volume remove <name> <volume>

koto vm drive ls <name>
```

### VM lifecycle rules

| Command | Meaning |
|---|---|
| `create` | Create a VM definition. |
| `run` | Create and start a VM from an image. |
| `start` | Start an existing stopped VM. |
| `stop` | Request a graceful shutdown where supported. |
| `pause` | Pause VM execution. |
| `unpause` | Resume VM execution. |
| `kill` | Stop the Firecracker process without promising guest shutdown. |
| `restart` | Restart an existing VM. |
| `rm` | Remove the VM and its Koto-managed runtime state. |

Removing a VM must not remove persistent volumes unless the user explicitly requests it.

`exec`, `cp`, `top`, and interactive guest access require the guest agent.

---

# 7. Firecracker machine configuration

```text
koto vm instance-info <vm>

koto vm machine-config show <vm>
koto vm machine-config set <vm>
koto vm machine-config patch <vm>

koto vm cpu-config show <vm>
koto vm cpu-config set <vm>

koto vm hotplug-memory show <vm>
koto vm hotplug-memory set <vm>

koto vm boot-source show <vm>
koto vm boot-source set <vm>

koto vm mmds show <vm>
koto vm mmds set <vm>

koto vm balloon show <vm>
koto vm balloon set <vm>
koto vm balloon stats <vm>

koto vm entropy show <vm>
koto vm entropy set <vm>

koto vm serial show <vm>
koto vm serial set <vm>

koto vm logger set <vm>

koto vm config show <vm>
koto vm config diff <vm>
koto vm config export <vm>
koto vm config apply <vm>
koto vm config validate <file>

koto vm enclave show <vm>
koto vm enclave set <vm>

koto vm pmem ls <vm>
koto vm pmem add <vm>
koto vm pmem inspect <vm> <id>
koto vm pmem rm <vm> <id> [--force]
koto vm pmem rate-limit set <vm> <id>

koto vm device-passthrough ls <vm>
koto vm device-passthrough add <vm>
koto vm device-passthrough inspect <vm> <id>
koto vm device-passthrough rm <vm> <id> [--force]

koto vm api raw <vm> GET <path>
koto vm api raw <vm> <METHOD> <path>
```

### Configuration responsibilities

Koto must validate:

- vCPU count.
- Memory size.
- Kernel path.
- Kernel boot arguments.
- Root drive.
- Additional drives.
- Network interfaces.
- Vsock configuration.
- CPU template.
- MMDS configuration.
- Balloon configuration.
- Serial output.
- Entropy device.
- Enclave configuration (1.19.0).
- Pmem devices (1.19.0).
- PCI device passthrough (1.19.0).

Configuration changes must be checked against the Firecracker API's runtime mutability rules.

`koto vm pmem rm` and `koto vm device-passthrough rm` use `DELETE /pmem/{id}` and `DELETE /device-passthrough/{id}`. Without `--force` they request a graceful detach (the guest must acknowledge); with `--force` the device is removed immediately. Both calls are non-blocking — poll `koto vm pmem inspect` / `koto vm device-passthrough inspect` for completion.

---

# 8. Drives, volumes, and storage

```text
koto vm drive ls <vm>
koto vm drive attach <vm> <drive-id> <path> [flags]
koto vm drive detach <vm> <drive-id> [--force]
koto vm drive inspect <vm> <drive-id>
koto vm drive update <vm> <drive-id>
koto vm drive rate-limit <vm> <drive-id>
koto vm drive topology <vm> <drive-id>

koto volume create <name>
koto volume ls
koto volume inspect <name>

koto volume attach <volume> <vm>
koto volume detach <volume> <vm>

koto volume resize <name>
koto volume clone <name> <new-name>

koto volume snapshot create <name>
koto volume snapshot ls <name>

koto volume backup <name>
koto volume restore <name>

koto volume check <name>
koto volume format <name>
koto volume mount <name>
koto volume unmount <name>
koto volume usage <name>
koto volume cp <source> <destination>

koto volume prune
koto volume rm <name>
```

### Drive configuration

```text
koto vm drive set-root <vm> <drive-id>
koto vm drive path set <vm> <drive-id> <path>
koto vm drive partuuid set <vm> <drive-id> <uuid>
koto vm drive readonly set <vm> <drive-id>
koto vm drive cache set <vm> <drive-id>
koto vm drive io-engine set <vm> <drive-id>
koto vm drive rate-limit set <vm> <drive-id>
koto vm drive rate-limit rm <vm> <drive-id>

# 1.19.0 drive fields
koto vm drive num-queues set <vm> <drive-id> <n>
koto vm drive blk-size set <vm> <drive-id> <n>
koto vm drive discard set <vm> <drive-id> [--on|--off]
koto vm drive image-format set <vm> <drive-id> <Raw|Vmdk>
koto vm drive dmb-size set <vm> <drive-id> <mib>
koto vm drive topology set <vm> <drive-id>
```

### Storage rules

- Images and volumes are separate resources.
- A root filesystem is not the same as a data volume.
- Persistent volumes must survive VM removal.
- Active volumes must not be formatted or restored without a safety check.
- A volume backup is not the same as a Firecracker VM snapshot.
- `koto vm drive detach` is a hot-unplug (`DELETE /drives/{id}`). Without `--force` it is graceful and waits for the guest to acknowledge; with `--force` it removes the device immediately. Both calls are non-blocking. The drive must be behind a PCIe root port (see `--pcie-hotplug-ports` on `koto vm machine-config set`).

---

# 9. Networking

```text
koto network create <name>
koto network ls
koto network inspect <name>
koto network connect <network> <vm>
koto network disconnect <network> <vm>
koto network update <name>

koto network rate-limit set <vm> <iface-id>

koto network policy ls
koto network policy create <name>
koto network policy update <name>
koto network policy rm <name>

koto network policy rule ls <name>
koto network policy rule add <name> <rule>
koto network policy rule rm <name> <rule-id>

koto network policy attach <policy> <network>
koto network policy detach <policy> <network>

koto network dns

koto network route ls
koto network route add
koto network route rm

koto network prune
koto network rm <name>

koto network group create <name>
koto network group ls
koto network group inspect <name>
koto network group attach <name> <vm>
koto network group detach <name> <vm>
koto network group rm <name>

koto port publish <vm> <host-port>:<guest-port>
koto port ls
koto port inspect <id>
koto port update <id>
koto port rm <id>

koto port-forward <vm> <host-port>:<guest-port>
```

### Network interfaces

```text
koto network tap create <name>
koto network tap ls
koto network tap rm <name>

koto network bridge create <name>
koto network bridge ls
koto network bridge rm <name>

koto network ip ls <network>
koto network ip alloc <network>
koto network ip release <network> <ip>

koto network nat enable <network>
koto network nat disable <network>

koto network firewall ls <network>
koto network firewall add <network> <rule>
koto network firewall rm <network> <rule-id>

koto vm network-interface ls <vm>
koto vm network-interface add <vm>
koto vm network-interface rm <vm> <iface-id> [--force]

koto vm network-interface mac set <vm> <iface-id> <mac>

koto vm network-interface rate-limit set <vm> <iface-id>
koto vm network-interface rate-limit rm <vm> <iface-id>
```

`koto vm network-interface rm` is a hot-unplug (`DELETE /network-interfaces/{id}`). Without `--force` the detach is graceful; with `--force` the device is removed immediately. The interface must be behind a PCIe root port.

### Network rate limits

The `rate-limit set` command accepts token-bucket flags per direction:

```text
--rx-bw <bytes> [--rx-refill <ms>] [--rx-burst <bytes>] [--rx-ops <n>] [--rx-ops-refill <ms>]
--tx-bw <bytes> [--tx-refill <ms>] [--tx-burst <bytes>] [--tx-ops <n>] [--tx-ops-refill <ms>]
```

`--rx-bw`/`--tx-bw` alone mean bytes per second (refill defaults to 1000ms).
At least one direction is required.

Changing one direction must leave the other direction unchanged.

Drive and pmem rate limits use the same buckets without a direction:
`--bw-size`, `--bw-refill`, `--one-time-burst`, `--ops-size`, `--ops-refill`
(`--bw-bytes` remains as an alias of `--bw-size`). Rate limits are stored on
the VM record, re-applied at boot, and PATCHed live when the VM is running.

### Firewall rules

Use this syntax:

```text
allow|deny tcp|udp PORT [to DESTINATION-CIDR]
```

Rules filter VM egress.

- Destination CIDR defaults to the network subnet.
- Destination CIDR must be inside the network subnet.
- Deny rules take precedence.
- If allow rules exist, unmatched new egress is denied.
- Established traffic is retained unless a deny rule applies.

These are Koto host firewall rules, not Firecracker API resources.

---

# 10. Vsock, MMDS, and console

```text
koto vm vsock ls <vm>
koto vm vsock inspect <vm>
koto vm vsock connect <vm> <port>
koto vm vsock listen <vm> <port>
koto vm vsock exec <vm> <command>
koto vm vsock set <vm>
koto vm vsock rm <vm>

koto vm mmds inspect <vm>
koto vm mmds enable <vm>
koto vm mmds disable <vm>
koto vm mmds version set <vm> <v1|v2>
koto vm mmds config show <vm>
koto vm mmds config set <vm>

koto vm mmds set <vm>
koto vm mmds get <vm>

koto console attach <vm>
koto console detach <vm>
koto console logs <vm>
koto console inspect <vm>
```

Firecracker supports one vsock device per VM.

Vsock is a transport. The Koto guest-agent protocol runs over it.

MMDS provides metadata to the guest. Koto manages the metadata content and its configuration.

`koto vm mmds config set` accepts `--disable-host-get` (1.19.0) to block `GET /mmds` from the host.

---

# 11. Snapshots and checkpoints

```text
koto snapshot create <vm>
koto snapshot ls
koto snapshot inspect <id>
koto snapshot restore <id>
koto snapshot export <id>
koto snapshot import <file>
koto snapshot prune

koto checkpoint create <vm>
koto checkpoint restore <id>
koto checkpoint ls
```

### Snapshot responsibilities

Koto must manage:

- Snapshot memory files.
- VM state files.
- Snapshot metadata.
- Source VM identity.
- Firecracker compatibility.
- Restore configuration.
- Snapshot storage paths.
- Snapshot cleanup.

A VM snapshot and a volume backup are different operations.

Snapshot compatibility must be checked before restore.

### `koto snapshot restore` flags (1.19.0)

```text
--resume                    resume the VM after load
--mem-backend <File|Uffd|SharedMemfd>
--clock-realtime            x86_64 only; advance kvmclock by wall-clock elapsed
--huge-pages <Snapshot|None|Transparent|2M>
--track-dirty-pages
--drive-override <drive-id>=<path-on-host>       (repeatable)
--pmem-override <id>=<path-on-host>              (repeatable)
--network-override <iface-id>=<host-dev-name>    (repeatable)
--vsock-override <uds-path>
```

---

# 12. Jailer

```text
koto jailer status
koto jailer inspect <vm>
koto jailer verify
koto jailer logs <vm>
koto jailer cleanup <vm>
koto jailer cgroups <vm>
koto jailer limits <vm>
koto jailer netns <vm>

koto jailer config set
koto jailer start <vm>
koto jailer stop <vm>
```

Koto must track Jailer process state.

Do not enable daemon mode until process tracking and recovery are reliable.

---

# 13. Guest agent

```text
koto agent install <vm>
koto agent status <vm>
koto agent restart <vm>
koto agent logs <vm>
```

The guest agent provides operations that Firecracker does not provide directly.

Agent-dependent commands include:

- Guest command execution.
- Guest file copy.
- Guest process information.
- Guest health checks.
- Guest statistics.
- Interactive guest operations.

Without an agent, these commands must return a clear error.

---

# 14. Observability

```text
koto system logs export

koto metrics host
koto metrics node <name>
koto metrics firecracker <vm>

koto debug
```

VM-specific observability:

```text
koto vm logs <name>
koto vm stats <name>
koto vm metrics <name>
koto vm metrics export <name>
koto vm health <name>
koto vm top <name>
```

The Firecracker metrics endpoint writes metrics to the configured metrics file. Koto must manage the file and expose useful metrics to the user.

---

# 15. Per-VM extended commands

```text
koto vm kernel set <name> <kernel>
koto vm kernel inspect <name>

koto vm boot-args set <name> <args>

koto vm env ls <name>
koto vm env set <name> <key>=<value>
koto vm env unset <name> <key>

koto vm ip <name>
koto vm ports <name>

koto vm label <name> <key>=<value>
koto vm unlabel <name> <key>
koto vm annotate <name> <key>=<value>

koto vm protect <name>
koto vm unprotect <name>
koto vm lock <name>
koto vm unlock <name>

koto vm restart-policy set <name> <policy>
koto vm health-check set <name>
koto vm wait-healthy <name>

koto vm reboot <name>
koto vm shutdown <name>
koto vm halt <name>

koto vm snapshot create <name>
koto vm snapshot restore <name> <snapshot-id>
koto vm snapshot ls <name>
koto vm snapshot rm <name> <snapshot-id>

koto vm balloon set <name>
koto vm balloon stats <name>

koto vm entropy show <name>
koto vm serial set <name>
koto vm hotplug-memory set <name>

koto vm vsock show <name>
koto vm mmds set <name>

koto vm jailer inspect <name>
koto vm logger set <name> <level>
koto vm metrics flush <name>

koto vm drive resize <name> <drive-id> --size <size>
koto vm drive grow-fs <name> <drive-id>

koto vm preset apply <name> <preset>
```

---

# 16. Per-image commands

```text
koto image instances <image>
koto image config <image>
koto image layers <image>
koto image size <image>
koto image digest <image>
koto image ref <image>

koto image label <image> <key>=<value>
koto image unlabel <image> <key>
koto image annotate <image> <key>=<value>

koto image promote <image>
koto image deprecate <image>

koto image cat <image> <path>
koto image ls-files <image> <path>

koto image export-rootfs <image>
koto image rebuild <image>
koto image cache clear <image>
```

---

# 17. Firecracker machine and API operations

```text
koto firecracker version
koto firecracker info

koto vm cpu-config show <vm>
koto vm cpu-config set <vm>

koto vm balloon hinting status <vm>
koto vm balloon hinting start <vm>
koto vm balloon hinting stop <vm>

koto vm balloon reporting enable <vm>
koto vm balloon reporting disable <vm>

koto vm mmds config show <vm>
koto vm mmds config set <vm>

koto vm enclave show <vm>
koto vm enclave set <vm>

koto vm action <vm> <FlushMetrics|InstanceStart|SendCtrlAltDel>
```

The command names above are proposed Koto interfaces.

Every action must be checked against the exact Firecracker v1.19.0 API.

---

# 18. Firecracker binary and process

```text
koto firecracker version
koto firecracker info
koto firecracker start <vm>
koto firecracker stop <vm>
koto firecracker describe-snapshot <file>
koto firecracker seccomp inspect <vm>
```

Koto manages the Firecracker process.

`koto firecracker start <vm>` accepts the Firecracker process flags in §27.
They are stored on the VM record and reused by later starts; passing an empty
value clears one. `--level` is the Firecracker *logger* level
(Error|Warning|Info|Debug|Trace|Off) and requires `--log-path`.
`--config-file` makes Firecracker configure and start the VM itself (Koto
sends no API configuration); `--no-api` requires `--config-file`. A custom
`--api-sock` is symlinked to the VM's canonical socket path. Host-path flags
(`--api-sock`, `--config-file`, `--log-path`, `--metrics-path`, `--no-api`)
are rejected for jailer VMs, whose Firecracker cannot see host paths.

It must track:

- Process ID.
- API socket.
- VM identity.
- Runtime directory.
- Jailer state.
- Exit status.
- Logs.
- Metrics.
- Resource ownership.

---

# 19. Firecracker companion tools

```text
koto snapshot-editor edit-memory <snapshot>
koto snapshot-editor rebase <base-snapshot> <diff-snapshot>
koto snapshot-editor info-vmstate <snapshot>

koto cpu-template list
koto cpu-template validate <file>
koto cpu-template helper <args>
```

These commands wrap companion tools where available.

They are not all Firecracker API endpoints.

Koto must check that the required companion binary exists before running the command.

---

# 20. Presets

```text
koto preset ls
koto preset create <name>
koto preset inspect <name>
koto preset rm <name>
```

A preset is a reusable VM configuration.

Example preset values:

- vCPU count.
- Memory size.
- Kernel.
- Root filesystem.
- Boot arguments.
- Network configuration.
- Drive configuration.

---

# 21. Docker Compose aliases

```text
koto compose up       -> koto apply -f
koto compose down     -> koto delete -f
koto compose ps       -> koto get vm
koto compose logs     -> koto logs
koto compose config   -> koto diff -f
koto compose build    -> koto build -f
koto compose restart  -> koto vm restart
koto compose stop     -> koto vm stop
koto compose start    -> koto vm start
koto compose exec     -> koto vm exec
koto compose rm       -> koto vm rm
koto compose top      -> koto vm top
```

Compose is an alias layer for declarative Koto resources.

It does not provide Kubernetes-style scheduling.

Compose fidelity rules: `${VAR}` interpolation, `env_file`, long-syntax
ports/volumes, `depends_on` conditions, `deploy.resources.limits`,
`container_name`, `healthcheck.test`, and service-name arguments
(`compose up|ps|logs|start|stop|restart|rm|top [SERVICE...]`) are supported.
A key Koto cannot honour (e.g. `privileged`, `build.dockerfile`, multiple
networks per service) is an error, never silently ignored; `x-*` extension
keys are allowed. Named volumes are created on `up`; networks must already
exist (`koto network create`).

---

# 22. Docker aliases

```text
koto run       -> koto vm run
koto create    -> koto vm create
koto ps        -> koto vm ls

koto images    -> koto image ls
koto tag       -> koto image tag
koto save      -> koto image save
koto load      -> koto image load
koto rmi       -> koto image rm

koto start     -> koto vm start
koto stop      -> koto vm stop
koto kill      -> koto vm kill
koto pause     -> koto vm pause
koto unpause   -> koto vm unpause
koto rm        -> koto vm rm
koto rename    -> koto vm rename
koto update    -> koto vm update
koto wait      -> koto vm wait

koto logs      -> koto vm logs
koto exec      -> koto vm exec
koto cp        -> koto vm cp
koto attach    -> koto vm attach
koto stats     -> koto vm stats
koto top       -> koto vm top
koto inspect   -> koto vm inspect

koto port      -> koto port ls
```

Aliases must call canonical commands. They must not implement a second copy of the same functionality.

---

# 23. Firecracker API coverage

This table maps proposed Koto commands to Firecracker resources.

It is a coverage checklist. Every row must pass integration tests against the pinned 1.19.0 binary before the corresponding command is marked implemented.

| Firecracker resource | Koto command | Validation |
|---|---|---|
| `/` | `koto vm instance-info` | `[verify]` |
| `/version` | `koto firecracker version` | `[verify]` |
| `/vm/config` | `koto vm config show` | `[verify]` |
| `/machine-config` | `koto vm machine-config` | `[verify]` |
| `/cpu-config` | `koto vm cpu-config` | `[verify]` |
| `/boot-source` | `koto vm boot-source` | `[verify]` |
| `/drives/{id}` (PUT, PATCH) | `koto vm drive` | `[verify]` |
| `/drives/{id}` (DELETE, hot-unplug) | `koto vm drive detach [--force]` | `[verify]` |
| `/network-interfaces/{id}` (PUT, PATCH) | `koto vm network-interface` | `[verify]` |
| `/network-interfaces/{id}` (DELETE, hot-unplug) | `koto vm network-interface rm [--force]` | `[verify]` |
| `/vsock` | `koto vm vsock` | `[verify]` |
| `/mmds` | `koto vm mmds` | `[verify]` |
| `/mmds/config` | `koto vm mmds config` | `[verify]` |
| `/logger` | `koto vm logger` | `[verify]` |
| `/metrics` | `koto metrics firecracker` | `[verify]` |
| `/balloon` | `koto vm balloon` | `[verify]` |
| `/balloon/statistics` | `koto vm balloon stats` | `[verify]` |
| `/balloon/hinting/start\|status\|stop` | `koto vm balloon hinting` | `[verify]` |
| `/entropy` | `koto vm entropy` | `[verify]` |
| `/serial` | `koto vm serial` | `[verify]` |
| `/hotplug/memory` | `koto vm hotplug-memory` | `[verify]` |
| `/enclave` | `koto vm enclave` | `[verify]` |
| `/pmem/{id}` | `koto vm pmem` | `[verify]` |
| `/device-passthrough/{id}` | `koto vm device-passthrough` | `[verify]` |
| `/snapshot/create` | `koto snapshot create` | `[verify]` |
| `/snapshot/load` | `koto snapshot restore` | `[verify]` |
| `/vm` (PATCH) | `koto vm pause`, `koto vm unpause` | `[verify]` |
| `/actions` (PUT) | `koto vm start`, `koto vm action` | `[verify]` |
| Jailer | `koto jailer` | `[verify]` |

### Important boundaries

- TAP creation is a host operation.
- Bridge creation is a host operation.
- NAT is a host operation.
- Firewall management is a host operation.
- Port publishing is a Koto networking operation.
- Guest command execution requires the guest agent.
- Guest file copying requires the guest agent.
- Volume formatting is a host storage operation.
- Snapshot editing may require a companion tool.

Do not map these operations directly to Firecracker API endpoints.

---

# 24. Duplicate command names resolved

| Name | Canonical behaviour |
|---|---|
| `koto logs` | Alias of `koto vm logs` |
| `koto top` | Alias of `koto vm top` |
| `koto stats` | Alias of `koto vm stats` |
| `koto metrics` | Host or resource metrics group |
| `koto vm metrics` | VM metrics |
| `koto vm drive list` | Use `koto vm drive ls` |
| `koto vm net list` | Use `koto network ls` |
| `koto image history` | Image history |
| `koto vm history` | Not defined in v1 |
| `koto create` | Docker alias for `koto vm create` |
| `koto apply` | Declarative resource creation and update |
| `koto vm enclave` | Nitro Enclave configuration (1.19.0 `/enclave` endpoint) |
| `koto vm device-passthrough` | PCI device passthrough via the 1.19.0 `/device-passthrough/{id}` endpoint — not a generic VFIO passthrough interface |

---

# 25. Guest-agent requirements

The following commands require a guest agent:

```text
koto vm exec
koto vm cp
koto vm top
koto vm attach
koto vm vsock exec
koto agent
koto compose exec
koto vm drive grow-fs
```

Without an agent:

- Return a clear error.
- Do not silently fall back to an unrelated operation.
- Do not claim that Firecracker provides a guest shell.
- Do not assume that the guest is reachable through SSH.

---

# 26. Runtime behaviour contract

## VM lifecycle

- `create` creates a VM definition.
- `run` creates and starts a VM.
- `start` starts a stopped VM.
- `pause` pauses VM execution.
- `unpause` resumes VM execution.
- `stop` requests a graceful shutdown where supported.
- `kill` stops the Firecracker process.
- `rm` removes the VM and its Koto-managed runtime state.

These operations are not interchangeable.

## Host and guest boundary

Firecracker runs on the host.

The guest runs its own Linux kernel and userspace.

The Firecracker API controls the VM and its virtual devices. It does not provide a general-purpose guest shell or file-copy API.

The Koto guest agent handles:

- Exec.
- Copy.
- Stats.
- Health.
- Process information.
- Guest management.

Vsock is the transport for guest-agent communication.

## Image and volume boundary

An image is a reusable boot artifact.

A volume stores persistent data.

A VM root filesystem and a data volume are different resources.

Image conversion must report:

- Source format.
- Target format.
- Conversion result.
- Unsupported metadata.
- Output size.

Do not silently convert a writable data volume into an immutable image.

## Firecracker API boundary

- Use the API schema that matches the exact Firecracker binary.
- Use the Firecracker API through its configured Unix domain socket.
- Keep Firecracker API types in one internal Go package.
- Keep Koto resource logic outside the API client.
- Check API field mutability before changing a running VM.
- Treat API timeouts as unknown outcomes until the VM state is checked.
- Do not retry state-changing operations blindly.

## Host networking and storage

Firecracker configures virtual network devices.

Koto manages:

- TAP devices.
- Bridges.
- IP allocation.
- Routes.
- NAT.
- Firewall rules.
- Port forwarding.

Firecracker attaches block devices.

Koto manages:

- Volume files.
- Filesystem creation.
- Mount operations.
- Backup.
- Restore.
- Cleanup.

---

# 27. Flags

Flags are part of the command interface. They are not separate commands.

| Command | Flags |
|---|---|
| `koto apply` | `-f` |
| `koto diff` | `-f` |
| `koto delete` | `-f` |
| `koto firecracker start <vm>` | `--api-sock`, `--boot-timer`, `--config-file`, `--http-api-max-payload-size`, `--level`, `--log-path`, `--metrics-path`, `--mmds-size-limit`, `--no-api`, `--no-seccomp`, `--seccomp-filter` |
| `koto image convert <image>` | `--rootfs-format` |
| `koto image export-rootfs <image>` | `-o` |
| `koto image promote <image>` | `--channel` |
| `koto jailer config set` | `--exec-file` |
| `koto metrics firecracker <vm>` | `--flush` |
| `koto network group create <name>` | `--vms` |
| `koto network policy update <name>` | `--default allow\|deny` |
| `koto network tap create <name>` | `--host-dev` |
| `koto preset create <name>` | `--cpus`, `--memory`, `--rootfs-format` |
| `koto snapshot restore <id>` | `--resume`, `--mem-backend`, `--clock-realtime`, `--huge-pages`, `--track-dirty-pages`, `--drive-override`, `--pmem-override`, `--network-override`, `--vsock-override` |
| `koto system logs export` | `-o` |
| `koto vm api raw <vm> <METHOD> <path>` | `--allow-write` |
| `koto vm balloon set <vm>` | `--target` |
| `koto vm boot-source set <vm>` | `--args`, `--kernel` |
| `koto vm config apply <vm>` | `-f` |
| `koto vm config export <vm>` | `-o` |
| `koto vm cpu-config set <vm>` | `-f` |
| `koto vm device-passthrough add <vm>` | `--id`, `--sbdf`, `--dmb-size` |
| `koto vm device-passthrough rm <vm> <id>` | `--force` |
| `koto vm drive attach <vm> <drive-id> <path>` | `--root`, `--readonly`, `--io-engine <Sync\|Async>`, `--cache <Unsafe\|Writeback>`, `--num-queues`, `--blk-size`, `--discard`, `--image-format <Raw\|Vmdk>`, `--dmb-size`, `--topology` |
| `koto vm drive cache set <vm> <drive-id>` | `--type` |
| `koto vm drive detach <vm> <drive-id>` | `--force` |
| `koto vm drive io-engine set <vm> <drive-id>` | `--engine` |
| `koto vm drive rate-limit set <vm> <drive-id>` | `--bw-refill`, `--bw-size`, `--one-time-burst`, `--ops-refill`, `--ops-size` |
| `koto vm drive readonly set <vm> <drive-id>` | `--on` |
| `koto vm drive resize <vm> <drive-id>` | `--size` |
| `koto vm enclave set <vm>` | `-f` |
| `koto vm export <name>` | `-o` |
| `koto vm hotplug-memory set <vm>` | `--size` |
| `koto vm logger set <vm>` | `--level` |
| `koto vm logs <name>` | `--follow`, `--since`, `--source`, `--tail` |
| `koto vm machine-config patch <vm>` | `-f` |
| `koto vm machine-config set <vm>` | `--vcpus`, `--memory`, `--smt`, `--cpu-template`, `--huge-pages`, `--track-dirty-pages`, `--pcie-hotplug-ports` |
| `koto vm metrics <name>` | `--interval`, `--watch` |
| `koto vm metrics export <name>` | `-o` |
| `koto vm mmds config set <vm>` | `--ipv4`, `--version`, `--disable-host-get` |
| `koto vm mmds set <vm>` | `-f` |
| `koto vm network-interface add <vm>` | `--host-dev`, `--mac`, `--mtu`, `--dmb-size` |
| `koto vm network-interface rate-limit set <vm> <iface-id>` | `--rx-bw`, `--rx-refill`, `--rx-burst`, `--rx-ops`, `--rx-ops-refill`, `--tx-bw`, `--tx-refill`, `--tx-burst`, `--tx-ops`, `--tx-ops-refill` |
| `koto vm network-interface rm <vm> <iface-id>` | `--force` |
| `koto vm pmem add <vm>` | `--id`, `--path`, `--root`, `--readonly` |
| `koto vm pmem rm <vm> <id>` | `--force` |
| `koto vm pmem rate-limit set <vm> <id>` | `--bw-refill`, `--bw-size`, `--one-time-burst`, `--ops-refill`, `--ops-size` |
| `koto vm resize <name>` | `--cpus`, `--memory` |
| `koto vm serial set <vm>` | `--output`, `--rate-size`, `--rate-refill-ms` |
| `koto vm vsock set <vm>` | `--uds-path`, `--cid`, `--dmb-size` |

Every flag must have:

- A documented type.
- A documented default.
- Input validation.
- A clear error message.
- A defined interaction with other flags.

Do not silently ignore unsupported flags.

---

# 28. Firecracker release verification

Target release: Firecracker v1.19.0.

The implementation must use the matching API schema.

The 1.19.0 Swagger is the source of truth. Each `[verify]` item below clears once its integration test passes against the pinned binary.

| Feature | Requirement |
|---|---|
| Machine configuration | Verify request and response schema (`pcie_hotplug_ports` is 1.19.0) |
| CPU configuration | Verify endpoint and supported templates |
| Drive updates | Verify mutable fields |
| Network updates | Verify mutable fields |
| Vsock | Verify configuration and lifecycle |
| MMDS | Verify metadata and version configuration (`disable_host_get` is 1.19.0) |
| Balloon | Verify endpoint and guest support (hinting/statistics) |
| Entropy | Verify availability |
| Serial | Verify configuration (rate_limiter) |
| Memory hotplug | Verify endpoint and guest support |
| Enclave | Verify endpoint and CPU pool behavior |
| Pmem | Verify endpoint and hot-unplug |
| Device passthrough | Verify endpoint and hot-unplug |
| Snapshots | Verify create and restore formats (SharedMemfd backend is 1.19.0) |
| Metrics | Verify flush operation |
| Jailer | Verify command-line options |
| Companion tools | Verify binary availability |

Mark uncertain operations `[verify]` until the exact binary and schema pass tests.

---

# 29. Release 1 implementation order

## P0 — Foundation

- `koto version`
- `koto doctor`
- Host architecture detection.
- KVM detection.
- Firecracker binary detection.
- Runtime directories.
- State database.
- Process tracking.

## P1 — Firecracker runtime

- Firecracker API client.
- Unix domain socket communication.
- Machine configuration.
- Boot source.
- Root drive.
- VM process lifecycle.
- VM state inspection.

## P2 — Images

- Public registry pull (docker.io/ghcr.io/...) + local OCI layout/archive import. No koto registry.
- Image manifest parsing.
- Layer extraction.
- Root filesystem conversion.
- Image metadata.
- Image verification.
- Local image storage.

## P3 — VM lifecycle

- Create.
- Run.
- Start.
- Stop.
- Pause.
- Resume.
- Kill.
- Inspect.
- Remove.

## P4 — Networking and volumes

- TAP creation.
- Bridge management.
- IP allocation.
- NAT.
- Firewall.
- Port publishing.
- Volume creation.
- Volume attachment.
- Volume detachment.

## P5 — Guest agent

- Vsock transport.
- Agent health.
- Exec.
- Copy.
- Stats.
- Process information.

## P6 — Operations

- Logs.
- Metrics.
- Snapshots.
- Checkpoints.
- Backup.
- Restore.
- Prune.
- Diagnostics.

## P7 — 1.19.0 features

- Enclave configuration.
- Pmem devices.
- Device passthrough.
- Pcie hotplug ports.
- Drive `num_queues`, `image_format`.
- Snapshot load `SharedMemfd` backend and overrides.

---

# 30. Release 1 acceptance checklist

A release candidate must pass these tests.

### Host

- [ ] Detect KVM.
- [ ] Detect Firecracker.
- [ ] Validate permissions.
- [ ] Prepare runtime directories.
- [ ] Recover stale runtime state.

### Images

- [ ] Pull OCI image.
- [ ] Extract image layers.
- [ ] Convert root filesystem.
- [ ] Verify image.
- [ ] Save image.
- [ ] Load image.

### VM

- [ ] Create VM.
- [ ] Start VM.
- [ ] Inspect VM.
- [ ] Pause VM.
- [ ] Resume VM.
- [ ] Stop VM.
- [ ] Restart VM.
- [ ] Remove VM.

### Networking

- [ ] Create TAP device.
- [ ] Attach network interface.
- [ ] Assign guest network configuration.
- [ ] Enable NAT.
- [ ] Publish a port.
- [ ] Remove network resources.

### Storage

- [ ] Create volume.
- [ ] Attach volume.
- [ ] Detach volume.
- [ ] Preserve volume after VM removal.
- [ ] Back up volume.
- [ ] Restore volume.

### Guest agent

- [ ] Connect over vsock.
- [ ] Check agent health.
- [ ] Execute command.
- [ ] Copy file into guest.
- [ ] Copy file from guest.
- [ ] Read guest statistics.

### Recovery

- [ ] Detect Firecracker process exit.
- [ ] Detect stale API socket.
- [ ] Detect stale PID.
- [ ] Recover incomplete VM state.
- [ ] Avoid deleting persistent volumes during recovery.

---

# 31. Release 1 non-goals

The following features are outside the v1 scope:

- Multi-node scheduling.
- Kubernetes controllers.
- Pods and deployments.
- Kubernetes services.
- Multi-host failover.
- Live migration.
- Automatic cluster management.
- General-purpose VFIO passthrough beyond the Firecracker `/device-passthrough/{id}` API.
- General-purpose guest shell through Firecracker.
- Guaranteed runtime changes to every VM configuration field.
- Guaranteed boot support for every OCI image.

These features require separate designs and release decisions.

---

# 32. Release compatibility policy

Koto v1 targets Firecracker v1.19.0.

Koto must:

1. Record the Firecracker binary version used by each VM.
2. Validate the API version before sending requests.
3. Reject unsupported API operations.
4. Report unsupported features clearly.
5. Use matching API types.
6. Test the supported host kernel and architecture.
7. Keep release-specific behaviour behind the Firecracker runtime package.

A release build must document:

- Supported Firecracker version.
- Matching API schema.
- Host kernel requirements.
- CPU architecture.
- KVM requirements.
- Jailer requirements.
- Required Linux permissions.
- Integration test results.

---

# 33. Final v1 scope

Koto v1 is a single-host microVM runtime with a Docker-style CLI.

Its primary workflow is:

```text
koto build -f firecracker-build.yml -t <image> .

koto run <image>

koto ps

koto exec <vm> <command>

koto port <vm>

koto stop <vm>

koto rm <vm>
```

Its primary technical responsibilities are:

```text
OCI image
    |
    v
Image extraction
    |
    v
Root filesystem conversion
    |
    v
Firecracker configuration
    |
    v
Firecracker microVM
    |
    +---- TAP networking
    |
    +---- Persistent volumes
    |
    +---- Vsock guest agent
    |
    +---- Logs and metrics
```

The first implementation target is a reliable single-host workflow:

**Pull image → Create VM → Boot VM → Connect guest agent → Publish port → Stop VM → Restart VM → Remove VM.**

Do not implement the entire command list before this workflow works.

---

# Appendix A — Commands that require the guest agent

| Command | Requirement |
|---|---|
| `koto vm exec` | Guest agent |
| `koto vm cp` | Guest agent |
| `koto vm top` | Guest agent |
| `koto vm attach` | Guest agent |
| `koto vm vsock exec` | Guest agent |
| `koto agent` | Guest agent |
| `koto compose exec` | Guest agent |
| `koto vm drive grow-fs` | Guest agent |

# Appendix B — Commands that require runtime verification

| Command | Verification |
|---|---|
| `koto vm cpu-config set` | CPU configuration API (`CpuConfig` schema) |
| `koto vm balloon set` | Balloon API |
| `koto vm balloon stats` | Balloon statistics API |
| `koto vm balloon hinting` | Balloon hinting support |
| `koto vm hotplug-memory set` | Memory hotplug API |
| `koto vm entropy set` | Entropy device support |
| `koto vm serial set` | Serial configuration (rate_limiter) |
| `koto vm drive io-engine set` | Drive I/O engine support |
| `koto vm drive detach` | Hot-unplug (`DELETE /drives/{id}`), graceful vs `--force` |
| `koto vm network-interface rm` | Hot-unplug (`DELETE /network-interfaces/{id}`), graceful vs `--force` |
| `koto vm enclave set` | Enclave configuration endpoint |
| `koto vm pmem add` / `rm` | Pmem endpoint + hot-unplug |
| `koto vm device-passthrough add` / `rm` | Passthrough endpoint + hot-unplug |
| `koto snapshot create` | Snapshot schema (`snapshot_type`, `sync_snapshot_files`) |
| `koto snapshot restore` | Restore schema (`SharedMemfd`, overrides) |

All verification runs against the pinned Firecracker v1.19.0 binary. An item stays `[verify]` until its integration test passes.

# Appendix C — Internal Go package layout

Suggested package boundaries:

```text
cmd/
    koto/

internal/
    cli/
    config/
    state/

    firecracker/
        client.go
        process.go
        machine.go
        drives.go
        network.go
        vsock.go
        snapshots.go
        enclave.go
        pmem.go
        passthrough.go

    runtime/
        vm.go
        lifecycle.go
        recovery.go

    image/
        layers.go
        convert.go
        store.go

    volume/
        volume.go
        filesystem.go
        backup.go

    network/
        tap.go
        bridge.go
        nat.go
        firewall.go
        ports.go

    guestagent/
        client.go
        protocol.go
        exec.go
        copy.go
        stats.go

    observability/
        logs.go
        metrics.go
```

The Firecracker package must provide a typed API client.

The runtime package must manage VM lifecycle.

The image package must manage OCI images and root filesystem conversion.

The guest-agent package must handle guest operations over vsock.

# Appendix D — Release 1 completion rule

The command list is a planned interface.

A command becomes implemented only when:

1. Its CLI syntax works.
2. Its arguments and flags are validated.
3. Its operation succeeds.
4. Its failure path returns a useful error.
5. Its resource state is consistent.
6. Its safety checks pass.
7. Its tests pass.

**A listed command is not proof of an implemented feature.**

