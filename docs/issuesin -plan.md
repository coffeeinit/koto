# koto issues and plan

Status: MVP. This file records decisions, open items, and the plan. Update it when a decision changes.

Target runtime: Firecracker v1.18.0 (confirm the exact version before coding).
Goal: one CLI and orchestrator, with Docker-style and Kubernetes-style commands as feature modules. This goal does not change.

---

## 1. Decisions

| ID | Topic | Decision |
|---|---|---|
| D1 | Root filesystem | Default root is tmpfs. A VM with no root filesystem is valid. |
| D2 | Persistent root | Opt-in with `--format=ext4` on `koto run`, `koto create`, and `koto image pull`/`build`. Creates a per-VM ext4 root disk. |
| D3 | Jailer | Off by default in MVP. Enabled by a setting in `config.toml` (`[security] jailer = true`) and by `--jailer` on the command line. Turn it on by default before production. |
| D4 | Kernel | Use the `vmlinux` build that matches the pinned Firecracker release. Record its SHA-256 in the kernel record. Check the Firecracker getting-started guide for the version. |
| D5 | Version pinning | Pin the Firecracker version in one file. Check it at startup and in `koto doctor`. |
| D6 | Secrets | No secret vault in MVP. Host-side secret reads are not allowed for guests. Env values are stored in the VM record with `0600` permissions. |
| D7 | Isolation | A guest reads no host paths. Host folder mounts (`-v SRC:DST`) are not in MVP. Guest-to-host access is only through vsock. |
| D8 | VM-to-VM traffic | Blocked by default. VMs reach each other only by IP. No DNS names between VMs. |
| D9 | Config format | YAML only for `koto.yml` and compose files. TOML for the host config. |
| D10 | Clock | Sync the guest clock after restore. Follow the Firecracker guidance. Record the step in the snapshot restore code. |
| D11 | Logs | The guest log stream is kept in tmpfs in MVP. Persistent logs are a later decision. |
| D12 | macOS | Linux host only in MVP. macOS support is a later decision (see section 4). |
| D13 | v2 | Start after v1 is complete. |

---

## 2. Priority 1 (MVP blockers)

| # | Item | Notes |
|---|---|---|
| P1-1 | Writable root with `--format=ext4` | Create the per-VM ext4 disk at run time. Mount it as the root drive. tmpfs stays the default. |
| P1-2 | Jailer on/off setting | Read `[security] jailer` from config. Add `--jailer` and `--no-jailer` flags. Default off in MVP. Plan the default change for production. |
| P1-3 | Firecracker and kernel version pin | Store the pinned version and the kernel SHA-256. Check both in `koto doctor`. |
| P1-4 | API definition | Define each CLI command as an endpoint in `api-spec/openapi.yaml`. Add socket permissions and token auth. |
| P1-5 | CPU platform field | Add `platform` (`linux/amd64`, `linux/arm64`) to image and VM records. Reject a mismatch at create time. |
| P1-6 | Snapshot compatibility | Store the Firecracker version, CPU template, and host CPU in each snapshot. Refuse a restore that does not match. |
| P1-7 | Host capacity check | `koto host capacity` shows free memory and CPU. `run` refuses overcommit unless `--allow-overcommit` is set. |
| P1-8 | Guest isolation rules | No host mounts. No host paths in the guest. Vsock is the only host channel. Test each rule. |
| P1-9 | VM-to-VM block | Add nftables rules that drop traffic between VM subnets. Allow only the rules the user adds. Test it. |
| P1-10 | Clock sync after restore | Add the clock step to the restore path. Test it. |

---

## 3. Priority 2 (after MVP)

| # | Item | Notes |
|---|---|---|
| P2-1 | Log rotation | Define `--log-max-size` and the default. Logs stay in tmpfs until P2-2 is decided. |
| P2-2 | Persistent logs | Decide where logs live after the restart. |
| P2-3 | Jailer default on | Change the default in `config.example.toml` and the release notes. |
| P2-4 | Secret handling | Revisit if the user needs encrypted values. |
| P2-5 | Output formats | Add `-o yaml` and `-o wide`. |
| P2-6 | Name lookup | Decide whether name lookup between VMs is needed. D8 says no. |
| P2-7 | Remote client | Client mode for macOS. See section 4. |
| P2-8 | Command cleanup | Apply the removals in the v1 gap review (section 5). Fix the numbering and mapping errors. |

---

## 4. Open question: macOS

