# Koto CLI: Docker-Style Command List, Release 1 (v1)

Scope: microVM lifecycle, images, builds, networks, volumes, Firecracker configuration, guest access, logs, metrics, and host setup. Docker-style names are used where they exist. Kubernetes-style commands are in the v2 release file.


**Target runtime:** Firecracker v1.18.0
**Status:** Planned. No command is implemented.

1. A VM is one Firecracker microVM. All VM objects are under `koto vm`.
2. Koto keeps the Firecracker API name for each object. Example: `machine-config`, `boot-source`, `network-interface`, `hotplug-memory`, `balloon`, `mmds`, `vsock`, `instance-info`.
3. There is no `koto machine` group. Appendix H lists each old name and its new name.
4. Command lines hold command words and arguments only. Flags are listed in Appendix I.
5. An alias calls one canonical command. Section 26 lists the aliases.
6. `[agent]` means the command needs the guest agent. `[verify]` means the command depends on the pinned Firecracker release. Appendix J lists these tags.
---

## 1. Host setup

```text
koto init
koto install
koto uninstall
koto upgrade
koto version
koto doctor
koto help
koto login
koto logout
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

## 2. Declarative resources

```text
koto create
```

## 3. Images and builds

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
koto image pull <image>
koto image push <image>
koto image convert <image>
koto registry ls
koto registry add <name> <url>
koto registry inspect <name>
koto registry login <name>
koto registry logout <name>
koto registry rm <name>
koto registry search <term>
```

## 4. Kernels and root filesystems

```text
koto kernel ls
koto kernel add <path>
koto kernel inspect <name>
koto kernel rm <name>
koto vm rootfs set <name> <image>
koto vm rootfs inspect <name>
```

## 5. Virtual machines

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
koto vm migrate <name>
koto vm network ls <name>
koto vm network add <name> <network>
koto vm network remove <name> <network>
koto vm volume ls <name>
koto vm volume add <name> <volume>
koto vm volume remove <name> <volume>
koto vm drive ls <name>
```

Docker-style aliases for section 5 are in section 28.

## 6. Firecracker machine configuration

```text
koto vm instance-info <vm>
koto vm machine-config show <vm>
koto vm machine-config set <vm>
koto vm cpu-config set <vm> <template>
koto vm hotplug-memory show <vm>
koto vm hotplug-memory set <vm>
koto vm boot-source show <vm>
koto vm boot-source set <vm>
koto vm mmds show <vm>
koto vm balloon show <vm>
koto vm balloon set <vm>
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
koto vm api raw <vm> GET <path>
koto vm api raw <vm> <METHOD> <path>
```

## 7. Drives, volumes, and storage

```text
koto vm drive ls <vm>
koto vm drive attach <vm> <path>
koto vm drive detach <vm> <drive-id>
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

## 8. Networking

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

## 9. Vsock, MMDS, and console

```text
koto vm vsock ls <vm>
koto vm vsock inspect <vm>
koto vm vsock connect <vm> <port>
koto vm vsock listen <vm> <port>
koto vm vsock exec <vm> <command>
koto vm mmds inspect <vm>
koto vm mmds enable <vm>
koto vm mmds disable <vm>
koto vm mmds version set <vm> <v1|v2>
koto vm mmds set <vm>
koto vm mmds get <vm>
koto console attach <vm>
koto console detach <vm>
koto console logs <vm>
koto console inspect <vm>
```

## 10. Snapshots and checkpoints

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

## 11. Jailer

```text
koto jailer status
koto jailer inspect <vm>
koto jailer verify
koto jailer logs <vm>
koto jailer cleanup <vm>
koto jailer cgroups <vm>
koto jailer limits <vm>
koto jailer netns <vm>
```

## 18. Guest agent

```text
koto agent install <vm>
koto agent status <vm>
koto agent restart <vm>
koto agent logs <vm>
```

## 20. Observability

```text
koto system logs export
koto metrics host
koto metrics node <name>
koto metrics firecracker <vm>
koto debug
```

## 25. Docker Compose names (aliases)

