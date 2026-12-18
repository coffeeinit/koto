<div align="center">

<img width="1660" height="365" alt="koto-banner-dark" src="https://github.com/user-attachments/assets/bb1e6d07-3d16-4c94-ad36-365d6da8de40" />

<h1>koto</h1>

<p><b>Docker-style CLI for hardware-isolated Firecracker microVMs.</b><br/>
One static Go binary. YAML-only recipes. No Dockerfiles, no daemons.</p>

<p>
<a href="https://github.com/coffeeinit/koto/actions"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/coffeeinit/koto/ci.svg?variant=secondary&size=sm&theme=dark"><img alt="CI" src="https://shieldcn.dev/github/coffeeinit/koto/ci.svg?variant=secondary&size=sm&theme=light"></picture></a>
<a href="https://github.com/coffeeinit/koto/releases"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/coffeeinit/koto/release.svg?variant=secondary&size=sm&theme=dark"><img alt="Latest release" src="https://shieldcn.dev/github/coffeeinit/koto/release.svg?variant=secondary&size=sm&theme=light"></picture></a>
<a href="https://github.com/coffeeinit/koto/blob/main/LICENSE"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/coffeeinit/koto/license.svg?variant=secondary&size=sm&theme=dark"><img alt="License" src="https://shieldcn.dev/github/coffeeinit/koto/license.svg?variant=secondary&size=sm&theme=light"></picture></a>
<a href="https://github.com/coffeeinit/koto/stargazers"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/coffeeinit/koto/stars.svg?variant=secondary&size=sm&theme=dark"><img alt="Stars" src="https://shieldcn.dev/github/coffeeinit/koto/stars.svg?variant=secondary&size=sm&theme=light"></picture></a>
<a href="https://github.com/coffeeinit/koto/commits"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/coffeeinit/koto/last-commit.svg?variant=secondary&size=sm&theme=dark"><img alt="Last commit" src="https://shieldcn.dev/github/coffeeinit/koto/last-commit.svg?variant=secondary&size=sm&theme=light"></picture></a>
</p>

</div>

---

`koto` brings the workflow you already know (`pull`, `build`, `run`, `ps`, `exec`, `logs`, `cp`, `volume`, `network`, `snapshot`, `apply`) to **Firecracker `v1.19.0` microVMs**. Every workload gets its own kernel and a KVM hardware boundary instead of sharing the host kernel like a container.

| | |
| :-- | :-- |
| **CLI version** | `v1.0.0-beta` (KVM e2e verification pending — not yet GA) |
| **Firecracker** | `v1.19.0` |
| **Footprint** | `koto` on the host + `/koto-init` as guest PID 1, both static Go binaries |
| **Control plane** | Pure Firecracker Unix sockets, no external daemon |
| **Recipes** | YAML only (`koto.yml`), never a `Dockerfile` |
| **Images** | Pure-Go OCI Distribution v2 client |

## Why koto

- **Real isolation.** Each microVM runs its own kernel under KVM, further locked down with the Firecracker jailer and seccomp.
- **Familiar UX.** If you can use Docker, you can use `koto run`, `koto exec`, `koto logs`.
- **Secure by default.** Guests cannot reach host localhost, and no host ports are published unless you ask.
- **Nothing to babysit.** No background daemon. The CLI talks straight to each VM's `api.sock` and `vsock.sock`.
- **Simple or declarative.** A 15-line `koto.yml` for one sandbox, or a full multi-service manifest with `depends_on`.

## Table of Contents