Apple `container` runs on Apple silicon and macOS 26 or later. It uses Apple's virtualization framework. Koto uses Firecracker, which needs `/dev/kvm`. Firecracker does not run on macOS.

Options to evaluate:

| Option | Description | Trade-off |
|---|---|---|
| A. Remote client | `koto` on macOS talks to `koto` on a Linux host over the HTTP API. | Simple. Needs a Linux machine. |
| B. Linux VM host | Run a Linux VM on macOS (for example with Lima or a similar tool), then run koto inside it. | Works offline. Nested virtualization must be enabled on Apple silicon. Check that the VM supports KVM. |
| C. Use Apple `container` | Use Apple's runtime for macOS and keep koto for Linux. | Different isolation model. Not Firecracker. |

Next step: test option B on an Apple silicon Mac. Check that `/dev/kvm` exists inside the Linux VM before choosing. Record the result here.

---

## 5. Version V2 (Kubernetes-style)

Start after the v1 MVP passes its tests.

| # | Item | Notes |
|---|---|---|
| V2-1 | `status`, `conditions`, `generation`, `observedGeneration` | Add to each resource. |
| V2-2 | Rollout strategy | `maxSurge` and `maxUnavailable`. Gate each step on the health check. |
| V2-3 | Reconcile rules | Loop interval, backoff, and what happens when a user stops a replica by hand. |
| V2-4 | Autoscaler inputs | Metric source, cooldown, and scale-down delay. |
| V2-5 | Gateway | Document the difference from `koto port`. Add health input, protocol, and TLS. |
| V2-6 | Apply schema | Define `apiVersion` and the schema for each kind in `pkg/kotoapi`. Define when `apply` is idempotent. |
| V2-7 | Quota | Define the quota owner. Enforce on create and scale. |
| V2-8 | Phase split | Phase 1: `vmgroup`, `autoscaler`, `gateway` on one host. Phase 2: `node` and `cluster` with mutual TLS. |

---

## 6. Open items

| ID | Item | Owner | Status |
|---|---|---|---|
| O1 | Confirm the Firecracker v1.18.0 version and matching kernel | You | Open |
| O2 | Test macOS option B (Linux VM with KVM) | You | Open |
| O3 | Decide the default for the jailer before production | You | Open |
| O4 | Confirm the clock step after restore against Firecracker docs | You | Open |
| O5 | Confirm the `--format=ext4` disk size default and resize rule | You | Open |

---

## 7. Change log

| Date | Change |
|---|---|
| Initial | Created from the v1 and v2 gap review. Decisions D1 to D13 recorded. |


# Koto v1 and v2: Gap Analysis

The project goal does not change. Koto remains one CLI and orchestrator. Docker-style and Kubernetes-style commands remain feature modules. This review adds rules, fixes errors, and removes duplicate commands.

**Sources:**
- Firecracker items from your v1 Appendix A and Appendix E. I did not check these against the Firecracker v1.18.0 API reference. Check each item before you write code.
- The Apple `container` README.
- The firecracker-containerd README. The project is archived.

## 1. Lessons from Apple container

| Topic | What Apple container does | Action for koto |
|---|---|---|
| Daemon | `container system start` starts a service. Commands call that service. | Define the koto daemon. State what `koto system start` runs. |
| Platform | Requires Apple silicon and macOS 26 or later. | State that the host runs Linux with `/dev/kvm`. Add a remote client mode for macOS users. |
| Compatibility policy | CLI and API compatibility hold within one major version. | Add the same policy to koto. |
| Experimental label | The `cluster` command is marked experimental. | Mark the v2 node, cluster, and gateway commands as experimental. |
| Label filter | `container ls` supports `--label`. | Keep `--filter label=K=V` and document it. |
| Home folder sharing | A Linux machine shares the home folder. | Show an explicit `-v` example. Do not share folders by default. |
| Uninstall data policy | Uninstall has keep (`-k`) and delete (`-d`) options. | Add the same options to `koto uninstall`. |
| Image signing | The repository has a signing folder. | Add optional signature checks in v2. |

## 2. Lessons from firecracker-containerd