```text
koto compose up       -> koto apply -f
koto compose down     -> koto delete -f
koto compose ps       -> koto get vm
koto compose logs     -> koto logs
koto compose config   -> koto diff -f
koto compose build    -> koto build -f
koto compose pull     -> koto image pull
koto compose restart  -> koto vm restart
koto compose stop     -> koto vm stop
koto compose start    -> koto vm start
koto compose exec     -> koto vm exec
koto compose rm       -> koto vm rm
koto compose top      -> koto vm top
```

## 26. Docker aliases (top level)

```text
koto run       -> koto vm run
koto create    -> koto vm create
koto ps        -> koto vm ls
koto images    -> koto image ls
koto pull      -> koto image pull
koto push      -> koto image push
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
koto up        -> koto apply -f
koto down      -> koto delete -f
```

---

## Appendix A: Firecracker coverage check

Each row maps a Firecracker API resource to Koto. Verify each row against the pinned Firecracker release before implementation.

| Firecracker resource | Koto command group | Status |
|---|---|---|
| `/machine-config` | `koto vm machine-config show`, `koto vm machine-config show` | Covered |
| `/cpu-config` (CPU template) | `koto vm machine-config show-template` | Added. `[verify]` |
| `/boot-source` | `koto vm boot-source show` | Covered |
| `/drives/{id}` | `koto vm drive`, `koto vm drive` | Covered |
| `/network-interfaces/{id}` | `koto network`, `koto vm network` | Covered |
| Rate limiters (drive, net) | `koto vm drive rate-limit`, `koto network rate-limit` | Covered |
| `/vsock` | `koto vsock` | Covered |
| `/mmds` and MMDS version | `koto mmds`, `koto vm mmds version` | Added |
| `/logger` | `koto vm logger` | Covered |
| `/metrics` (flush) | `koto metrics firecracker --flush` | Added |
| `/balloon` | `koto vm balloon` | Added. `[verify]` |
| `/entropy` | `koto vm entropy` | Added. `[verify]` |
| `/serial` | `koto vm serial` | Added. `[verify]` |
| `/hotplug/memory` | `koto vm machine-config show-hotplug` | Added. `[verify]` |
| `/snapshot/create`, `/snapshot/load` | `koto snapshot` | Covered |
| `/vm` (Paused, Resumed) | `koto vm pause`, `koto vm unpause` | Covered |
| `/actions` (InstanceStart) | `koto vm start`, `koto vm run` | Covered |
| `/actions` (SendCtrlAltDel) | `koto vm stop` (graceful) | Covered |
| `/instance-info` | `koto vm inspect` | Covered |
| Jailer | `koto jailer` | Covered |
| vhost-user drive backend | Not in list | External. Add only with a backend process design. |
| PCI and VFIO passthrough | Removed | Firecracker does not support VFIO passthrough. |
| Nitro Sandbox | Removed | Cloud-specific. Not a Firecracker command. |

## Appendix B: MicroVM items added in this version

| Item | Reason |
|---|---|
| `koto kernel *` | Firecracker needs a kernel file for boot. |
| `koto vm rootfs *` | Root drive is set per VM. |
| `koto vm resize` | Changes vCPU and memory of a VM. |
| `koto vm network *`, `koto vm volume *`, `koto vm drive ls` | Per-VM attachments. |
| `koto network group *` | Groups VMs on one network. |
| `koto vm balloon`, `entropy`, `serial`, `memory-hotplug`, `cpu-template` | Firecracker device and machine options. |
| `koto vm api raw` | Debug access to the Firecracker API. Read-only by default. |
| `koto agent *` | Guest agent for `exec`, `cp`, `top`, `attach`. |
| `koto vm commit`, `diff`, `export`, `rename`, `wait` | Docker parity for VMs. |

## Appendix C: Duplicate names resolved

| Name | Decision |
|---|---|
| `koto logs` | Alias of `koto vm logs`. Host logs use `koto system logs`. |
| `koto top` | Alias of `koto vm top`. Host view uses `koto host top`. |
| `koto stats` | Alias of `koto vm stats`. |
| `koto metrics vm <name>` | Removed. Use `koto vm metrics <name>`. |
| `koto vm drive list` | Removed. Use `koto vm drive ls`. |
| `koto vm net list` | Removed. Use `koto network ls` or `koto vm network ls`. |
| `koto history` | Resource history only. Image history uses `koto image history`. |
| `koto doctor` | Listed once. |
| `koto device *` | Removed. Firecracker has no passthrough. |
| `koto enclave` | Removed. |

