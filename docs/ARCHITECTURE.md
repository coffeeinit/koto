# Koto Architecture (`v1.0.0-beta`)

Koto is a minimalist, single-binary microVM orchestrator written in pure Go with zero external runtime dependencies beyond standard Linux kernel facilities (`KVM`, `tap`/`bridge`, `nftables`, `cgroups v2`) and Firecracker `v1.19.0`.

## Design Principles

1. **One Static Binary (`CGO_ENABLED=0`)**:
   - On the host, `koto` manages images, volumes, networks, nftables rules, jailer chroot staging, and Firecracker process supervision.
   - Inside each microVM guest, `/koto-init` runs as PID 1 (either the standalone slim `./guest` binary or `koto` itself invoked as `/koto-init`), mounts `/proc`, `/sys`, `/dev`, `/tmp`, `/run`, mounts attached `ext4`/`squashfs`/`tmpfs` drives, configures `/etc/resolv.conf` + hostname, serves the host `virtio-vsock` agent on CID `3`, port `5000`, reaps zombies, and triggers clean VM exit via `LINUX_REBOOT_CMD_RESTART`.
2. **Direct Firecracker Unix Socket Control (No Wrapper Daemons)**:
   - Every VM owns `<KOTO_HOME>/vms/<name>/api.sock` and `vsock.sock` (symlinked into `<KOTO_HOME>/jailer/firecracker/<vm>/root` when the jailer is active — the default for new VMs with a usable `jailer` binary, unless `--no-jailer`/`jailer: false` opts out).
   - Typed Swagger/OpenAPI structs in `internal/fc/` talk directly to `/machine-config`, `/cpu-config`, `/boot-source`, `/drives/{id}`, `/pmem/{id}`, `/device-passthrough/{id}`, `/network-interfaces/{id}`, `/hotplug/memory`, `/balloon`, `/mmds`, `/enclave`, `/vsock`, `/actions`, and `/snapshot/*`.
3. **YAML-Only MicroVM Image Builder & Exclusive OCI/Docker Converter**:
   - `koto build` executes `firecracker.yml` (`from`, `packages`, `copy`, `symlinks`, `run`, `steps`) from a local directory or remote GitHub/Git URL (`#ref:subdir`), installs `/koto-init`, preserves any user `/init` symlink (e.g., `/sbin/tini`), and packs `rootfs.squashfs` (`zstd|gzip|xz|lz4`) or `rootfs.ext4`.
   - `koto convert` reads `firecracker.yml` directly or converts exclusive OCI layouts/archives (`oci-dir:`, `oci-archive:`, `oci://`) and Docker `docker save` archives (`docker-archive:`, `docker://`) into bootable Firecracker rootfs images without a Docker daemon.
4. **Secure Defaults (Isolation First)**:
   - **Host Localhost Isolation**: `nftables` `koto_host_isolation` hooks on `inet filter` drop guest traffic to `127.0.0.0/8` and `fib daddr type local` by default. Global `net.ipv4.conf.all.route_localnet` is never enabled.
   - **Zero Implicit Port Exposure**: No host ports are published unless explicitly passed via `-p` or `ports:`.
   - **Outbound & Inbound Filtering**: Baked `networking: {mode: deny|allowlist|allow-all, allow_out, allow_in}` per image, immutable at runtime, host nft/DNS enforced.
   - **Seccomp + Jailer (both default for new VMs; jailer falls back with a warning when no usable binary is present, `--no-jailer` opts out, existing records unchanged)**: Per-VM jailer chroot staging (`uid`/`gid` drop, `--new-pid-ns`, cgroups v2 CPU/memory limits, `nofile`/`fsize` rlimits) plus Firecracker seccomp filters (`advanced` level 2 `KillProcess` default).

## Directory Layout

- `main.go`, `dispatch.go`, `wire.go`, `extra.go` — Entrypoint (`koto` CLI + `/koto-init` PID 1 dispatch) and command router
- `guest/`, `internal/guestinit/` — Pure-stdlib guest PID 1 init, signal reaper, stats collector, and vsock agent
- `internal/fc/` — Typed Firecracker `v1.19.0` HTTP-over-Unix-socket client
- `internal/supervisor/` — VM supervision, jailer chroot staging, seccomp wiring, and restart policy loop
- `internal/network/` — Bridge/TAP lifecycle, IPAM, `nftables` localhost isolation, port DNAT, and ingress/egress rules
- `internal/jailer/`, `internal/security/` — Jailer config/cgroups/rlimits and seccomp filter validation/profiles
- `internal/image/` — `firecracker.yml` parser/validator, rootfs builder, OCI Distribution v2 client, OCI/Docker converter, and GitHub context fetcher
- `internal/volume/` — `ext4`, `squashfs`, and `raw` block volumes with `--seed` & `--label` support
- `../koto-registry/` — Companion OCI Distribution v2 server with pluggable `engine.StorageEngine` interface over an embedded WAL/CAS store

## Roadmap: Web UI and node/cluster (owner direction, 2026-12-18)

- **v1:** single-host CLI talking directly to per-VM Firecracker
  `api.sock` Unix sockets (`internal/fc/client.go`); no HTTP
  daemon/server, no remote API. `api.sock` stays local-only.
- **Future Web UI (koto-central):** backend co-located on the
  host, driving koto through the CLI JSON contract / internal
  library packages (see `docs/UI-READINESS.md`). The UI is the
  only remote surface and owns auth; `api.sock` is never exposed.
- **v1.1:** node/cluster features, only after v1 is stable,
  public, and user fixes are in — revising the earlier v2-only
  placement of cluster work. Further features follow
  incrementally. Not implemented in v1.