1. [Install](#install)
2. [Quickstart](#quickstart)
3. [How it works](#how-it-works)
4. [Image build vs. VM run](#image-build-vs-vm-run)
5. [koto.yml](#kotoyml)
6. [Security and networking](#security-and-networking)
7. [Storage](#storage)
8. [CLI reference](#cli-reference)
9. [Local OCI registry](#local-oci-registry)
10. [Configuration and exit codes](#configuration-and-exit-codes)
11. [Development](#development)
12. [Contributing](#contributing)
13. [License](#license)

## Install

**Requirements:** Linux with KVM (`/dev/kvm`), Firecracker and its `jailer`, a `vmlinux` kernel, and `squashfs-tools` / `e2fsprogs` for image packing. Run `koto doctor` to verify all of it. Full guide: [docs/INSTALL.md](docs/INSTALL.md) (requirements, release tarball, state layout, Docker mapping).

```bash
git clone https://github.com/coffeeinit/koto.git
cd koto

# Builds the host CLI and the static guest init binary
make koto-full
sudo install -m 0755 bin/koto /usr/local/bin/koto

koto doctor
```

## Quickstart

```bash
# 1. Install a kernel
koto kernel install fc-6.1 --file /path/to/vmlinux-6.1 --version 6.1 --default

# 2. Scaffold a manifest (simple, Docker-like) or --full for multi-service
koto init --simple

# 3. Build an image from koto.yml
koto build -f koto.yml -t py-sandbox:latest .

# 4. Run it as an isolated microVM
koto run -d --name py-test -f koto.yml py-sandbox:latest

# 5. Use it like a container
koto exec py-test python3 --version
koto logs py-test
koto stop py-test && koto rm py-test
```

## How it works

```mermaid
flowchart LR
    CLI["koto CLI (host)"] -- "HTTP over Unix socket" --> API["api.sock<br/>Firecracker API"]
    CLI -- "virtio-vsock (CID 3, port 5000)" --> VS["vsock.sock"]
    API --> FC["Firecracker microVM"]
    VS --> INIT["/koto-init (guest PID 1)"]
    FC --- INIT
```

**`api.sock`** at `<KOTO_HOME>/vms/<name>/api.sock` carries the Firecracker API:

- Config: `PUT /machine-config`, `/cpu-config`, `/boot-source`
- Devices: `/drives/{id}`, `/pmem/{id}`, `/network-interfaces/{id}`, `/device-passthrough/{id}`, `/enclave`, `/hotplug/memory`
- Runtime: `/balloon`, `/balloon/hinting/*`, `/mmds/*`, `/vsock`
- Actions: `/actions` (`InstanceStart`, `SendCtrlAltDel`, `FlushMetrics`) and `/snapshot/*`

**`vsock.sock`** at `<KOTO_HOME>/vms/<name>/vsock.sock` (CID `3`, port `5000`) is the channel to `/koto-init`. It powers `koto exec`, `cp`, `stats`, `top` and `health`. Jailed VMs are symlinked transparently, so the CLI works the same either way.

## Image build vs. VM run

| | **Build** (`koto build`, `koto image build`) | **Run** (`koto run`, `koto create`, `koto vm run`) |
| :-- | :-- | :-- |
| **Produces** | An image only | A running microVM |
| **Input** | Strictly `koto.yml` | `koto.yml` **or** CLI flags |
| **Does** | Runs `from`, `packages`, `copy`, `symlinks`, `run`, `steps`; installs `/koto-init` (keeps `/init`); pairs the `vmlinux` kernel; packs the rootfs | Uses the local image cache; if missing, builds from `koto.yml` or pulls via OCI v2 |
| **Rootfs** | `rootfs.squashfs` (default; `zstd`, `gzip`, `xz`, `lz4`) or `rootfs.ext4` (`format: ext4`, `size: 512M`) | n/a |

**File mode:** `koto run -f koto.yml` inherits VM, CPU template, network, volume, tmpfs, jailer and seccomp settings from the file. CLI flags always win.

**Flag mode:** `koto run --cpus 2 --memory 1G IMAGE` needs no `koto.yml` at all.

## koto.yml

### Simple mode (one image, optional runtime settings)

```yaml
name: py-sandbox
from: alpine:3.20
format: squashfs           # squashfs (default) or ext4
squashfs_comp: zstd
packages: [python3, py3-pip, tini]
symlinks:
  /init: /sbin/tini
run:
  - "pip install --break-system-packages poetry"
workdir: /workspace
cpus: 2
memory: 1G
cpu_template: C3
tmpfs: ["/tmp:size=128M,mode=1777"]
jailer: true
seccomp: advanced
egress: restricted
egress_allow: ["1.1.1.1/32:443"]
```

### Full mode (`koto: 1`)

Supports `defaults:`, custom `cpu_templates:`, `networks:`, `volumes:`, `kernels:`, `images:` and dependency-ordered `services:` with `depends_on`.

**CPU templates**

- Built in: `None`, `C3`, `T2`, `T2S`, `T2CL`, `T2A`, `V1N1` (`koto cpu-template list` / `show`)
- Custom: generate with `koto cpu-template init -o cpu-config.json`, check with `koto cpu-template validate cpu-config.json`, then pass `--cpu-config cpu-config.json` or declare it under `cpu_templates:`

## Security and networking

**Jailer.** `--jailer` (or `jailer: true`) stages the kernel, rootfs, config drive, volumes and seccomp filters into `<KOTO_HOME>/jailer/firecracker/<vm>/root`, then launches Firecracker's `jailer` with:

- chroot, UID/GID drop, a new PID namespace
- resource limits and cgroups v2
- inspection via `koto jailer status|verify|config|cgroups|limits|netns|inspect`

**Seccomp.** Defaults to `advanced` (Firecracker strict level 2, `KillProcess`). Also supports `basic`, `off`, or custom `.json` / `.bpf` filters. Manage with `koto security profile list|show|export|validate`.

**Localhost isolation and no default port forwarding**

- Host `127.0.0.0/8` and host-local sockets (`fib daddr type local`) are **blocked from guests by default**. Opt out with `--allow-localhost`. Global `route_localnet` is never enabled.
- **No host ports are exposed** unless you pass `-p [HOST_IP:]HOST:GUEST[/tcp|udp]`.

**Network policy** (per network or per VM)

| Flag | Values / format |
| :-- | :-- |
| `--driver` | `nat`, `isolated`, `bridged` |
| `--outbound` | `nat`, `none`, `restricted` |
| `--outbound-allow` / `--outbound-deny` | `CIDR[:PORT]` |
| `--inbound` | `deny`, `allow` |
| `--inbound-allow` | `CIDR[:PORT]` |
| `--dns` | `IP` |

Run `koto security check` to audit host permissions, localhost isolation, seccomp and any exposed ports.

## Storage

```bash
koto volume create --size 2G --format ext4 --seed ./seed --label DATA myvol
```

| Format | Notes |
| :-- | :-- |
| `ext4` | Writable, single-writer; online check, resize, backup and snapshot |
| `squashfs` | Read-only compressed bundle volumes (add `--read-only`) |
| `raw` | Raw block devices |

**tmpfs** gives ephemeral guest-RAM mounts: `--tmpfs /cache:size=64M,mode=0755`, or `tmpfs:` in `koto.yml`.

## CLI reference

| Area | Commands |
| :-- | :-- |
| **VM lifecycle** | `run`, `create`, `ps`, `start`, `stop`, `restart`, `pause`, `unpause`, `kill`, `wait`, `rm`, `rename`, `exec`, `cp`, `attach`, `logs`, `stats`, `top`, `inspect`, `update`, `events`, `console` |
| **Firecracker controls** (`koto vm ...`) | `instance-info`, `machine-config`, `cpu-config`, `boot-source`, `drive`, `pmem`, `device-passthrough`, `network-interface`, `vsock`, `balloon`, `hotplug-memory`, `entropy`, `serial`, `mmds`, `enclave`, `export`, `import`, `api` |
| **Images and registries** | `build`, `image ...`, `convert`, `pull`, `push`, `tag`, `rmi`, `save`, `load`, `registry ...`, `kernel ...` |
| **Storage and networks** | `volume ...`, `network ...`, `snapshot ...` |
| **Security** | `jailer ...`, `security ...`, `cpu-template ...` |
| **Declarative** | `apply`, `diff`, `delete`, `get`, `compose`, `init` |
| **System** | `doctor`, `system` |

Use `koto <command> --help` for flags.

## Local OCI registry

The companion `koto-registry` (see [`../koto-registry/`](../koto-registry/) and [`docs/REGISTRY_DB_DESIGN.md`](docs/REGISTRY_DB_DESIGN.md)) is an OCI Distribution v2 server with a pluggable `engine.StorageEngine` interface over an embedded WAL/CAS engine.

## Configuration and exit codes

| Variable | Purpose |
| :-- | :-- |
| `KOTO_HOME` | Root state directory (default `/var/lib/koto`) |
| `KOTO_KERNEL` | Default `vmlinux` kernel binary path |
| `KOTO_REGISTRY` | Default OCI registry host |
| `KOTO_TOKEN` | Registry bearer/basic token override |
| `KOTO_INSECURE_REGISTRY` | Set to `1` to allow plain-HTTP pulls and pushes |

| Code | Meaning |
| :-: | :-- |
| `0` | OK |
| `1` | Failed |
| `2` | Usage error / unimplemented |
| `3` | Not found |
| `4` | Host problem |
| `5` | Build failed |

## Development

```bash
go vet ./...
go test ./...            # host-network e2e auto-skips without CAP_NET_ADMIN
bash scripts/v1-smoke.sh bin/koto
# On a KVM host with Firecracker 1.19:
KOTO_E2E_HOST=1 go test -run 'TestEndToEndWorkflow|TestLocalhostIsolation' -v ./...
```

## Contributing

Issues and pull requests are welcome. Please run the tests above and `koto doctor` before opening a PR, and describe any change to the `koto.yml` schema in the PR text.

## License

See [`LICENSE`](LICENSE).