## Appendix D: Commands that need the guest agent

`koto vm exec`, `koto vm cp`, `koto vm top`, `koto vm attach`, `koto vm vsock exec`, `koto agent *`, and `koto compose exec`.

Without an agent, these commands must return a clear error. They must not fail silently.

---

## 27. Per-VM extended commands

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
koto vm balloon statistics <name>
koto vm entropy show <name>
koto vm serial set <name>
koto vm hotplug-memory set <name>
koto vm vsock show <name>
koto vm mmds set <name>
koto vm jailer inspect <name>
koto vm logger set <name> <level>
koto vm metrics flush <name>
koto vm device ls <name>
koto vm disk resize <name> <drive-id>
koto vm disk grow-fs <name> <drive-id>
koto vm preset apply <name> <preset>
```

## 28. Per-image commands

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

## 31. Networks, interfaces, IP, and firewall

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
koto vm network-interface rm <vm> <iface-id>
koto vm network-interface mac set <vm> <iface-id> <mac>
koto vm network-interface rate-limit set <vm> <iface-id>
koto vm network-interface rate-limit rm <vm> <iface-id>
```

## 32. Drives, cache, I/O engine, and rate limits

```text
koto vm drive set-root <vm> <drive-id>
koto vm drive path set <vm> <drive-id> <path>
koto vm drive partuuid set <vm> <drive-id> <uuid>
koto vm drive readonly set <vm> <drive-id>
koto vm drive cache set <vm> <drive-id>
koto vm drive io-engine set <vm> <drive-id>
koto vm drive rate-limit set <vm> <drive-id>
koto vm drive rate-limit rm <vm> <drive-id>
```

## 33. Vsock detail

```text
koto vm vsock set <vm>
koto vm vsock rm <vm>
```

Firecracker supports one vsock device for each VM. Do not add a second vsock device.

## 34. Firecracker machine-config and API detail

```text
koto firecracker version <vm>
koto vm cpu-config show <vm>
koto vm cpu-config set <vm>
koto vm balloon hinting status <vm>
koto vm balloon hinting start <vm>
koto vm balloon hinting stop <vm>
koto vm balloon reporting enable <vm>
koto vm balloon reporting disable <vm>
koto vm mmds config show <vm>
koto vm mmds config set <vm>
koto vm action <vm> <FlushMetrics|InstanceStart|SendCtrlAltDel>
koto vm machine-config patch <vm>
```

## 35. Firecracker binary and process

```text
koto firecracker version
koto firecracker info
koto firecracker start <vm>
koto firecracker stop <vm>
koto firecracker describe-snapshot <file>
koto firecracker seccomp inspect <vm>
```

## 36. Firecracker companion tools

```text
koto snapshot-editor edit-memory <snapshot>
koto snapshot-editor rebase <base-snapshot> <diff-snapshot>
koto snapshot-editor info-vmstate <snapshot>
koto cpu-template list
koto cpu-template validate <file>
koto cpu-template helper <args>
```

## 37. Jailer configuration and control

```text
koto jailer config set
koto jailer start <vm>
koto jailer stop <vm>
```

Koto should block daemon mode for Jailer until process tracking is reliable.

## 38. Nodes, presets, and per-node resources

```text
koto preset ls
koto preset create <name>
koto preset inspect <name>
koto preset rm <name>
```

## Appendix E: Firecracker official resource coverage (added)

