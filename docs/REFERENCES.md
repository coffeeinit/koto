# Positioning + reference audit

**Lock:** koto is a CLI for Firecracker microVMs, like the Docker CLI
for containers. Firecracker is the VMM; koto does not replace it and
invents no microVM/firewall/scheduler primitive. Koto calls the
Firecracker API directly (`api.sock` + jailer), manages
images/rootfs/host network setup, and adds exactly one new thing:
**networking mode allowlist** in `firecracker.yml`
(`networking: {mode: deny|allowlist|allow-all, allow_out, allow_in}`),
baked into the image, immutable at runtime, enforced by host Linux
networking (TAP/bridge/nft/DNS). Everything else is Firecracker API
calls or Docker-familiar CLI convenience. Scheduler/central is
future/optional, not core CLI.

## How reference projects call Firecracker

| Project | Layer | How it calls FC | Image/rootfs | Networking | Copy / avoid for koto |
|---|---|---|---|---|---|
| firecracker-containerd | containerd runtime: control plugin compiled into a custom containerd + `containerd-shim-aws-firecracker` shim (ttrpc) + in-guest agent running runc | Shim launches/configures the VMM (via firecracker-go-sdk), holds api socket + vsock to guest agent; jailer opt-in per CreateVM (runc-style jail option) | OCI layers via devmapper snapshotter -> block devices attached as drives; Debian squashfs+overlay base image builder | Go SDK networking: pre-created TAP or CNI (bridge etc.) | Copy: one shim/process per VM, vsock guest agent, block-device rootfs. Avoid: containerd daemon + custom containerd binary + runc-in-guest + CNI stack — koto is a direct CLI, no daemon/shim |
| Weave Ignite | Docker-like VM manager + `ignited` daemon, GitOps | Runs Firecracker inside a container (`ignite-spawn`), TAP bridged to container veth | OCI image rootfs exported to ext4 block file; kernel from OCI image | CNI / Docker bridge; VM takes container IP | Copy: Docker-familiar UX, OCI image -> VM rootfs. Avoid: daemon, Docker-as-jailer, GitOps controller (dormant project; reference design only) |
| Flintlock (Liquid Metal) | Host lifecycle service (gRPC/HTTP), Cluster API provider backend | Service drives FC (or Cloud Hypervisor) per microVM via firecracker-go-sdk; guest agent over vsock | OCI images via containerd for kernel/initrd/volumes; overlay root volumes, snapshot/clone | TAP on optional Linux bridge, DHCP/static; no egress allowlist | Copy: OCI kernel/rootfs, vsock exec, TAP/bridge. Avoid: gRPC service + containerd dependency + multi-VMM abstraction — koto is single-host CLI |
| Kata Containers (FC backend) | OCI/CRI container runtime, shim v2 per pod | Shim starts hypervisor (FC = one backend), kata-agent in guest over vsock/ttRPC creates containers | Guest kernel + minimal rootfs/initrd; container rootfs via devmapper block device on FC (no virtio-fs) | virtio-net; host netns/CNI from Kubernetes | Copy: agent-over-vsock pattern, block rootfs on FC. Avoid: Kubernetes/CRI/shim machinery, container-in-VM model |
| firecracker-go-sdk | Go library wrapping FC API | `Config{SocketPath, KernelImagePath, Drives, MachineCfg, JailerCfg}` -> `NewMachine` -> handlers PUT boot-source/drives/network-interfaces/vsock/mmds/machine-config, then InstanceStart; JailerCommandBuilder builds jailer exec | Caller supplies rootfs drive files | Caller supplies TAP/CNI config; SDK registers network-interfaces | Copy: config-then-start order, jailer command shape, typed models. Note: SDK deprecated 2026-11; koto talks to api.sock directly with its own typed client — same calls, no SDK dependency |
| AWS Lambda / Fargate model | Managed service on Firecracker | One FC process per microVM, REST API on Unix socket, jailer chroot/uid/cgroup/seccomp, snapshot pause/restore (SnapStart) | Service-managed rootfs/kernel | Host-side filtering; FC itself does no traffic filtering | Copy: jailer always, per-VM process, snapshot model, host-enforced networking. Avoid: claiming service-scale scheduling — future/optional only |

Sources:
- firecracker-containerd: https://deepwiki.com/firecracker-microvm/firecracker-containerd ; https://www.pandastack.ai/blog/firecracker-containerd-explained/
- Weave Ignite: https://ignite.readthedocs.io/en/stable/FAQ/ ; https://pkg.go.dev/github.com/weaveworks/ignite@v0.10.0
- Flintlock: https://pkg.go.dev/github.com/liquidmetal-dev/flintlock ; https://flintlock.liquidmetal.dev/
- Kata: https://raw.githubusercontent.com/kata-containers/kata-containers/main/docs/Developer-Guide.md ; https://idlemodels.com/guides/kata-containers
- firecracker-go-sdk: https://pkg.go.dev/github.com/xinyanmsft/firecracker-go-sdk
- Lambda/Fargate model: https://www.browserbase.com/blog/what-is-firecracker
- Firecracker docs (local checkout `~/workspace/firecracker/docs/`): network-setup (TAP backend only, host NAT/bridge/nft), prod-host-setup (FC does no egress filtering; host nft/iptables, drop metadata), jailer, snapshotting, mmds, ballooning.