| Topic | What happened | Action for koto |
|---|---|---|
| Dependency on containerd | The project is archived. Users who depend on it have no updates. | Keep koto standalone. Do not add containerd as a dependency. |
| Jailer | The jailer was listed as a future item. It was not finished. | Use the jailer for every VM in v1. Do not leave it as information only. |
| Kubernetes conformance | CRI conformance was a goal. It was not reached. | Do not promise CRI or Kubernetes conformance. Use Kubernetes-style names only. |
| Several containers per VM | The project allowed several containers in one VM. | Decide between one workload per VM or a pod-style group. Write the decision down. |
| CNI networking | CNI plugins added complexity. | Keep the koto `hostnet` package. Do not add CNI in v1. |
| Guest agent | The guest agent runs `runc` inside the VM. | Keep `koto-init`. Run one command per VM. Document that the guest has no `runc`. |

## 3. Gaps in v1 (Docker-style)

| # | Gap | Why it matters | Suggested addition | Priority |
|---|---|---|---|---|
| 1 | No writable root file system | The root file system is read-only squashfs. Docker apps expect to write to `/`. v1 removed `commit` and `diff`, so there is no replacement. | Add `--writable-root`. Use a per-VM ext4 disk with overlayfs. Or use tmpfs. State what survives a stop. | P1 |
| 2 | Jailer is not the default | A VM without the jailer has weak host isolation. | Run every VM under the jailer. Run the supervisor as a non-root user. Set cgroup limits. | P1 |
| 3 | No API or auth rules | The plan has an API, but the specs do not define it. | Add an API section. Map each CLI command to one endpoint. Add token auth and socket permissions. | P1 |
| 4 | No CPU architecture field | An image built for one CPU type cannot run on another. The kernel must match the host. | Add `platform`, for example `linux/amd64` or `linux/arm64`. Reject a mismatch at create time. | P1 |
| 5 | No version matrix | Snapshots depend on the Firecracker version, the CPU template, and the host CPU. | Add a compatibility table. Store the version and template in each snapshot. Refuse a restore that does not match. | P1 |
| 6 | No host capacity check | VMs can overcommit host memory and CPU. | Add `koto host capacity`. `run` refuses overcommit unless `--allow-overcommit` is set. | P1 |
| 7 | Secrets are plain values | `-e` values are stored in `vm.json` without protection. | Add `koto secret`. Store values in a `0600` file or encrypt them. Add `--secret` to `run`. | P2 |
| 8 | Name lookup is only planned | Docker users expect to reach another VM by name. | Define `network dns` for v1 or state that it is not in v1. | P2 |
| 9 | Only table and JSON output | Kubernetes users expect YAML. | Add `-o yaml` and `-o wide`. | P3 |
| 10 | Clock after restore | A restored guest clock can be wrong. | Document the clock sync step. Check the Firecracker guidance. | P2 |
| 11 | Logs have one stream | Logs come from the serial console only. Rotation is only planned. | Define log rotation. Define the `--log-max-size` default. | P2 |
| 12 | Platform not stated | Users may try to run koto on macOS. | State the platform in the README. Add a remote client mode. | P2 |

## 4. Gaps in v2 (Kubernetes-style)

| # | Gap | Suggested addition | Priority |
|---|---|---|---|
| 1 | No `status` block | Add `status`, `conditions`, `generation`, and `observedGeneration`. | P1 |
| 2 | No rollout strategy | Add `maxSurge` and `maxUnavailable`. Gate each step on the VM health check. | P1 |
| 3 | Reconcile rules missing | State the loop interval and backoff. Define what happens when a user runs `koto vm stop` on a replica. | P1 |
| 4 | Autoscaler has no inputs | Add a metric source, a cooldown, and a scale-down delay. | P2 |
| 5 | Gateway overlaps with `koto port` | `koto port` is host NAT. The gateway is a layer 7 balancer. Document both roles. Add health input, protocol, and TLS. | P2 |
| 6 | Node security missing | A remote node needs mutual TLS and a node token. | P1 if multi-node |
| 7 | Quota key missing | Define the quota owner. Enforce the quota on create and scale. | P2 |
| 8 | Apply rules missing | Define the schema for each kind in `pkg/kotoapi`. Define `apiVersion`. Define when `koto apply` is idempotent. | P1 |
| 9 | Scope too large | Multi-node work is large. Use phase 1 for one host, then phase 2 for nodes. | Decision |

**Scope recommendation:** Build v2 in two phases.
- Phase 1: `vmgroup`, `autoscaler`, and `gateway` on one host.
- Phase 2: `node` and `cluster`, with remote security.

## 5. Items to remove, defer, or move