| Firecracker resource or tool | Koto command group | Status |
|---|---|---|
| `GET /` (instance info) | `koto vm instance-info` | Added |
| `GET /version` | `koto firecracker version` | Added |
| `GET /vm/config` | `koto vm config show` | Added |
| `PATCH /machine-config` | `koto vm machine-config patch` | Added |
| `PUT /cpu-config` | `koto vm cpu-config set` | Added. `[verify]` |
| `PATCH /drives/{id}` | `koto vm drive path set`, `koto vm drive rate-limit set` | Added |
| `PATCH /network-interfaces/{id}` | `koto vm network-interface rate-limit set` | Added |
| `PUT /mmds/config` | `koto vm mmds config set` | Added |
| `PATCH /balloon` | `koto vm balloon set` | Added. `[verify]` |
| `GET /balloon/statistics` | `koto vm balloon stats` | Added. `[verify]` |
| `PATCH /balloon/hinting/*` | `koto vm balloon hinting *` | Added. `[verify]` |
| `PUT /hotplug/memory` | `koto vm memory-hotplug set` | Added. `[verify]` |
| `PUT /snapshot/create` (diff type) | `koto snapshot create`, `koto snapshot create` | Added |
| `PUT /snapshot/load` (uffd backend) | `koto snapshot restore --uffd <socket>` | Added. `[verify]` |
| `PUT /actions` (FlushMetrics) | `koto vm action <vm> FlushMetrics`, `koto vm metrics flush` | Added |
| `PUT /actions` (SendCtrlAltDel) | `koto vm reboot`, `koto vm halt` | Added |
| Firecracker CLI flags | `koto firecracker start` | Added |
| `snapshot-editor` tool | `koto snapshot-editor *` | Added |
| `cpu-template-helper` tool | `koto cpu-template *` | Added |
| Jailer CLI flags | `koto jailer config set *` | Added |

## Appendix G: Alias and duplicate rules (version 2)

| Rule | Result |
|---|---|
| `koto logs`, `koto top`, `koto stats`, and `koto doctor` each appear once | Section 20 and 2 hold the canonical or alias form. Duplicates removed. |
| `koto scale` (generic) | Calls the resource's own scale command. |
| `koto vm env *` | Writes metadata. Does not use the guest agent. |
| `koto vm shutdown` | Uses the guest agent when present. Falls back to `koto vm reboot` or `halt` behaviour when no agent exists. |

## Appendix H: Old name to new name

| Old name (v2) | New name (v3) |
|---|---|
| `koto machine inspect / info / metadata` | `koto vm instance-info / koto vm mmds show` |
| `koto machine cpu, memory, cpu set, memory set` | `koto vm machine-config show / set` |
| `koto machine smt, dirty-pages, huge-pages set` | `koto vm machine-config set (flags)` |
| `koto machine patch` | `koto vm machine-config patch` |
| `koto machine boot, boot set` | `koto vm boot-source show / set` |
| `koto machine cpu-template set, cpu-config` | `koto vm cpu-config show / set` |
| `koto machine memory-hotplug` | `koto vm hotplug-memory show / set` |
| `koto machine balloon, balloon set, balloon hinting, reporting` | `koto vm balloon show / set / hinting / reporting` |
| `koto machine entropy inspect / set` | `koto vm entropy show / set` |
| `koto machine serial inspect / set` | `koto vm serial show / set` |
| `koto machine logger set` | `koto vm logger set` |
| `koto machine config show / diff / export / apply / validate` | `koto vm config show / diff / export / apply / validate` |
| `koto machine vm-config show` | `koto vm config show` |
| `koto machine api raw` | `koto vm api raw` |
| `koto machine mmds config show / set` | `koto vm mmds config show / set` |
| `koto machine action` | `koto vm action` |
| `koto machine snapshot-type set` | `koto snapshot create (flag --type)` |
| `koto machine version` | `koto firecracker version` |
| `koto drive *` | `koto vm drive *` |
| `koto network iface *` | `koto vm network-interface *` |
| `koto vsock *` | `koto vm vsock *` |
| `koto mmds *` | `koto vm mmds *` |
| `koto vm log-level set` | `koto vm logger set` |
| `koto vm memory-hotplug *` | `koto vm hotplug-memory *` |
| `koto vm balloon stats` | `koto vm balloon statistics` |
| `koto vm vsock inspect` | `koto vm vsock show` |
| `koto vm entropy inspect` | `koto vm entropy show` |
| `koto vm device ls` | `removed (not a Firecracker object)` |

## Appendix I: Flags

Flags are not commands. Each row shows the command and its flags. Values are shown in the command text, not here.

