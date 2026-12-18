# Changelog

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
