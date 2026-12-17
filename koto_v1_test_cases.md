# Koto CLI v1: Test Cases

- Target: Firecracker v1.19.0-dev, single host.
- Source: your command reference.
- Total test case rows: 601.
- Result values: Not run, Pass, Fail, Blocked, Not implemented.

## Standard pass criteria (STD)
From Appendix D of the reference:
1. The syntax works.
2. Arguments and flags are validated.
3. The operation is successful.
4. The resource state is consistent.
5. The safety checks pass.

**Error test expected result (all rows):** Koto returns a useful error.

## Tags
- `[agent]`: Start with a working guest agent. Also test without the agent.
- `[verify]`: Use the pinned binary.

## Test order
Follow section 29 of the reference: P0 Foundation, P1 Runtime, P2 Images, P3 VM lifecycle, P4 Networking and volumes, P5 Guest agent, P6 Operations, P7 1.19.0-dev features.

## HOST: Host setup

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| HOST-001 | `koto init` | STD | Add an unknown flag. | - | Not run |
| HOST-002 | `koto install` | STD | Add an unknown flag. | - | Not run |
| HOST-003 | `koto uninstall` | STD | Add an unknown flag. | - | Not run |
| HOST-004 | `koto upgrade` | STD | Add an unknown flag. | - | Not run |
| HOST-005 | `koto version` | STD | Add an unknown flag. | - | Not run |
| HOST-006 | `koto doctor` | STD | Add an unknown flag. | - | Not run |
| HOST-007 | `koto help` | STD | Add an unknown flag. | - | Not run |
| HOST-008 | `koto login` | STD | Add an unknown flag. | - | Not run |
| HOST-009 | `koto logout` | STD | Add an unknown flag. | - | Not run |
| HOST-010 | `koto completion bash` | STD | Add an unknown flag. | - | Not run |
| HOST-011 | `koto completion zsh` | STD | Add an unknown flag. | - | Not run |
| HOST-012 | `koto completion fish` | STD | Add an unknown flag. | - | Not run |
| HOST-013 | `koto system info` | STD | Add an unknown flag. | - | Not run |
| HOST-014 | `koto system status` | STD | Add an unknown flag. | - | Not run |
| HOST-015 | `koto system start` | STD | Add an unknown flag. | - | Not run |
| HOST-016 | `koto system stop` | STD | Add an unknown flag. | - | Not run |
| HOST-017 | `koto system restart` | STD | Add an unknown flag. | - | Not run |
| HOST-018 | `koto system logs` | STD | Add an unknown flag. | - | Not run |
| HOST-019 | `koto system prune` | STD | Add an unknown flag. | - | Not run |
| HOST-020 | `koto system df` | STD | Add an unknown flag. | - | Not run |
| HOST-021 | `koto host top` | STD | Add an unknown flag. | - | Not run |

## DECL: Declarative resources

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| DECL-001 | `koto apply -f <file>` | STD | Omit one required argument. | - | Not run |
| DECL-002 | `koto diff -f <file>` | STD | Omit one required argument. | - | Not run |
| DECL-003 | `koto delete -f <file>` | STD | Omit one required argument. | - | Not run |
| DECL-004 | `koto get vm` | STD | Add an unknown flag. | - | Not run |

## IMG: Images, builds and registry

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| IMG-001 | `koto build` | STD | Add an unknown flag. | - | Not run |
| IMG-002 | `koto build cache ls` | STD | Add an unknown flag. | - | Not run |
| IMG-003 | `koto build cache prune` | STD | Add an unknown flag. | - | Not run |
| IMG-004 | `koto image ls` | STD | Add an unknown flag. | - | Not run |
| IMG-005 | `koto image prune` | STD | Add an unknown flag. | - | Not run |
| IMG-006 | `koto image inspect <image>` | STD | Omit one required argument. | - | Not run |
| IMG-007 | `koto image verify <image>` | STD | Omit one required argument. | - | Not run |
| IMG-008 | `koto image rm <image>` | STD | Omit one required argument. | - | Not run |
| IMG-009 | `koto image history <image>` | STD | Omit one required argument. | - | Not run |
| IMG-010 | `koto image export <image>` | STD | Omit one required argument. | - | Not run |
| IMG-011 | `koto image save <image>` | STD | Omit one required argument. | - | Not run |
| IMG-012 | `koto image mount <image>` | STD | Omit one required argument. | - | Not run |
| IMG-013 | `koto image unmount <image>` | STD | Omit one required argument. | - | Not run |
| IMG-014 | `koto image pull <image>` | STD | Omit one required argument. | - | Not run |
| IMG-015 | `koto image push <image>` | STD | Omit one required argument. | - | Not run |
| IMG-016 | `koto image convert <image>` | STD | Omit one required argument. | - | Not run |
| IMG-017 | `koto image tag <source> <target>` | STD | Omit one required argument. | - | Not run |
| IMG-018 | `koto image diff <image-a> <image-b>` | STD | Omit one required argument. | - | Not run |
| IMG-019 | `koto image import <file>` | STD | Omit one required argument. | - | Not run |
| IMG-020 | `koto image load <file>` | STD | Omit one required argument. | - | Not run |
| IMG-021 | `koto registry ls` | STD | Add an unknown flag. | - | Not run |
| IMG-022 | `koto registry add <name> <url>` | STD | Omit one required argument. | - | Not run |
| IMG-023 | `koto registry inspect <name>` | STD | Omit one required argument. | - | Not run |
| IMG-024 | `koto registry login <name>` | STD | Omit one required argument. | - | Not run |
| IMG-025 | `koto registry logout <name>` | STD | Omit one required argument. | - | Not run |
| IMG-026 | `koto registry rm <name>` | STD | Omit one required argument. | - | Not run |
| IMG-027 | `koto registry search <term>` | STD | Omit one required argument. | - | Not run |
| IMG-028 | `koto image instances <image>` | STD | Omit one required argument. | - | Not run |
| IMG-029 | `koto image config <image>` | STD | Omit one required argument. | - | Not run |
| IMG-030 | `koto image layers <image>` | STD | Omit one required argument. | - | Not run |
| IMG-031 | `koto image size <image>` | STD | Omit one required argument. | - | Not run |
| IMG-032 | `koto image digest <image>` | STD | Omit one required argument. | - | Not run |
| IMG-033 | `koto image ref <image>` | STD | Omit one required argument. | - | Not run |
| IMG-034 | `koto image promote <image>` | STD | Omit one required argument. | - | Not run |
| IMG-035 | `koto image deprecate <image>` | STD | Omit one required argument. | - | Not run |
| IMG-036 | `koto image export-rootfs <image>` | STD | Omit one required argument. | - | Not run |
| IMG-037 | `koto image rebuild <image>` | STD | Omit one required argument. | - | Not run |
| IMG-038 | `koto image label <image> <key>=<value>` | STD | Omit one required argument. | - | Not run |
| IMG-039 | `koto image annotate <image> <key>=<value>` | STD | Omit one required argument. | - | Not run |
| IMG-040 | `koto image unlabel <image> <key>` | STD | Omit one required argument. | - | Not run |
| IMG-041 | `koto image cat <image> <path>` | STD | Omit one required argument. | - | Not run |
| IMG-042 | `koto image ls-files <image> <path>` | STD | Omit one required argument. | - | Not run |
| IMG-043 | `koto image cache clear <image>` | STD | Omit one required argument. | - | Not run |