| Command | Flags |
|---|---|
| `koto create` | `-f` |
| `koto firecracker start <vm>` | `--api-sock`, `--boot-timer`, `--config-file`, `--http-api-max-payload-size`, `--level`, `--log-path`, `--metrics-path`, `--mmds-size-limit`, `--no-api`, `--no-seccomp`, `--seccomp-filter` |
| `koto image convert <image>` | `--rootfs-format` |
| `koto image export-rootfs <image>` | `-o` |
| `koto image promote <image>` | `--channel` |
| `koto jailer config set` | `--exec-file` |
| `koto metrics firecracker <vm>` | `--flush` |
| `koto network group create <name>` | `--vms` |
| `koto network tap create <name>` | `--host-dev` |
| `koto preset create <name>` | `--cpus`, `--memory`, `--rootfs-format` |
| `koto system logs export` | `-o` |
| `koto vm api raw <vm> <METHOD> <path>` | `--allow-write` |
| `koto vm balloon set <name>` | `--target` |
| `koto vm balloon set <vm>` | `--target` |
| `koto vm boot-source set <vm>` | `--args`, `--kernel` |
| `koto vm config apply <vm>` | `-f` |
| `koto vm config export <vm>` | `-o` |
| `koto vm cpu-config set <vm>` | `-f` |
| `koto vm disk resize <name> <drive-id>` | `--size` |
| `koto vm drive cache set <vm> <drive-id>` | `--type` |
| `koto vm drive io-engine set <vm> <drive-id>` | `--engine` |
| `koto vm drive rate-limit set <vm> <drive-id>` | `--bw-refill`, `--bw-size`, `--one-time-burst`, `--ops-refill`, `--ops-size` |
| `koto vm drive readonly set <vm> <drive-id>` | `--on` |
| `koto vm export <name>` | `-o` |
| `koto vm hotplug-memory set <name>` | `--size` |
| `koto vm hotplug-memory set <vm>` | `--size` |
| `koto vm logger set <vm>` | `--level` |
| `koto vm logs <name>` | `--follow`, `--since`, `--source`, `--tail` |
| `koto vm machine-config patch <vm>` | `-f` |
| `koto vm machine-config set <vm>` | `--vcpus` |
| `koto vm metrics <name>` | `--interval`, `--watch` |
| `koto vm metrics export <name>` | `-o` |
| `koto vm migrate <name>` | `--to` |
| `koto vm mmds config set <vm>` | `--ipv4`, `--version` |
| `koto vm mmds set <name>` | `-f` |
| `koto vm mmds set <vm>` | `-f` |
| `koto vm network-interface add <vm>` | `--host-dev` |
| `koto vm network-interface rate-limit set <vm> <iface-id>` | `--rx-bw`, `--tx-bw` |
| `koto vm resize <name>` | `--cpus`, `--memory` |
| `koto vm serial set <name>` | `--out-file` |
| `koto vm serial set <vm>` | `--output` |
| `koto vm vsock set <vm>` | `--uds-path` |

## Appendix J: Tags

| Command | Tag |
|---|---|
| `koto vm attach <name>` | `[agent]` |
| `koto vm balloon hinting start <vm>` | `[verify]` |
| `koto vm balloon hinting status <vm>` | `[verify]` |
| `koto vm balloon hinting stop <vm>` | `[verify]` |
| `koto vm balloon reporting disable <vm>` | `[verify]` |
| `koto vm balloon reporting enable <vm>` | `[verify]` |
| `koto vm balloon set <vm>` | `[verify]` |
| `koto vm balloon show <vm>` | `[verify]` |
| `koto vm cp <source> <destination>` | `[agent]` |
| `koto vm cpu-config set <vm>` | `[verify]` |
| `koto vm disk grow-fs <name> <drive-id>` | `[agent]` |
| `koto vm drive io-engine set <vm> <drive-id>` | `[verify]` |
| `koto vm entropy set <vm>` | `[verify]` |
| `koto vm entropy show <vm>` | `[verify]` |
| `koto vm exec <name> <command>` | `[agent]` |
| `koto vm hotplug-memory set <vm>` | `[verify]` |
| `koto vm hotplug-memory show <vm>` | `[verify]` |
| `koto vm serial set <vm>` | `[verify]` |
| `koto vm serial show <vm>` | `[verify]` |
| `koto vm shutdown <name>` | `[agent]` |
| `koto vm top <name>` | `[agent]` |
| `koto vm vsock exec <vm> <command>` | `[agent]` |

`[agent]` means the guest agent is required. `[verify]` means the command depends on the Firecracker v1.18.0 API and must be checked before implementation.

