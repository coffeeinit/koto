# `koto` — Docker-Style CLI & MicroVM Engine for Firecracker `v1.19.0-dev`

**Version:** `v1.0.0` (CLI v1 GA) · **One static Go binary** (`koto` on host + `/koto-init` as guest PID 1) · **Pure Firecracker Unix sockets** · **Zero Dockerfiles / Zero External Daemons**

`koto` brings the familiar `koto pull / build / run / ps / exec / logs / cp / volume / network / snapshot / apply` workflow to hardware-isolated **Firecracker `v1.19.0-dev` microVMs**, using **YAML-only `koto.yml`** recipes/manifests and Koto's pure-Go OCI Distribution v2 client.

---

## Table of Contents

1. [Two-Step Workflow: Image Build vs. MicroVM Run](#1-two-step-workflow-image-build-vs-microvm-run)
2. [How Koto Talks to Firecracker (`api.sock` & `vsock.sock`)](#2-how-koto-talks-to-firecracker-apisock--vsocksock)
3. [Quickstart](#3-quickstart)
4. [Simple vs. Full `koto.yml` (`squashfs` / `ext4`, Defaults & `cpu_templates`)](#4-simple-vs-full-kotoyml-squashfs--ext4-defaults--cpu_templates)
5. [Security, Jailer, Seccomp & Localhost-Isolated Networking](#5-security-jailer-seccomp--localhost-isolated-networking)
6. [Storage: Volumes (`ext4` / `squashfs` / `raw`) & `tmpfs`](#6-storage-volumes-ext4--squashfs--raw--tmpfs)
7. [Docker-Style CLI Reference (`v1.0.0`)](#7-docker-style-cli-reference-v100)
8. [Local OCI Registry (`koto-registry`) & Verification](#8-local-oci-registry-koto-registry--verification)

---

## 1. Two-Step Workflow: Image Build vs. MicroVM Run

Koto cleanly separates building microVM images from running microVMs:

1. **Image Build (`koto build` / `koto image build`) — Image Only**
   - Reads **strictly `koto.yml`** (never `Dockerfile` and never shells out to Docker).
   - Executes recipe steps (`from`, `packages`, `copy`, `symlinks`, `run`, `steps`), installs `/koto-init` (preserving `/init`), pairs the `vmlinux` kernel, and packs **`rootfs.squashfs`** (default, with `zstd|gzip|xz|lz4`) or **`rootfs.ext4`** (`format: ext4`, `size: 512M`).

2. **MicroVM Run (`koto run` / `koto create` / `koto vm run`) — File OR CLI Parameters**
   - Checks local image cache first; if missing, automatically builds from `koto.yml` (if present) or pulls via Koto's pure-Go OCI v2 client.
   - **File mode (`koto run -f koto.yml`):** Inherits unset VM, CPU template, network, volume, tmpfs, jailer, and seccomp fields directly from `koto.yml` (`CLI flags always override`).
   - **CLI parameter mode (`koto run --cpus 2 ... IMAGE`):** Configures everything on the command line without needing any `koto.yml`.

---

## 2. How Koto Talks to Firecracker (`api.sock` & `vsock.sock`)

```text
  Host CLI (`koto` / jailed chroot symlinked transparently)
     ├── HTTP-over-Unix Socket ──▶ <KOTO_HOME>/vms/<name>/api.sock
     │     • PUT /machine-config, /cpu-config, /boot-source
     │     • PUT/PATCH/DELETE /drives/{id}, /pmem/{id}, /network-interfaces/{id}
     │     • PUT/DELETE /device-passthrough/{id}, /enclave, /hotplug/memory
     │     • PUT/PATCH/POST /balloon, /balloon/hinting/*, /mmds/*, /vsock
     │     • PUT /actions (InstanceStart, SendCtrlAltDel, FlushMetrics), /snapshot/*
     │
     └── virtio-vsock over Unix Socket ──▶ <KOTO_HOME>/vms/<name>/vsock.sock (CID 3:5000)
           • Powers koto exec, koto cp, koto stats, koto top, koto health, /koto-init PID 1
```

---

## 3. Quickstart

```bash
# 1. Build both host CLI (v1.0.0) and static guest init binary
cd koto-src && make koto-full
sudo install -m 0755 bin/koto /usr/local/bin/koto

# 2. Check KVM, Firecracker, jailer, vmlinux kernel, and squashfs/ext4 tools
koto doctor

# 3. Install a vmlinux kernel
koto kernel install fc-6.1 --file /path/to/vmlinux-6.1 --version 6.1 --default

# 4. Scaffold either a Simple Docker-like koto.yml or Full koto: 1 manifest
koto init --simple   # or: koto init --full

# 5. Build an image strictly from koto.yml, then run an isolated microVM
koto build -f koto.yml -t py-sandbox:latest .
koto run -d --name py-test -f koto.yml py-sandbox:latest
koto exec py-test python3 --version
```

---

## 4. Simple vs. Full `koto.yml` (`squashfs` / `ext4`, Defaults & `cpu_templates`)

### Simple Docker-Like Mode (single image + optional VM runtime)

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

### Full Scratch / Multi-Service Mode (`koto: 1`)

Supports `defaults:`, custom `cpu_templates:` (`/cpu-config`), `networks:`, `volumes:`, `kernels:`, `images:`, and dependency-ordered `services:` (`depends_on`).

- **Built-in CPU templates:** `None`, `C3`, `T2`, `T2S`, `T2CL`, `T2A`, `V1N1` (`koto cpu-template list` / `show`).
- **Custom CPU config (`/cpu-config`):** Generate a starter file with `koto cpu-template init -o cpu-config.json`, inspect/validate with `koto cpu-template validate cpu-config.json`, and pass `--cpu-config cpu-config.json` (or declare under `cpu_templates:` in `koto.yml`).

---

## 5. Security, Jailer, Seccomp & Localhost-Isolated Networking

- **Jailer Isolation:** `--jailer` (or `jailer: true`) stages kernel, rootfs, config drive, volumes, and seccomp filters into `<KOTO_HOME>/jailer/firecracker/<vm>/root` and launches Firecracker's `jailer` binary with chroot, UID/GID drop, new PID namespace, resource limits, and cgroups v2 (`koto jailer status|verify|config|cgroups|limits|netns|inspect`).
- **Seccomp Profiles:** Defaults to `advanced` (Firecracker strict level 2 `KillProcess`); supports `basic`, `off`, or custom `.json`/`.bpf` filters (`koto security profile list|show|export|validate`).
- **Localhost-Isolated Networking & Zero Default Port Forwarding:**
  - Host `127.0.0.0/8` and host-local sockets (`fib daddr type local`) are **blocked from guests by default** (`--allow-localhost` to opt out). Global `route_localnet` is never enabled.
  - **No host ports are exposed unless explicitly requested** via `-p [HOST_IP:]HOST:GUEST[/tcp|udp]`.
  - Granular policy per network or VM: `--driver nat|isolated|bridged`, `--outbound nat|none|restricted`, `--outbound-allow CIDR[:PORT]`, `--outbound-deny CIDR[:PORT]`, `--inbound deny|allow`, `--inbound-allow CIDR[:PORT]`, `--dns IP`.
  - Run `koto security check` to audit host permissions, localhost isolation, seccomp, and any exposed ports.

---

## 6. Storage: Volumes (`ext4` / `squashfs` / `raw`) & `tmpfs`

- **Volumes:** `koto volume create --size 2G --format ext4|squashfs|raw --seed ./seed --label DATA [--read-only] myvol`
  - Supports writable `ext4` (single-writer, online check/resize/backup/snapshot), read-only compressed `squashfs` bundle volumes, and `raw` block devices.
- **`tmpfs`:** Ephemeral guest RAM mounts via `--tmpfs /cache:size=64M,mode=0755` or `tmpfs:` in `koto.yml`.

---

## 7. Docker-Style CLI Reference (`v1.0.0`)

- **VM Lifecycle:** `run`, `create`, `ps`, `start`, `stop`, `restart`, `pause`, `unpause`, `kill`, `wait`, `rm`, `rename`, `exec`, `cp`, `attach`, `logs`, `stats`, `top`, `inspect`, `update`, `events`, `console`
- **Firecracker Controls (`koto vm ...`):** `instance-info`, `machine-config`, `cpu-config`, `boot-source`, `drive`, `pmem`, `device-passthrough`, `network-interface`, `vsock`, `balloon`, `hotplug-memory`, `entropy`, `serial`, `mmds`, `enclave`, `export`, `import`, `api`
- **Images & Registries:** `build`, `image ...`, `convert`, `pull`, `push`, `tag`, `rmi`, `save`, `load`, `registry ...`, `kernel ...`
- **Storage, Networks, Security & Declarative:** `volume ...`, `network ...`, `snapshot ...`, `jailer ...`, `security ...`, `cpu-template ...`, `apply`, `diff`, `delete`, `get`, `compose`, `init`, `doctor`, `system`

---

## 8. Local OCI Registry (`koto-registry`) & Verification

See `../koto-registry/` and `docs/REGISTRY_DB_DESIGN.md` for the companion OCI Distribution v2 server implementing a pluggable `engine.StorageEngine` interface over an embedded WAL/CAS engine.

| Variable | Purpose |
| :--- | :--- |
| `KOTO_HOME` | Root state directory (default `~/.koto`) |
| `KOTO_KERNEL` | Default `vmlinux` kernel binary path |
| `KOTO_REGISTRY` | Default OCI registry host |
| `KOTO_TOKEN` | Registry bearer/basic token override |
| `KOTO_INSECURE_REGISTRY` | Set to `1` to allow plain HTTP OCI pulls/pushes |

**Exit Codes:** `0` OK · `1` failed · `2` usage / unimplemented · `3` not found · `4` host problem · `5` build failed.

```bash
cd koto-src && go test -v ./...
cd koto-registry && go test -v ./...
```