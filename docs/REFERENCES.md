# Positioning + reference audit

**Lock:** koto is a CLI for Firecracker microVMs, like the Docker CLI
for containers. Firecracker is the VMM; koto does not replace it and
invents no microVM/firewall/scheduler primitive. Koto calls the
Firecracker API directly (`api.sock` + jailer), manages
images/rootfs/host network setup, and adds exactly one new thing:
**networking mode allowlist** in `koto.yml`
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

- `koto.yml` full `koto: 1` services/defaults/networks + compose +
  apply: Docker-familiar convenience; keep thin, do not grow a
  second orchestrator.
- Packer (zero-config JS/PHP/Python builder): convenience; candidate
  to defer behind plain `koto.yml` build.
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