## Invented-abstraction audit (candidates to cut/defer, not expanded)

Beyond networking allowlist + command-loop closure, these existing
koto surfaces are CLI convenience or candidates to cut/defer next
release — none expanded in this bundle:

- `firecracker.yml` full `koto: 1` services/defaults/networks + compose +
  apply: Docker-familiar convenience; keep thin, do not grow a
  second orchestrator.
- Packer (zero-config JS/PHP/Python builder): convenience; candidate
  to defer behind plain `firecracker.yml` build.
- `internal/scheduler` placement primitives + node-agent/central
  join: future/optional, not core CLI; do not present as scheduler.
- Capacity admission, Prometheus metrics export: host CLI reporting
  convenience only.
- Profile `ai-agent`, TTL: preset of FC/jailer flags, convenience.
- Registry companion (`koto-registry`): OCI distribution convenience;
  standard OCI registries remain the reference.
- Names that duplicate FC API concepts keep FC/Docker names where
  safe (`machine-config`, `boot-source`, `drives`,
  `network-interfaces`, `vsock`, `balloon`, `mmds`, `snapshot`);
  see the Firecracker API column in `docs/COMMANDS.md`. Remaining
  koto names (`networking:` allowlist) are the one added concept.

## Missing-check vs reference projects (2026-12-22)

In-scope for a Docker-like Firecracker CLI, status in koto:

| Reference feature | Koto status |
|---|---|
| Ignite `ssh <vm>` + key provisioning | Not built: `exec`/`console`/`cp` over vsock cover access; SSH needs sshd in guest image + published/allowlisted port. Candidate, not invented here. |
| Ignite create-time `--copy-files`, `--size`, OCI kernel | Covered: `cp`, volume/disk sizing, `kernel` in firecracker.yml + kernel store. |
| Flintlock cloud-init/Ignition metadata | Partial: MMDS data via `firecracker.mmds.data` in firecracker.yml; no cloud-init datasource. Candidate. |
| Flintlock OCI kernel+initrd artifacts, labels, watch stream | Kernel/initrd in firecracker.yml; labels in firecracker.yml; watch = `events --json` stream. Namespaces out of scope (single-host CLI). |
| firecracker-containerd stub drives, devmapper CoW | Out of scope: one workload per VM; squashfs/ext4 rootfs. |
| Kata `kata-check`/`kata-env`/`kata-overhead`, factory pool | `doctor`/`info`/`host capacity` cover check/env; measured overhead + warm factory pool candidates (snapshot+clone today). |
| go-sdk CNI `tc-redirect-tap`, vsock dial helper | Out of scope: host TAP/bridge is the model; `vm vsock connect` exists. Snapshot `vsock_override` supported. |

Out of scope (daemon/shim/CRI/GitOps/service): containerd control
plugin + shim + runc-in-guest, ignited daemon, flintlockd gRPC +
Cluster API, Kata CRI/RuntimeClass. Koto is a direct CLI.

## dummie (Zerodha Tech) — allowlist UI reference

[dummie](https://github.com/getdummie/dummie) (Made at Zerodha
Tech): self-hosted microVM sandboxes for untrusted/AI code. Go
control plane + Nuxt console, API-first OpenAPI. **QEMU/KVM hosts,
not Firecracker** — reference for allowlist UX, not for VMM calls.

Copy for koto UI/CLI:
- Default-deny egress, allow by **domain + port**, named plainly.
- Every attempt logged **allowed or blocked**, visible in UI.
  Koto CLI equivalent: DNS audit log + nft deny log, exposed as
  JSON (`koto network audit --json`) for the future UI.
- Destination groups as a **future UI layer** concept: admin sets
  of destinations (kind/destination/transport/ports/note).
- Browser-extension style per-VM allowed-destinations management
  as UI pattern.

Avoid / tension, explicit:
- QEMU, control-plane + Postgres/ClickHouse weight, Suricata,
  credential-injection proxy: not CLI today; credential proxy and
  groups are UI/next-release candidates.
- dummie groups are **live-mutable**. Koto adopted mutable with a
  hard boundary: baked image firewall allowlist = baseline; only
  the **host operator** may mutate live per-VM allowlist via CLI
  (future UI same path), audited, reset-to-image restores baseline.
  Guest/AI can never mutate: no vsock policy op, no api.sock from
  guest, editing firecracker.yml inside guest/workspace changes
  nothing running. Destination groups remain a future UI layer.
