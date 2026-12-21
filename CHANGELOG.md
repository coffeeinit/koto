# Changelog

## v1.0.0-beta.2 — proposed, not tagged (deny-default + scale)

### BREAKING: deny-default firewall baked into every image
- **No baked allow = no access.** Images built/pulled/converted/loaded
  without a `firewall:` policy now carry explicit deny-all (in + out)
  in the image record. `apt`/`apk`/`pip`/`npm` updates, DNS, NTP and
  telemetry inside a VM fail until `allow_out` is baked.
  Migration: add `firewall: {default: deny, allow_out: [...]}` for
  exactly what the VM may reach (preferred), or `egress: nat` to
  explicitly open outbound (your responsibility; inbound stays deny,
  metadata/LAN/loopback still blocked). Run-time may narrow baked
  policy, never widen (except explicit `--firewall-widen`, logged).
- Per-agent images (`examples/ai-agents/`): separate image + baked
  allowlist per agent type (PyPI-only, crates-only, npm-only, ...).
  Policy travels via save/load, OCI export/import, push/pull;
  tamper-evident PolicyDigest; baked `profile: ai-agent` enforced
  at run (jailer fail-closed, no -p, TTL).
- Scale: capacity admission + `koto host capacity`, Prometheus
  `koto metrics prometheus`, replicas (same-policy) in
  run/apply/compose, scheduler primitives, heartbeat capacity.
- Security: per-VM jailer UID/GID, lifecycle flock, PID identity
  before kill, snapshot path validation, MMDS disable_host_get
  default, inspect secret redaction, build-step host-network warning.
- Docs: `docs/SECURITY.md`, `docs/SCALE.md`, `docs/RELEASE-v1-beta.md`.

## v1.0.0-beta — Docker-style CLI for Firecracker `v1.19.0` (not GA; KVM verification in progress)

### Highlights
- **Single Static Go Binary + Slim Guest Init (`koto` / `/koto-init`)**: Zero runtime dependencies outside standard Linux tools (`firecracker`, `jailer`, `ip`, `nft`, `mksquashfs`, `mkfs.ext4`). Invoking `koto` as `/koto-init` (or PID 1) boots the embedded virtio-vsock guest agent directly.
- **YAML-Only MicroVM Image Builder (`koto build`) & Exclusive OCI/Docker Converter (`koto convert`)**:
  - Supports **Simple Docker-like `koto.yml`** and **Full `koto: 1`** manifests (strictly rejecting `Dockerfile`).
  - Packs read-only `squashfs` (`zstd|gzip|xz|lz4`) or writable `ext4` rootfs with paired `vmlinux` kernels.
  - Converts exclusive OCI layouts (`oci-dir:`, `oci-archive:`, `oci://`), Docker `docker save` tarballs (`docker-archive:`, `docker://`), or `koto.yml` / GitHub repositories (`#ref:subdir`).
  - `koto run` hydrates unset VM, network, storage, and security defaults from `koto.yml` while CLI flags always override, and runs cleanly from pure CLI flags without any YAML file.
- **Defense-in-Depth Isolation**:
  - **Jailer + Seccomp**: Per-VM jailer chroot staging, UID/GID drop, PID namespace isolation, resource limits, cgroups v2, and Firecracker seccomp profiles (`advanced` | `basic` | `off` | `.json`/`.bpf`). The jailer is on by default for new VMs when a usable `jailer` binary is present, with a warned fallback to unjailed Firecracker when it is missing/unusable (`koto doctor` warns too); `--no-jailer` / `jailer: false` opts out, explicit `--jailer` fails closed, and existing VM records are unchanged.
  - **Localhost-Isolated Networking by Default**: Blocks guest access to host `127.0.0.0/8` and host-local sockets (`fib daddr type local`), exposes **zero ports** unless explicitly published (`-p`), and enforces outbound (`nat` | `none` | `restricted` with CIDR:port rules), inbound (`deny` | `allow`), and custom DNS resolvers.
- **Firecracker `v1.19.0` Coverage**:
  - Built-in (`None`, `C3`, `T2`, `T2S`, `T2CL`, `T2A`, `V1N1`) and custom `/cpu-config` templates (`koto cpu-template init|show|validate`).
  - Typed Firecracker Unix-socket client for `/machine-config` (`pcie_hotplug_ports`, `huge_pages`, `track_dirty_pages`), `/pmem`, `/device-passthrough`, `/enclave`, `/hotplug/memory`, `/balloon/hinting`, `/mmds`, `/snapshot/*` (`SharedMemfd`, `clock_realtime`, diff snapshots).
  - Storage volumes (`ext4`, `squashfs`, `raw` with `--seed` & `--label`) and guest `tmpfs` (`size=`, `mode=`).
- **Companion Registry (`koto-registry`)**: Standalone pure-Go OCI Distribution v2 server with a pluggable `engine.StorageEngine` interface and embedded WAL/CAS engine.

## v0.15.0 — Firecracker `v1.19.0` Preview
- Typed Swagger/OpenAPI structs, `koto: 1` manifest parser, `apply`/`diff`/`delete`/`get`, PCIe hotplug, pmem, VFIO passthrough, memory hotplug, and SharedMemfd snapshots.

## v0.1.0 — Initial Prototype
- Core VM lifecycle, initial squashfs packing, guest vsock agent, bridge + nftables NAT, and ext4 volumes.