## KERN: Kernels and root filesystems

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| KERN-001 | `koto kernel ls` | STD | Add an unknown flag. | - | Not run |
| KERN-002 | `koto kernel add <path>` | STD | Omit one required argument. | - | Not run |
| KERN-003 | `koto kernel inspect <name>` | STD | Omit one required argument. | - | Not run |
| KERN-004 | `koto kernel rm <name>` | STD | Omit one required argument. | - | Not run |
| KERN-005 | `koto vm rootfs set <name> <image>` | STD | Omit one required argument. | - | Not run |
| KERN-006 | `koto vm rootfs inspect <name>` | STD | Omit one required argument. | - | Not run |

## VM: Virtual machines

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| VM-001 | `koto vm create <name>` | A VM definition exists. | Omit one required argument. | - | Not run |
| VM-002 | `koto vm up <name>` | STD | Omit one required argument. | - | Not run |
| VM-003 | `koto vm run <image>` | A VM is created from the image and started. | Omit one required argument. | - | Not run |
| VM-004 | `koto vm ls` | STD | Add an unknown flag. | - | Not run |
| VM-005 | `koto vm inspect <name>` | STD | Omit one required argument. | - | Not run |
| VM-006 | `koto vm config <name>` | STD | Omit one required argument. | - | Not run |
| VM-007 | `koto vm start <name>` | The stopped VM starts. | Omit one required argument. | - | Not run |
| VM-008 | `koto vm stop <name>` | Koto requests a graceful shutdown where supported. | Omit one required argument. | - | Not run |
| VM-009 | `koto vm restart <name>` | The existing VM restarts. | Omit one required argument. | - | Not run |
| VM-010 | `koto vm pause <name>` | VM execution pauses. | Omit one required argument. | - | Not run |
| VM-011 | `koto vm unpause <name>` | VM execution resumes. | Omit one required argument. | - | Not run |
| VM-012 | `koto vm kill <name>` | The Firecracker process stops. Guest shutdown is not promised. | Omit one required argument. | - | Not run |
| VM-013 | `koto vm rm <name>` | The VM and its Koto-managed runtime state are removed. Persistent volumes stay. | Omit one required argument. | - | Not run |
| VM-014 | `koto vm rename <name> <new-name>` | STD | Omit one required argument. | - | Not run |
| VM-015 | `koto vm update <name>` | STD | Omit one required argument. | - | Not run |
| VM-016 | `koto vm resize <name>` | STD | Omit one required argument. | - | Not run |
| VM-017 | `koto vm clone <name> <new-name>` | STD | Omit one required argument. | - | Not run |
| VM-018 | `koto vm commit <name> <image>` | STD | Omit one required argument. | - | Not run |
| VM-019 | `koto vm diff <name>` | STD | Omit one required argument. | - | Not run |
| VM-020 | `koto vm export <name>` | STD | Omit one required argument. | - | Not run |
| VM-021 | `koto vm wait <name>` | STD | Omit one required argument. | - | Not run |
| VM-022 | `koto vm events <name>` | STD | Omit one required argument. | - | Not run |
| VM-023 | `koto vm logs <name>` | STD | Omit one required argument. | - | Not run |
| VM-024 | `koto vm stats <name>` | STD | Omit one required argument. | - | Not run |
| VM-025 | `koto vm metrics <name>` | STD | Omit one required argument. | - | Not run |
| VM-026 | `koto vm health <name>` | STD | Omit one required argument. | - | Not run |
| VM-027 | `koto vm top <name>` | STD | Omit one required argument. | [agent] | Not run |
| VM-028 | `koto vm attach <name>` | STD | Omit one required argument. | [agent] | Not run |
| VM-029 | `koto vm console <name>` | STD | Omit one required argument. | - | Not run |
| VM-030 | `koto vm debug <name>` | STD | Omit one required argument. | - | Not run |
| VM-031 | `koto vm metrics export <name>` | STD | Omit one required argument. | - | Not run |
| VM-032 | `koto vm exec <name> <command>` | STD | Omit one required argument. | [agent] | Not run |
| VM-033 | `koto vm cp <source> <destination>` | STD | Omit one required argument. | [agent] | Not run |
| VM-034 | `koto vm network ls <name>` | STD | Omit one required argument. | - | Not run |
| VM-035 | `koto vm network add <name> <network>` | STD | Omit one required argument. | - | Not run |
| VM-036 | `koto vm network remove <name> <network>` | STD | Omit one required argument. | - | Not run |
| VM-037 | `koto vm volume ls <name>` | STD | Omit one required argument. | - | Not run |
| VM-038 | `koto vm volume add <name> <volume>` | STD | Omit one required argument. | - | Not run |
| VM-039 | `koto vm volume remove <name> <volume>` | STD | Omit one required argument. | - | Not run |
| VM-040 | `koto vm drive ls <name>` | STD | Omit one required argument. | - | Not run |