| Item | Action | Reason |
|---|---|---|
| `koto vm commit`, `koto vm diff`, `koto image rebuild` | Remove until the writable root exists. | These commands depend on a writable layer that v1 does not define. |
| `koto image convert`, `koto image promote`, `koto image deprecate`, `koto registry search` | Defer. | Not needed for the first release. |
| `koto vm balloon hinting`, `koto vm balloon reporting`, `koto vm entropy set`, `koto vm serial set` | Defer. Keep `show` commands. | Niche options. |
| `koto firecracker seccomp inspect`, `koto snapshot-editor`, `koto cpu-template helper` | Move to an optional debug group. | Not part of the core workflow. |
| `koto network route *`, `koto network dns` | Defer past v1, unless name lookup is needed. | Routing is not needed for the first release. |
| `koto host top` and `koto vm top` | Keep one. Make `host top` an alias. | Duplicate. |
| `koto install`, `koto uninstall`, `koto upgrade` | Use the scripts in `build/package`. Keep `koto doctor`. | Packaging belongs in scripts. |
| `koto vm drive attach` | Remove. Use `koto volume attach`. | Duplicate path. |
| `koto vm device ls` | Remove. | Network and volume commands cover this. |
| `koto vsock listen` | Remove. | Your Appendix E shows that Firecracker cannot provide this. |
| `koto vm wait-healthy` and `koto vm wait` | Keep one. | Duplicate. |
| v2 `autoscaler`, group `quota`, `gateway` | Move to v2 phase 2 if phase 1 needs them. | Depends on metrics and one-host scheduling. |

## 6. Errors and duplicates in the current files

**Structure errors**
1. Section numbers skip 12 to 17, 19, 21 to 24, and 29 to 30. Restore the missing sections or renumber.
2. Section 2 is titled "Declarative resources." It lists only `koto create`. Move `koto create` to section 5.

**Mapping errors**
3. Appendix A maps `/cpu-config` to `koto vm machine-config show-template`. That command is not in the list. Use `koto vm cpu-config`.
4. Appendix A maps `/vsock` to `koto vsock`. Appendix A maps `/mmds` to `koto mmds`. Neither top-level command exists. Use `koto vm vsock` and `koto vm mmds`.
5. Appendix E uses `koto vm memory-hotplug set`. Section 6 uses `koto vm hotplug-memory set`. Choose one.
6. Appendix E uses `koto vm balloon stats`. Section 27 uses `koto vm balloon statistics`. Choose one.
7. `koto vm shutdown` and `koto vm reboot` depend on `SendCtrlAltDel`. This does not work in the current design. The boot arguments disable the i8042 keyboard controller (`i8042.noaux`, `i8042.nomux`, `i8042.nopnp`, `i8042.dumbkbd`). Ctrl-Alt-Del cannot reach the guest. Use the agent signal for graceful stop.

**Duplicate commands**
8. `koto vm machine-config show` appears twice in Appendix A.
9. `koto vm drive` appears twice in Appendix A.
10. `koto snapshot create` appears twice in Appendix E.
11. `koto debug` and `koto vm debug` both appear. Keep `koto vm debug`.
12. Snapshot commands appear as `koto snapshot`, `koto vm snapshot`, and `koto snapshot create`. Keep `koto snapshot`.
13. Flush commands appear as `koto vm metrics flush`, `koto metrics firecracker --flush`, and `koto vm action FlushMetrics`. Keep `koto vm metrics flush`.
14. Disk resize appears as `koto vm disk resize` and `koto volume resize`. Keep `koto volume resize`.
15. `koto vm jailer inspect` and `koto jailer inspect` both appear. Keep `koto jailer inspect`.
16. Balloon, entropy, serial, hotplug, mmds, and logger settings appear in section 6 and section 27. Keep section 6 only.

## 7. Decisions to write down before coding

1. **Workload model:** One workload per VM, or a pod-style group of workloads.
2. **Writable root:** tmpfs, or per-VM ext4 with overlayfs. State what survives a stop.
3. **Daemon and API:** Define the process, the socket path, and token auth.
4. **Platform:** Linux on x86_64 and arm64 only. State the macOS client plan.
5. **Jailer:** Required for every VM in v1.
6. **v2 scope:** One host in phase 1. Remote nodes in phase 2.
7. **Compatibility:** Define the CLI, API, and data compatibility rules for each major version.

## 8. Summary

The v1 and v2 files define a clear base. They need fewer duplicate commands, a security default, a writable root decision, a daemon and API model, platform rules, and a phased v2 scope. Make these changes before you write the `internal/` packages. The one-binary design and the feature modules do not change.