## CFG: Firecracker machine configuration

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| CFG-001 | `koto vm instance-info <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-002 | `koto vm machine-config show <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-003 | `koto vm machine-config set <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-004 | `koto vm machine-config patch <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-005 | `koto vm cpu-config show <vm>` | STD | Omit one required argument. | [agent] | Not run |
| CFG-006 | `koto vm cpu-config set <vm>` | STD | Omit one required argument. | [agent] [verify] | Not run |
| CFG-007 | `koto vm hotplug-memory show <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-008 | `koto vm hotplug-memory set <vm>` | STD | Omit one required argument. | [verify] | Not run |
| CFG-009 | `koto vm boot-source show <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-010 | `koto vm boot-source set <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-011 | `koto vm mmds show <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-012 | `koto vm mmds set <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-013 | `koto vm balloon show <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-014 | `koto vm balloon set <vm>` | STD | Omit one required argument. | [verify] | Not run |
| CFG-015 | `koto vm entropy show <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-016 | `koto vm entropy set <vm>` | STD | Omit one required argument. | [verify] | Not run |
| CFG-017 | `koto vm serial show <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-018 | `koto vm serial set <vm>` | STD | Omit one required argument. | [verify] | Not run |
| CFG-019 | `koto vm enclave show <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-020 | `koto vm enclave set <vm>` | STD | Omit one required argument. | [verify] | Not run |
| CFG-021 | `koto vm balloon stats <vm>` | STD | Omit one required argument. | [verify] | Not run |
| CFG-022 | `koto vm logger set <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-023 | `koto vm config show <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-024 | `koto vm config diff <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-025 | `koto vm config export <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-026 | `koto vm config apply <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-027 | `koto vm config validate <file>` | STD | Omit one required argument. | - | Not run |
| CFG-028 | `koto vm pmem ls <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-029 | `koto vm pmem add <vm>` | STD | Omit one required argument. | [verify] | Not run |
| CFG-030 | `koto vm device-passthrough ls <vm>` | STD | Omit one required argument. | - | Not run |
| CFG-031 | `koto vm device-passthrough add <vm>` | STD | Omit one required argument. | [verify] | Not run |
| CFG-032 | `koto vm pmem inspect <vm> <id>` | STD | Omit one required argument. | - | Not run |
| CFG-033 | `koto vm device-passthrough inspect <vm> <id>` | STD | Omit one required argument. | - | Not run |
| CFG-034 | `koto vm pmem rm <vm> <id> [--force]` | STD | Omit one required argument. | [verify] | Not run |
| CFG-035 | `koto vm device-passthrough rm <vm> <id> [--force]` | STD | Omit one required argument. | [verify] | Not run |
| CFG-036 | `koto vm pmem rate-limit set <vm> <id>` | STD | Omit one required argument. | - | Not run |
| CFG-037 | `koto vm api raw <vm> GET <path>` | STD | Omit one required argument. | - | Not run |
| CFG-038 | `koto vm api raw <vm> <METHOD> <path>` | STD | Omit one required argument. | - | Not run |

## STOR: Drives and volumes

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| STOR-001 | `koto vm drive attach <vm> <drive-id> <path> [flags]` | STD | Omit one required argument. | - | Not run |
| STOR-002 | `koto vm drive detach <vm> <drive-id> [--force]` | STD | Omit one required argument. | [verify] | Not run |
| STOR-003 | `koto vm drive inspect <vm> <drive-id>` | STD | Omit one required argument. | - | Not run |
| STOR-004 | `koto vm drive update <vm> <drive-id>` | STD | Omit one required argument. | - | Not run |
| STOR-005 | `koto vm drive rate-limit <vm> <drive-id>` | STD | Omit one required argument. | - | Not run |
| STOR-006 | `koto vm drive topology <vm> <drive-id>` | STD | Omit one required argument. | - | Not run |
| STOR-007 | `koto vm drive set-root <vm> <drive-id>` | STD | Omit one required argument. | - | Not run |
| STOR-008 | `koto volume ls` | STD | Add an unknown flag. | - | Not run |
| STOR-009 | `koto volume prune` | STD | Add an unknown flag. | - | Not run |
| STOR-010 | `koto volume create <name>` | STD | Omit one required argument. | - | Not run |
| STOR-011 | `koto volume inspect <name>` | STD | Omit one required argument. | - | Not run |
| STOR-012 | `koto volume resize <name>` | STD | Omit one required argument. | - | Not run |
| STOR-013 | `koto volume backup <name>` | STD | Omit one required argument. | - | Not run |
| STOR-014 | `koto volume restore <name>` | STD | Omit one required argument. | - | Not run |
| STOR-015 | `koto volume check <name>` | STD | Omit one required argument. | - | Not run |
| STOR-016 | `koto volume format <name>` | STD | Omit one required argument. | - | Not run |
| STOR-017 | `koto volume mount <name>` | STD | Omit one required argument. | - | Not run |
| STOR-018 | `koto volume unmount <name>` | STD | Omit one required argument. | - | Not run |
| STOR-019 | `koto volume usage <name>` | STD | Omit one required argument. | - | Not run |
| STOR-020 | `koto volume rm <name>` | STD | Omit one required argument. | - | Not run |
| STOR-021 | `koto volume attach <volume> <vm>` | STD | Omit one required argument. | - | Not run |
| STOR-022 | `koto volume detach <volume> <vm>` | STD | Omit one required argument. | - | Not run |
| STOR-023 | `koto volume clone <name> <new-name>` | STD | Omit one required argument. | - | Not run |
| STOR-024 | `koto volume snapshot create <name>` | STD | Omit one required argument. | - | Not run |
| STOR-025 | `koto volume snapshot ls <name>` | STD | Omit one required argument. | - | Not run |
| STOR-026 | `koto volume cp <source> <destination>` | STD | Omit one required argument. | - | Not run |
| STOR-027 | `koto vm drive path set <vm> <drive-id> <path>` | STD | Omit one required argument. | - | Not run |
| STOR-028 | `koto vm drive partuuid set <vm> <drive-id> <uuid>` | STD | Omit one required argument. | - | Not run |
| STOR-029 | `koto vm drive readonly set <vm> <drive-id>` | STD | Omit one required argument. | - | Not run |
| STOR-030 | `koto vm drive cache set <vm> <drive-id>` | STD | Omit one required argument. | - | Not run |
| STOR-031 | `koto vm drive io-engine set <vm> <drive-id>` | STD | Omit one required argument. | [verify] | Not run |
| STOR-032 | `koto vm drive rate-limit set <vm> <drive-id>` | STD | Omit one required argument. | - | Not run |
| STOR-033 | `koto vm drive topology set <vm> <drive-id>` | STD | Omit one required argument. | - | Not run |
| STOR-034 | `koto vm drive rate-limit rm <vm> <drive-id>` | STD | Omit one required argument. | - | Not run |
| STOR-035 | `koto vm drive num-queues set <vm> <drive-id> <n>` | STD | Omit one required argument. | - | Not run |
| STOR-036 | `koto vm drive blk-size set <vm> <drive-id> <n>` | STD | Omit one required argument. | - | Not run |
| STOR-037 | `koto vm drive discard set <vm> <drive-id> [--on\|--off]` | STD | Omit one required argument. | - | Not run |
| STOR-038 | `koto vm drive image-format set <vm> <drive-id> <Raw\|Vmdk>` | STD | Omit one required argument. | - | Not run |
| STOR-039 | `koto vm drive dmb-size set <vm> <drive-id> <mib>` | STD | Omit one required argument. | - | Not run |

## NET: Networking

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| NET-001 | `koto network create <name>` | STD | Omit one required argument. | - | Not run |
| NET-002 | `koto network inspect <name>` | STD | Omit one required argument. | - | Not run |
| NET-003 | `koto network update <name>` | STD | Omit one required argument. | - | Not run |
| NET-004 | `koto network rm <name>` | STD | Omit one required argument. | - | Not run |
| NET-005 | `koto network ls` | STD | Add an unknown flag. | - | Not run |
| NET-006 | `koto network dns` | STD | Add an unknown flag. | - | Not run |
| NET-007 | `koto network prune` | STD | Add an unknown flag. | - | Not run |
| NET-008 | `koto network connect <network> <vm>` | STD | Omit one required argument. | - | Not run |
| NET-009 | `koto network disconnect <network> <vm>` | STD | Omit one required argument. | - | Not run |
| NET-010 | `koto network rate-limit set <vm> <iface-id>` | STD | Omit one required argument. | - | Not run |
| NET-011 | `koto network policy ls` | STD | Add an unknown flag. | - | Not run |
| NET-012 | `koto network policy create <name>` | STD | Omit one required argument. | - | Not run |
| NET-013 | `koto network policy update <name>` | STD | Omit one required argument. | - | Not run |
| NET-014 | `koto network policy rm <name>` | STD | Omit one required argument. | - | Not run |
| NET-015 | `koto network policy rule ls <name>` | STD | Omit one required argument. | - | Not run |
| NET-016 | `koto network policy rule add <name> <rule>` | STD | Omit one required argument. | - | Not run |
| NET-017 | `koto network policy rule rm <name> <rule-id>` | STD | Omit one required argument. | - | Not run |
| NET-018 | `koto network policy attach <policy> <network>` | STD | Omit one required argument. | - | Not run |
| NET-019 | `koto network policy detach <policy> <network>` | STD | Omit one required argument. | - | Not run |
| NET-020 | `koto network route ls` | STD | Add an unknown flag. | - | Not run |
| NET-021 | `koto network route add` | STD | Add an unknown flag. | - | Not run |
| NET-022 | `koto network route rm` | STD | Add an unknown flag. | - | Not run |
| NET-023 | `koto network group create <name>` | STD | Omit one required argument. | - | Not run |
| NET-024 | `koto network group inspect <name>` | STD | Omit one required argument. | - | Not run |
| NET-025 | `koto network group rm <name>` | STD | Omit one required argument. | - | Not run |
| NET-026 | `koto network group ls` | STD | Add an unknown flag. | - | Not run |
| NET-027 | `koto network group attach <name> <vm>` | STD | Omit one required argument. | - | Not run |
| NET-028 | `koto network group detach <name> <vm>` | STD | Omit one required argument. | - | Not run |
| NET-029 | `koto port publish <vm> <host-port>:<guest-port>` | STD | Omit one required argument. | - | Not run |
| NET-030 | `koto port ls` | STD | Add an unknown flag. | - | Not run |
| NET-031 | `koto port inspect <id>` | STD | Omit one required argument. | - | Not run |
| NET-032 | `koto port update <id>` | STD | Omit one required argument. | - | Not run |
| NET-033 | `koto port rm <id>` | STD | Omit one required argument. | - | Not run |
| NET-034 | `koto port-forward <vm> <host-port>:<guest-port>` | STD | Omit one required argument. | - | Not run |
| NET-035 | `koto network tap create <name>` | STD | Omit one required argument. | - | Not run |
| NET-036 | `koto network tap rm <name>` | STD | Omit one required argument. | - | Not run |
| NET-037 | `koto network bridge create <name>` | STD | Omit one required argument. | - | Not run |
| NET-038 | `koto network bridge rm <name>` | STD | Omit one required argument. | - | Not run |
| NET-039 | `koto network tap ls` | STD | Add an unknown flag. | - | Not run |
| NET-040 | `koto network bridge ls` | STD | Add an unknown flag. | - | Not run |
| NET-041 | `koto network ip ls <network>` | STD | Omit one required argument. | - | Not run |
| NET-042 | `koto network ip alloc <network>` | STD | Omit one required argument. | - | Not run |
| NET-043 | `koto network ip release <network> <ip>` | STD | Omit one required argument. | - | Not run |
| NET-044 | `koto network nat enable <network>` | STD | Omit one required argument. | - | Not run |
| NET-045 | `koto network nat disable <network>` | STD | Omit one required argument. | - | Not run |
| NET-046 | `koto network firewall ls <network>` | STD | Omit one required argument. | - | Not run |
| NET-047 | `koto network firewall add <network> <rule>` | STD | Omit one required argument. | - | Not run |
| NET-048 | `koto network firewall rm <network> <rule-id>` | STD | Omit one required argument. | - | Not run |
| NET-049 | `koto vm network-interface ls <vm>` | STD | Omit one required argument. | - | Not run |
| NET-050 | `koto vm network-interface add <vm>` | STD | Omit one required argument. | - | Not run |
| NET-051 | `koto vm network-interface rm <vm> <iface-id> [--force]` | STD | Omit one required argument. | [verify] | Not run |
| NET-052 | `koto vm network-interface mac set <vm> <iface-id> <mac>` | STD | Omit one required argument. | - | Not run |
| NET-053 | `koto vm network-interface rate-limit set <vm> <iface-id>` | STD | Omit one required argument. | - | Not run |
| NET-054 | `koto vm network-interface rate-limit rm <vm> <iface-id>` | STD | Omit one required argument. | - | Not run |

## VSK: Vsock, MMDS and console

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| VSK-001 | `koto vm vsock ls <vm>` | STD | Omit one required argument. | - | Not run |
| VSK-002 | `koto vm vsock inspect <vm>` | STD | Omit one required argument. | - | Not run |
| VSK-003 | `koto vm vsock set <vm>` | STD | Omit one required argument. | - | Not run |
| VSK-004 | `koto vm vsock rm <vm>` | STD | Omit one required argument. | - | Not run |
| VSK-005 | `koto vm vsock connect <vm> <port>` | STD | Omit one required argument. | - | Not run |
| VSK-006 | `koto vm vsock listen <vm> <port>` | STD | Omit one required argument. | - | Not run |
| VSK-007 | `koto vm vsock exec <vm> <command>` | STD | Omit one required argument. | [agent] | Not run |
| VSK-008 | `koto vm mmds inspect <vm>` | STD | Omit one required argument. | - | Not run |
| VSK-009 | `koto vm mmds enable <vm>` | STD | Omit one required argument. | - | Not run |
| VSK-010 | `koto vm mmds disable <vm>` | STD | Omit one required argument. | - | Not run |
| VSK-011 | `koto vm mmds get <vm>` | STD | Omit one required argument. | - | Not run |
| VSK-012 | `koto vm mmds version set <vm> <v1\|v2>` | STD | Omit one required argument. | - | Not run |
| VSK-013 | `koto vm mmds config show <vm>` | STD | Omit one required argument. | - | Not run |
| VSK-014 | `koto vm mmds config set <vm>` | STD | Omit one required argument. | - | Not run |
| VSK-015 | `koto console attach <vm>` | STD | Omit one required argument. | - | Not run |
| VSK-016 | `koto console detach <vm>` | STD | Omit one required argument. | - | Not run |
| VSK-017 | `koto console logs <vm>` | STD | Omit one required argument. | - | Not run |
| VSK-018 | `koto console inspect <vm>` | STD | Omit one required argument. | - | Not run |

## SNAP: Snapshots and checkpoints

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| SNAP-001 | `koto snapshot create <vm>` | STD | Omit one required argument. | [verify] | Not run |
| SNAP-002 | `koto snapshot ls` | STD | Add an unknown flag. | - | Not run |
| SNAP-003 | `koto snapshot prune` | STD | Add an unknown flag. | - | Not run |
| SNAP-004 | `koto snapshot inspect <id>` | STD | Omit one required argument. | - | Not run |
| SNAP-005 | `koto snapshot restore <id>` | STD | Omit one required argument. | [verify] | Not run |
| SNAP-006 | `koto snapshot export <id>` | STD | Omit one required argument. | - | Not run |
| SNAP-007 | `koto snapshot import <file>` | STD | Omit one required argument. | - | Not run |
| SNAP-008 | `koto checkpoint create <vm>` | STD | Omit one required argument. | - | Not run |
| SNAP-009 | `koto checkpoint restore <id>` | STD | Omit one required argument. | - | Not run |
| SNAP-010 | `koto checkpoint ls` | STD | Add an unknown flag. | - | Not run |

## JAIL: Jailer

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| JAIL-001 | `koto jailer status` | STD | Add an unknown flag. | - | Not run |
| JAIL-002 | `koto jailer verify` | STD | Add an unknown flag. | - | Not run |
| JAIL-003 | `koto jailer inspect <vm>` | STD | Omit one required argument. | - | Not run |
| JAIL-004 | `koto jailer logs <vm>` | STD | Omit one required argument. | - | Not run |
| JAIL-005 | `koto jailer cleanup <vm>` | STD | Omit one required argument. | - | Not run |
| JAIL-006 | `koto jailer cgroups <vm>` | STD | Omit one required argument. | - | Not run |
| JAIL-007 | `koto jailer limits <vm>` | STD | Omit one required argument. | - | Not run |
| JAIL-008 | `koto jailer netns <vm>` | STD | Omit one required argument. | - | Not run |
| JAIL-009 | `koto jailer start <vm>` | STD | Omit one required argument. | - | Not run |
| JAIL-010 | `koto jailer stop <vm>` | STD | Omit one required argument. | - | Not run |
| JAIL-011 | `koto jailer config set` | STD | Add an unknown flag. | - | Not run |

## AGT: Guest agent

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| AGT-001 | `koto agent install <vm>` | STD | Omit one required argument. | [agent] | Not run |
| AGT-002 | `koto agent status <vm>` | STD | Omit one required argument. | [agent] | Not run |
| AGT-003 | `koto agent restart <vm>` | STD | Omit one required argument. | [agent] | Not run |
| AGT-004 | `koto agent logs <vm>` | STD | Omit one required argument. | [agent] | Not run |

## OBS: Observability

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| OBS-001 | `koto system logs export` | STD | Add an unknown flag. | - | Not run |
| OBS-002 | `koto metrics host` | STD | Add an unknown flag. | - | Not run |
| OBS-003 | `koto metrics node <name>` | STD | Omit one required argument. | - | Not run |
| OBS-004 | `koto metrics firecracker <vm>` | STD | Omit one required argument. | - | Not run |
| OBS-005 | `koto debug` | STD | Add an unknown flag. | - | Not run |

## EXT: Per-VM extended commands

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| EXT-001 | `koto vm kernel set <name> <kernel>` | STD | Omit one required argument. | - | Not run |
| EXT-002 | `koto vm kernel inspect <name>` | STD | Omit one required argument. | - | Not run |
| EXT-003 | `koto vm boot-args set <name> <args>` | STD | Omit one required argument. | - | Not run |
| EXT-004 | `koto vm env ls <name>` | STD | Omit one required argument. | - | Not run |
| EXT-005 | `koto vm env set <name> <key>=<value>` | STD | Omit one required argument. | - | Not run |
| EXT-006 | `koto vm env unset <name> <key>` | STD | Omit one required argument. | - | Not run |
| EXT-007 | `koto vm ip <name>` | STD | Omit one required argument. | - | Not run |
| EXT-008 | `koto vm ports <name>` | STD | Omit one required argument. | - | Not run |
| EXT-009 | `koto vm protect <name>` | STD | Omit one required argument. | - | Not run |
| EXT-010 | `koto vm unprotect <name>` | STD | Omit one required argument. | - | Not run |
| EXT-011 | `koto vm lock <name>` | STD | Omit one required argument. | - | Not run |
| EXT-012 | `koto vm unlock <name>` | STD | Omit one required argument. | - | Not run |
| EXT-013 | `koto vm wait-healthy <name>` | STD | Omit one required argument. | - | Not run |
| EXT-014 | `koto vm reboot <name>` | STD | Omit one required argument. | - | Not run |
| EXT-015 | `koto vm shutdown <name>` | STD | Omit one required argument. | - | Not run |
| EXT-016 | `koto vm halt <name>` | STD | Omit one required argument. | - | Not run |
| EXT-017 | `koto vm label <name> <key>=<value>` | STD | Omit one required argument. | - | Not run |
| EXT-018 | `koto vm annotate <name> <key>=<value>` | STD | Omit one required argument. | - | Not run |
| EXT-019 | `koto vm unlabel <name> <key>` | STD | Omit one required argument. | - | Not run |
| EXT-020 | `koto vm restart-policy set <name> <policy>` | STD | Omit one required argument. | - | Not run |
| EXT-021 | `koto vm health-check set <name>` | STD | Omit one required argument. | - | Not run |
| EXT-022 | `koto vm snapshot create <name>` | STD | Omit one required argument. | - | Not run |
| EXT-023 | `koto vm snapshot ls <name>` | STD | Omit one required argument. | - | Not run |
| EXT-024 | `koto vm snapshot restore <name> <snapshot-id>` | STD | Omit one required argument. | - | Not run |
| EXT-025 | `koto vm snapshot rm <name> <snapshot-id>` | STD | Omit one required argument. | - | Not run |
| EXT-026 | `koto vm vsock show <name>` | STD | Omit one required argument. | - | Not run |
| EXT-027 | `koto vm jailer inspect <name>` | STD | Omit one required argument. | - | Not run |
| EXT-028 | `koto vm logger set <name> <level>` | STD | Omit one required argument. | - | Not run |
| EXT-029 | `koto vm metrics flush <name>` | STD | Omit one required argument. | - | Not run |
| EXT-030 | `koto vm drive resize <name> <drive-id> --size <size>` | STD | Omit one required argument. | - | Not run |
| EXT-031 | `koto vm drive grow-fs <name> <drive-id>` | STD | Omit one required argument. | [agent] | Not run |
| EXT-032 | `koto vm preset apply <name> <preset>` | STD | Omit one required argument. | - | Not run |

## FCR: Firecracker API, process and tools

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| FCR-001 | `koto firecracker version` | STD | Add an unknown flag. | - | Not run |
| FCR-002 | `koto firecracker info` | STD | Add an unknown flag. | - | Not run |
| FCR-003 | `koto firecracker start <vm>` | STD | Omit one required argument. | - | Not run |
| FCR-004 | `koto firecracker stop <vm>` | STD | Omit one required argument. | - | Not run |
| FCR-005 | `koto firecracker describe-snapshot <file>` | STD | Omit one required argument. | - | Not run |
| FCR-006 | `koto firecracker seccomp inspect <vm>` | STD | Omit one required argument. | - | Not run |
| FCR-007 | `koto vm balloon hinting status <vm>` | STD | Omit one required argument. | [verify] | Not run |
| FCR-008 | `koto vm balloon hinting start <vm>` | STD | Omit one required argument. | [verify] | Not run |
| FCR-009 | `koto vm balloon hinting stop <vm>` | STD | Omit one required argument. | [verify] | Not run |
| FCR-010 | `koto vm balloon reporting enable <vm>` | STD | Omit one required argument. | - | Not run |
| FCR-011 | `koto vm balloon reporting disable <vm>` | STD | Omit one required argument. | - | Not run |
| FCR-012 | `koto vm action <vm> <FlushMetrics\|InstanceStart\|SendCtrlAltDel>` | STD | Omit one required argument. | - | Not run |
| FCR-013 | `koto snapshot-editor edit-memory <snapshot>` | STD | Omit one required argument. | - | Not run |
| FCR-014 | `koto snapshot-editor rebase <base-snapshot> <diff-snapshot>` | STD | Omit one required argument. | - | Not run |
| FCR-015 | `koto snapshot-editor info-vmstate <snapshot>` | STD | Omit one required argument. | - | Not run |
| FCR-016 | `koto cpu-template list` | STD | Add an unknown flag. | - | Not run |
| FCR-017 | `koto cpu-template validate <file>` | STD | Omit one required argument. | - | Not run |
| FCR-018 | `koto cpu-template helper <args>` | STD | Omit one required argument. | - | Not run |

## PRE: Presets

| ID | Valid test: run | Expected result | Error test | Tags | Result |
|---|---|---|---|---|---|
| PRE-001 | `koto preset ls` | STD | Add an unknown flag. | - | Not run |
| PRE-002 | `koto preset create <name>` | STD | Omit one required argument. | - | Not run |
| PRE-003 | `koto preset inspect <name>` | STD | Omit one required argument. | - | Not run |
| PRE-004 | `koto preset rm <name>` | STD | Omit one required argument. | - | Not run |

## FLAG: Flags

For each row: (a) use a valid value: STD. (b) Use an invalid value, or give a value to a switch: Koto shows a clear error. The reference does not define flag types or defaults.

| ID | Command | Flag | Result |
|---|---|---|---|
| FLAG-001 | `koto apply` | `-f` | Not run |
| FLAG-002 | `koto diff` | `-f` | Not run |
| FLAG-003 | `koto delete` | `-f` | Not run |
| FLAG-004 | `koto firecracker start <vm>` | `--api-sock` | Not run |
| FLAG-005 | `koto firecracker start <vm>` | `--boot-timer` | Not run |
| FLAG-006 | `koto firecracker start <vm>` | `--config-file` | Not run |
| FLAG-007 | `koto firecracker start <vm>` | `--http-api-max-payload-size` | Not run |
| FLAG-008 | `koto firecracker start <vm>` | `--level` | Not run |
| FLAG-009 | `koto firecracker start <vm>` | `--log-path` | Not run |
| FLAG-010 | `koto firecracker start <vm>` | `--metrics-path` | Not run |
| FLAG-011 | `koto firecracker start <vm>` | `--mmds-size-limit` | Not run |
| FLAG-012 | `koto firecracker start <vm>` | `--no-api` | Not run |
| FLAG-013 | `koto firecracker start <vm>` | `--no-seccomp` | Not run |
| FLAG-014 | `koto firecracker start <vm>` | `--seccomp-filter` | Not run |
| FLAG-015 | `koto image convert <image>` | `--rootfs-format` | Not run |
| FLAG-016 | `koto image export-rootfs <image>` | `-o` | Not run |
| FLAG-017 | `koto image promote <image>` | `--channel` | Not run |
| FLAG-018 | `koto jailer config set` | `--exec-file` | Not run |
| FLAG-019 | `koto metrics firecracker <vm>` | `--flush` | Not run |
| FLAG-020 | `koto network group create <name>` | `--vms` | Not run |
| FLAG-021 | `koto network policy update <name>` | `--default` | Not run |
| FLAG-022 | `koto network tap create <name>` | `--host-dev` | Not run |
| FLAG-023 | `koto preset create <name>` | `--cpus` | Not run |
| FLAG-024 | `koto preset create <name>` | `--memory` | Not run |
| FLAG-025 | `koto preset create <name>` | `--rootfs-format` | Not run |
| FLAG-026 | `koto snapshot restore <id>` | `--resume` | Not run |
| FLAG-027 | `koto snapshot restore <id>` | `--mem-backend` | Not run |
| FLAG-028 | `koto snapshot restore <id>` | `--clock-realtime` | Not run |
| FLAG-029 | `koto snapshot restore <id>` | `--huge-pages` | Not run |
| FLAG-030 | `koto snapshot restore <id>` | `--track-dirty-pages` | Not run |
| FLAG-031 | `koto snapshot restore <id>` | `--drive-override` | Not run |
| FLAG-032 | `koto snapshot restore <id>` | `--pmem-override` | Not run |
| FLAG-033 | `koto snapshot restore <id>` | `--network-override` | Not run |
| FLAG-034 | `koto snapshot restore <id>` | `--vsock-override` | Not run |
| FLAG-035 | `koto system logs export` | `-o` | Not run |
| FLAG-036 | `koto vm api raw <vm> <METHOD> <path>` | `--allow-write` | Not run |
| FLAG-037 | `koto vm balloon set <vm>` | `--target` | Not run |
| FLAG-038 | `koto vm boot-source set <vm>` | `--args` | Not run |
| FLAG-039 | `koto vm boot-source set <vm>` | `--kernel` | Not run |
| FLAG-040 | `koto vm config apply <vm>` | `-f` | Not run |
| FLAG-041 | `koto vm config export <vm>` | `-o` | Not run |
| FLAG-042 | `koto vm cpu-config set <vm>` | `-f` | Not run |
| FLAG-043 | `koto vm device-passthrough add <vm>` | `--id` | Not run |
| FLAG-044 | `koto vm device-passthrough add <vm>` | `--sbdf` | Not run |
| FLAG-045 | `koto vm device-passthrough add <vm>` | `--dmb-size` | Not run |
| FLAG-046 | `koto vm device-passthrough rm <vm> <id>` | `--force` | Not run |
| FLAG-047 | `koto vm drive attach <vm> <drive-id> <path>` | `--root` | Not run |
| FLAG-048 | `koto vm drive attach <vm> <drive-id> <path>` | `--readonly` | Not run |
| FLAG-049 | `koto vm drive attach <vm> <drive-id> <path>` | `--io-engine` | Not run |
| FLAG-050 | `koto vm drive attach <vm> <drive-id> <path>` | `--cache` | Not run |
| FLAG-051 | `koto vm drive attach <vm> <drive-id> <path>` | `--num-queues` | Not run |
| FLAG-052 | `koto vm drive attach <vm> <drive-id> <path>` | `--blk-size` | Not run |
| FLAG-053 | `koto vm drive attach <vm> <drive-id> <path>` | `--discard` | Not run |
| FLAG-054 | `koto vm drive attach <vm> <drive-id> <path>` | `--image-format` | Not run |
| FLAG-055 | `koto vm drive attach <vm> <drive-id> <path>` | `--dmb-size` | Not run |
| FLAG-056 | `koto vm drive attach <vm> <drive-id> <path>` | `--topology` | Not run |
| FLAG-057 | `koto vm drive cache set <vm> <drive-id>` | `--type` | Not run |
| FLAG-058 | `koto vm drive detach <vm> <drive-id>` | `--force` | Not run |
| FLAG-059 | `koto vm drive io-engine set <vm> <drive-id>` | `--engine` | Not run |
| FLAG-060 | `koto vm drive rate-limit set <vm> <drive-id>` | `--bw-refill` | Not run |
| FLAG-061 | `koto vm drive rate-limit set <vm> <drive-id>` | `--bw-size` | Not run |
| FLAG-062 | `koto vm drive rate-limit set <vm> <drive-id>` | `--one-time-burst` | Not run |
| FLAG-063 | `koto vm drive rate-limit set <vm> <drive-id>` | `--ops-refill` | Not run |
| FLAG-064 | `koto vm drive rate-limit set <vm> <drive-id>` | `--ops-size` | Not run |
| FLAG-065 | `koto vm drive readonly set <vm> <drive-id>` | `--on` | Not run |
| FLAG-066 | `koto vm drive resize <vm> <drive-id>` | `--size` | Not run |
| FLAG-067 | `koto vm enclave set <vm>` | `-f` | Not run |
| FLAG-068 | `koto vm export <name>` | `-o` | Not run |
| FLAG-069 | `koto vm hotplug-memory set <vm>` | `--size` | Not run |
| FLAG-070 | `koto vm logger set <vm>` | `--level` | Not run |
| FLAG-071 | `koto vm logs <name>` | `--follow` | Not run |
| FLAG-072 | `koto vm logs <name>` | `--since` | Not run |
| FLAG-073 | `koto vm logs <name>` | `--source` | Not run |
| FLAG-074 | `koto vm logs <name>` | `--tail` | Not run |
| FLAG-075 | `koto vm machine-config patch <vm>` | `-f` | Not run |
| FLAG-076 | `koto vm machine-config set <vm>` | `--vcpus` | Not run |
| FLAG-077 | `koto vm machine-config set <vm>` | `--memory` | Not run |
| FLAG-078 | `koto vm machine-config set <vm>` | `--smt` | Not run |
| FLAG-079 | `koto vm machine-config set <vm>` | `--cpu-template` | Not run |
| FLAG-080 | `koto vm machine-config set <vm>` | `--huge-pages` | Not run |
| FLAG-081 | `koto vm machine-config set <vm>` | `--track-dirty-pages` | Not run |
| FLAG-082 | `koto vm machine-config set <vm>` | `--pcie-hotplug-ports` | Not run |
| FLAG-083 | `koto vm metrics <name>` | `--interval` | Not run |
| FLAG-084 | `koto vm metrics <name>` | `--watch` | Not run |
| FLAG-085 | `koto vm metrics export <name>` | `-o` | Not run |
| FLAG-086 | `koto vm mmds config set <vm>` | `--ipv4` | Not run |
| FLAG-087 | `koto vm mmds config set <vm>` | `--version` | Not run |
| FLAG-088 | `koto vm mmds config set <vm>` | `--disable-host-get` | Not run |
| FLAG-089 | `koto vm mmds set <vm>` | `-f` | Not run |
| FLAG-090 | `koto vm network-interface add <vm>` | `--host-dev` | Not run |
| FLAG-091 | `koto vm network-interface add <vm>` | `--mac` | Not run |
| FLAG-092 | `koto vm network-interface add <vm>` | `--mtu` | Not run |
| FLAG-093 | `koto vm network-interface add <vm>` | `--queues` | Not run |
| FLAG-094 | `koto vm network-interface add <vm>` | `--dmb-size` | Not run |
| FLAG-095 | `koto vm network-interface rate-limit set <vm> <iface-id>` | `--rx-bw` | Not run |
| FLAG-096 | `koto vm network-interface rate-limit set <vm> <iface-id>` | `--tx-bw` | Not run |
| FLAG-097 | `koto vm network-interface rm <vm> <iface-id>` | `--force` | Not run |
| FLAG-098 | `koto vm pmem add <vm>` | `--id` | Not run |
| FLAG-099 | `koto vm pmem add <vm>` | `--path` | Not run |
| FLAG-100 | `koto vm pmem add <vm>` | `--root` | Not run |
| FLAG-101 | `koto vm pmem add <vm>` | `--readonly` | Not run |
| FLAG-102 | `koto vm pmem rm <vm> <id>` | `--force` | Not run |
| FLAG-103 | `koto vm pmem rate-limit set <vm> <id>` | `--bw-refill` | Not run |
| FLAG-104 | `koto vm pmem rate-limit set <vm> <id>` | `--bw-size` | Not run |
| FLAG-105 | `koto vm pmem rate-limit set <vm> <id>` | `--one-time-burst` | Not run |
| FLAG-106 | `koto vm pmem rate-limit set <vm> <id>` | `--ops-refill` | Not run |
| FLAG-107 | `koto vm pmem rate-limit set <vm> <id>` | `--ops-size` | Not run |
| FLAG-108 | `koto vm resize <name>` | `--cpus` | Not run |
| FLAG-109 | `koto vm resize <name>` | `--memory` | Not run |
| FLAG-110 | `koto vm serial set <vm>` | `--output` | Not run |
| FLAG-111 | `koto vm serial set <vm>` | `--rate-size` | Not run |
| FLAG-112 | `koto vm serial set <vm>` | `--rate-refill-ms` | Not run |
| FLAG-113 | `koto vm vsock set <vm>` | `--uds-path` | Not run |
| FLAG-114 | `koto vm vsock set <vm>` | `--cid` | Not run |
| FLAG-115 | `koto vm vsock set <vm>` | `--dmb-size` | Not run |

## RULE: Behaviour rules

| ID | Test | Expected result | Result |
|---|---|---|---|
| RULE-001 | Remove a VM that has a persistent volume | The volume stays. | Not run |
| RULE-002 | Run an agent command without an agent | Clear error. No fallback to a different operation. | Not run |
| RULE-003 | Format an active volume | A safety check occurs first. | Not run |
| RULE-004 | Restore an active volume | A safety check occurs first. | Not run |
| RULE-005 | `drive detach` without `--force` | Graceful detach. The call does not block. The guest must acknowledge. | Not run |
| RULE-006 | `drive detach --force` | Immediate removal. The call does not block. | Not run |
| RULE-007 | `network-interface rm` without `--force` | Graceful detach. | Not run |
| RULE-008 | `network-interface rm --force` | Immediate removal. | Not run |
| RULE-009 | `pmem rm` without and with `--force` | Graceful, then immediate. The call does not block. | Not run |
| RULE-010 | `device-passthrough rm` without and with `--force` | Graceful, then immediate. The call does not block. | Not run |
| RULE-011 | `rate-limit set` with no `--rx-bw` and no `--tx-bw` | Error. | Not run |
| RULE-012 | Change only `--rx-bw` | The TX limit does not change. | Not run |
| RULE-013 | Change only `--tx-bw` | The RX limit does not change. | Not run |
| RULE-014 | Firewall rule `allow\|deny tcp\|udp PORT [to CIDR]` | The rule filters VM egress. | Not run |
| RULE-015 | Rule without destination CIDR | The destination is the network subnet. | Not run |
| RULE-016 | Destination CIDR outside the subnet | Koto rejects the rule. | Not run |
| RULE-017 | Allow rule and deny rule match | Deny has precedence. | Not run |
| RULE-018 | Allow rules exist, new egress does not match | Traffic is denied. | Not run |
| RULE-019 | Established traffic, no applicable deny rule | Traffic stays. | Not run |
| RULE-020 | Add a second vsock device | Not possible. One vsock device for each VM. | Not run |
| RULE-021 | Change a running VM field | Koto checks mutability first. | Not run |
| RULE-022 | API request has a timeout | Unknown outcome. Koto checks the VM state and does not retry blindly. | Not run |
| RULE-023 | Convert an image | Report shows source format, target format, result, unsupported metadata and output size. | Not run |
| RULE-024 | Run a companion tool without its binary | Koto checks the binary and does not run the command. | Not run |
| RULE-025 | Send an unsupported API operation | Koto rejects it and reports it. | Not run |
| RULE-026 | Start a VM | Koto records the Firecracker version. | Not run |
| RULE-027 | Recovery after a failure | Persistent volumes are not deleted. | Not run |

## ALIAS: Aliases

| ID | Test | Expected result | Result |
|---|---|---|---|
| ALIAS-001 | Run `koto run` | Same result as `koto vm run`. | Not run |
| ALIAS-002 | Run `koto create` | Same result as `koto vm create`. | Not run |
| ALIAS-003 | Run `koto ps` | Same result as `koto vm ls`. | Not run |
| ALIAS-004 | Run `koto images` | Same result as `koto image ls`. | Not run |
| ALIAS-005 | Run `koto pull` | Same result as `koto image pull`. | Not run |
| ALIAS-006 | Run `koto push` | Same result as `koto image push`. | Not run |
| ALIAS-007 | Run `koto tag` | Same result as `koto image tag`. | Not run |
| ALIAS-008 | Run `koto save` | Same result as `koto image save`. | Not run |
| ALIAS-009 | Run `koto load` | Same result as `koto image load`. | Not run |
| ALIAS-010 | Run `koto rmi` | Same result as `koto image rm`. | Not run |
| ALIAS-011 | Run `koto port` | Same result as `koto port ls`. | Not run |
| ALIAS-012 | Run `koto compose up` | Same result as `koto apply -f`. | Not run |
| ALIAS-013 | Run `koto compose down` | Same result as `koto delete -f`. | Not run |
| ALIAS-014 | Run `koto compose ps` | Same result as `koto get vm`. | Not run |
| ALIAS-015 | Run `koto compose logs` | Same result as `koto logs`. | Not run |
| ALIAS-016 | Run `koto compose config` | Same result as `koto diff -f`. | Not run |
| ALIAS-017 | Run `koto compose build` | Same result as `koto build -f`. | Not run |
| ALIAS-018 | Run `koto compose pull` | Same result as `koto image pull`. | Not run |
| ALIAS-019 | Run `koto start` | Same result as `koto vm start`. | Not run |
| ALIAS-020 | Run `koto stop` | Same result as `koto vm stop`. | Not run |
| ALIAS-021 | Run `koto kill` | Same result as `koto vm kill`. | Not run |
| ALIAS-022 | Run `koto pause` | Same result as `koto vm pause`. | Not run |
| ALIAS-023 | Run `koto unpause` | Same result as `koto vm unpause`. | Not run |
| ALIAS-024 | Run `koto rm` | Same result as `koto vm rm`. | Not run |
| ALIAS-025 | Run `koto rename` | Same result as `koto vm rename`. | Not run |
| ALIAS-026 | Run `koto update` | Same result as `koto vm update`. | Not run |
| ALIAS-027 | Run `koto wait` | Same result as `koto vm wait`. | Not run |
| ALIAS-028 | Run `koto logs` | Same result as `koto vm logs`. | Not run |
| ALIAS-029 | Run `koto exec` | Same result as `koto vm exec`. | Not run |
| ALIAS-030 | Run `koto cp` | Same result as `koto vm cp`. | Not run |
| ALIAS-031 | Run `koto attach` | Same result as `koto vm attach`. | Not run |
| ALIAS-032 | Run `koto stats` | Same result as `koto vm stats`. | Not run |
| ALIAS-033 | Run `koto top` | Same result as `koto vm top`. | Not run |
| ALIAS-034 | Run `koto inspect` | Same result as `koto vm inspect`. | Not run |
| ALIAS-035 | Run `koto compose restart` | Same result as `koto vm restart`. | Not run |
| ALIAS-036 | Run `koto compose stop` | Same result as `koto vm stop`. | Not run |
| ALIAS-037 | Run `koto compose start` | Same result as `koto vm start`. | Not run |
| ALIAS-038 | Run `koto compose exec` | Same result as `koto vm exec`. | Not run |
| ALIAS-039 | Run `koto compose rm` | Same result as `koto vm rm`. | Not run |
| ALIAS-040 | Run `koto compose top` | Same result as `koto vm top`. | Not run |

## API: Firecracker API coverage [verify]

| ID | Test | Expected result | Result |
|---|---|---|---|
| API-001 | `/` through `koto vm instance-info` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-002 | `/version` through `koto firecracker version` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-003 | `/vm/config` through `koto vm config show` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-004 | `/machine-config` through `koto vm machine-config` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-005 | `/cpu-config` through `koto vm cpu-config` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-006 | `/boot-source` through `koto vm boot-source` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-007 | `/drives/{id} (PUT, PATCH)` through `koto vm drive` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-008 | `/drives/{id} (DELETE)` through `koto vm drive detach [--force]` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-009 | `/network-interfaces/{id} (PUT, PATCH)` through `koto vm network-interface` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-010 | `/network-interfaces/{id} (DELETE)` through `koto vm network-interface rm [--force]` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-011 | `/vsock` through `koto vm vsock` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-012 | `/mmds` through `koto vm mmds` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-013 | `/mmds/config` through `koto vm mmds config` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-014 | `/logger` through `koto vm logger` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-015 | `/metrics` through `koto metrics firecracker` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-016 | `/balloon` through `koto vm balloon` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-017 | `/balloon/statistics` through `koto vm balloon stats` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-018 | `/balloon/hinting/start, status, stop` through `koto vm balloon hinting` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-019 | `/entropy` through `koto vm entropy` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-020 | `/serial` through `koto vm serial` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-021 | `/hotplug/memory` through `koto vm hotplug-memory` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-022 | `/enclave` through `koto vm enclave` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-023 | `/pmem/{id}` through `koto vm pmem` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-024 | `/device-passthrough/{id}` through `koto vm device-passthrough` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-025 | `/snapshot/create` through `koto snapshot create` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-026 | `/snapshot/load` through `koto snapshot restore` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-027 | `/vm (PATCH)` through `koto vm pause, unpause` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-028 | `/actions (PUT)` through `koto vm start, vm action` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |
| API-029 | `Jailer` through `koto jailer` | The integration test passes on the pinned v1.19.0-dev binary. | Not run |

## GATE: Release acceptance

| ID | Test | Expected result | Result |
|---|---|---|---|
| GATE-001 | Host: Detect KVM | The operation is successful. | Not run |
| GATE-002 | Host: Detect Firecracker | The operation is successful. | Not run |
| GATE-003 | Host: Validate permissions | The operation is successful. | Not run |
| GATE-004 | Host: Prepare runtime directories | The operation is successful. | Not run |
| GATE-005 | Host: Recover stale runtime state | The operation is successful. | Not run |
| GATE-006 | Images: Pull OCI image | The operation is successful. | Not run |
| GATE-007 | Images: Extract image layers | The operation is successful. | Not run |
| GATE-008 | Images: Convert root filesystem | The operation is successful. | Not run |
| GATE-009 | Images: Verify image | The operation is successful. | Not run |
| GATE-010 | Images: Save image | The operation is successful. | Not run |
| GATE-011 | Images: Load image | The operation is successful. | Not run |
| GATE-012 | VM: Create VM | The operation is successful. | Not run |
| GATE-013 | VM: Start VM | The operation is successful. | Not run |
| GATE-014 | VM: Inspect VM | The operation is successful. | Not run |
| GATE-015 | VM: Pause VM | The operation is successful. | Not run |
| GATE-016 | VM: Resume VM | The operation is successful. | Not run |
| GATE-017 | VM: Stop VM | The operation is successful. | Not run |
| GATE-018 | VM: Restart VM | The operation is successful. | Not run |
| GATE-019 | VM: Remove VM | The operation is successful. | Not run |
| GATE-020 | Networking: Create TAP device | The operation is successful. | Not run |
| GATE-021 | Networking: Attach network interface | The operation is successful. | Not run |
| GATE-022 | Networking: Assign guest network configuration | The operation is successful. | Not run |
| GATE-023 | Networking: Enable NAT | The operation is successful. | Not run |
| GATE-024 | Networking: Publish a port | The operation is successful. | Not run |
| GATE-025 | Networking: Remove network resources | The operation is successful. | Not run |
| GATE-026 | Storage: Create volume | The operation is successful. | Not run |
| GATE-027 | Storage: Attach volume | The operation is successful. | Not run |
| GATE-028 | Storage: Detach volume | The operation is successful. | Not run |
| GATE-029 | Storage: Preserve volume after VM removal | The operation is successful. | Not run |
| GATE-030 | Storage: Back up volume | The operation is successful. | Not run |
| GATE-031 | Storage: Restore volume | The operation is successful. | Not run |
| GATE-032 | Guest agent: Connect over vsock | The operation is successful. | Not run |
| GATE-033 | Guest agent: Check agent health | The operation is successful. | Not run |
| GATE-034 | Guest agent: Execute command | The operation is successful. | Not run |
| GATE-035 | Guest agent: Copy file into guest | The operation is successful. | Not run |
| GATE-036 | Guest agent: Copy file from guest | The operation is successful. | Not run |
| GATE-037 | Guest agent: Read guest statistics | The operation is successful. | Not run |
| GATE-038 | Recovery: Detect Firecracker process exit | The operation is successful. | Not run |
| GATE-039 | Recovery: Detect stale API socket | The operation is successful. | Not run |
| GATE-040 | Recovery: Detect stale PID | The operation is successful. | Not run |
| GATE-041 | Recovery: Recover incomplete VM state | The operation is successful. | Not run |
| GATE-042 | Recovery: Avoid deleting persistent volumes during recovery | The operation is successful. | Not run |
| GATE-043 | End-to-end: Pull image, create VM, boot VM, connect agent, publish port, stop VM, restart VM, remove VM | The operation is successful. | Not run |

## Commands with two forms (<vm> and <name>), listed only one time

- `koto vm balloon set <name>`
- `koto vm balloon stats <name>`
- `koto vm drive ls <vm>`
- `koto vm entropy show <name>`
- `koto vm hotplug-memory set <name>`
- `koto vm mmds set <name>`
- `koto vm serial set <name>`
