<div align="center">

<img width="1660" height="365" alt="koto-banner-dark" src="https://github.com/user-attachments/assets/bb1e6d07-3d16-4c94-ad36-365d6da8de40" />

<h1>koto</h1>

<p><b>A CLI for Firecracker microVMs, like the Docker CLI for containers.</b><br/>
Firecracker is the VMM; koto does not replace it. One static Go binary, no daemon.</p>

<p>
<a href="https://github.com/coffeeinit/koto/actions"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/coffeeinit/koto/ci.svg?variant=secondary&size=sm&theme=dark"><img alt="CI" src="https://shieldcn.dev/github/coffeeinit/koto/ci.svg?variant=secondary&size=sm&theme=light"></picture></a>
<a href="https://github.com/coffeeinit/koto/releases"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/coffeeinit/koto/release.svg?variant=secondary&size=sm&theme=dark"><img alt="Latest release" src="https://shieldcn.dev/github/coffeeinit/koto/release.svg?variant=secondary&size=sm&theme=light"></picture></a>
<a href="https://github.com/coffeeinit/koto/blob/main/LICENSE"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/coffeeinit/koto/license.svg?variant=secondary&size=sm&theme=dark"><img alt="License" src="https://shieldcn.dev/github/coffeeinit/koto/license.svg?variant=secondary&size=sm&theme=light"></picture></a>
<a href="https://github.com/coffeeinit/koto/stargazers"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/coffeeinit/koto/stars.svg?variant=secondary&size=sm&theme=dark"><img alt="Stars" src="https://shieldcn.dev/github/coffeeinit/koto/stars.svg?variant=secondary&size=sm&theme=light"></picture></a>
<a href="https://github.com/coffeeinit/koto/commits"><picture><source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/coffeeinit/koto/last-commit.svg?variant=secondary&size=sm&theme=dark"><img alt="Last commit" src="https://shieldcn.dev/github/coffeeinit/koto/last-commit.svg?variant=secondary&size=sm&theme=light"></picture></a>
</p>

</div>

---

**koto is a CLI for Firecracker microVMs, like Docker CLI for
containers. Firecracker is the VMM; koto does not replace it.** Koto
calls the Firecracker API directly (`api.sock` + jailer), manages
images/rootfs/network setup on the host, and gives you the workflow
you already know (`build`, `import`, `run`, `ps`, `logs`,
`port`, `volume`, `network`, `snapshot`, `compose`, `apply`) for
**Firecracker `v1.19.0` microVMs**. The one thing koto adds:
**networking mode allowlist** in `firecracker.yml`, baked into the image,
immutable at runtime, enforced by host networking. Nothing else is
invented. Scheduler/central is future/optional, not core CLI.
No `exec`/`cp`: bare VM, SSH/SCP yourself (`ssh root@<vm-ip>`, default user root, change in image/sshd); `stats`/`top`/`health`/`debug` host-side; `agent` clear-errors, use SSH or `koto console attach`/`koto logs`.

| | |
| :-- | :-- |
| **CLI version** | `v1.0.0-beta.3` — single-host beta, not GA — one firecracker.yml: official FullVmConfiguration + build + networking.firewall; full Docker-v1 command surface, guest /sbin/init, no guest agent |
| **Firecracker** | `v1.19.0` stable; full Swagger coverage: 28 paths / 45 operations, each with a CLI command |
| **Footprint** | Slim static Go binary, zero external dependencies: `koto` on the host; guest runs its own `/sbin/init` |
| **Control plane** | No daemon. The CLI talks straight to each VM's Firecracker `api.sock` (Unix socket, never exposed remotely); no guest agent |
| **Recipes** | YAML only (one `firecracker.yml`: official FullVmConfiguration + `build:` + `networking.firewall:`), never a `Dockerfile` — or zero-config packer for JS/PHP/Python |
| **Images** | Pure-Go OCI Distribution v2 client; squashfs (default) or ext4 rootfs |
| **State** | `/var/lib/koto` (mode `0700`); one shared `vmlinux` per arch, deduped images |

## How it works

Docker-like cmd + `firecracker.yml` -> koto CLI translator -> Firecracker Unix socket API -> microVM. No daemon, no guest agent; guest entry SSH only. Koto adds only image build ext4/squashfs, networking.firewall host nft, host ID store.

## Why koto

**What koto is (and is not).** Not a new VMM, firewall or scheduler.
Firecracker provides the microVM, jailer, seccomp, vsock and
snapshots; host Linux provides TAP, bridge, nftables and DNS.
Firecracker itself does no traffic filtering and has no domain
allowlist. Koto's only addition is networking mode allowlist:
domain `allow_out`/`allow_in` in `firecracker.yml`, baked into the image,
translated by the CLI into host DNS-filter + per-VM nftables IP
rules, deny by default. Every VM-touching command maps to named
Firecracker API calls.

- **Real isolation.** Each microVM runs its own kernel under KVM, with seccomp (advanced) and the Firecracker jailer on by default for new VMs (when a usable `jailer` binary is present; warned fallback when it is not, `--no-jailer` opts out).
- **Familiar UX.** If you can use Docker, you can use `koto run`, `koto logs`, `koto compose -f firecracker.yml up` (one file, one VM).
- **Secure by default — networking is mandatory.** No baked allow = no access: even `apt`/`apk`/`pip`/`npm` updates fail until `allow_out` is baked into the image (policy travels with the image anywhere; host enforces, guest cannot bypass). Open outbound needs explicit `networking: {mode: allow-all}`, your decision and responsibility. Per-agent images in `examples/ai-agent/`. Guests cannot reach host localhost or cloud metadata, and no host ports are published unless you ask with `-p` (note: `-p 8080:80` binds all interfaces like Docker; use `-p 127.0.0.1:8080:80` for localhost-only).
- **Nothing to babysit.** No background daemon, no Dockerfiles, no BuildKit/Railpack — builds are native `firecracker.yml` or koto's own packer.
- **UI-ready.** JSON on the main read paths (`--json` / `-o json`, NDJSON import/build progress). Any central/UI layer is future/optional and drives this CLI; it is not core.

## Table of Contents

1. [Install](#install)
2. [Quickstart](#quickstart)
3. [Build: firecracker.yml, packer, GitHub](#build-firecracker-yml-packer-github)
4. [Images: squashfs vs ext4](#images-squashfs-vs-ext4)
5. [How it works](#how-it-works)
6. [Security and networking](#security-and-networking)
7. [Storage](#storage)
8. [CLI reference](#cli-reference)
9. [JSON / UI readiness and roadmap](#json--ui-readiness-and-roadmap)
10. [No registry — local import](#no-registry--local-import)
11. [Configuration and exit codes](#configuration-and-exit-codes)
12. [Development and testing](#development-and-testing)
13. [Contributing](#contributing)
14. [License](#license)

## Install

One command on a Linux host with KVM (`/dev/kvm`, x86_64 or aarch64):

```bash
git clone https://github.com/coffeeinit/koto.git
cd koto
sudo ./install.sh
```

`install.sh` is idempotent and checks the host first: CPU virtualisation flags, required tools (offers to install missing ones via apt/dnf/pacman), then installs checksum-verified **Firecracker + jailer v1.19.0**, `koto` + `koto` to `/usr/local/bin`, creates the `/var/lib/koto` state layout, downloads the pinned official AWS Firecracker CI **vmlinux 6.1.155** for your arch (sha256-verified, progress bar, resumable), registers it as the default kernel, and finishes with `koto doctor`. Options: `--yes`, `--dry-run`, `--uninstall [--purge]` (state is preserved unless `--purge`). Full guide: [docs/INSTALL.md](docs/INSTALL.md).

Already have Firecracker 1.19 and a kernel? Just build:

```bash
make koto-full            # slim static bin/koto
sudo ./install.sh         # atomic replace; safe while VMs run
# manual: sudo install -m 0755 bin/koto /usr/local/bin/.koto.tmp && sudo mv -f /usr/local/bin/.koto.tmp /usr/local/bin/koto
koto doctor               # KVM, versions, tools, state, disk
koto node detail          # this host: CPUs, memory, KVM, VM/image counts
```

## Quickstart

```bash
# No registry: build your own image, or import a local Docker/OCI archive
# (converted to a microVM rootfs; format is reported)
docker pull nginx:alpine && docker save nginx:alpine -o nginx.tar && koto import nginx.tar

# Run it as an isolated microVM, publishing a host port
koto run -d --name web -p 8080:80 nginx:alpine
curl http://127.0.0.1:8080/

# Use it like a container
koto ps
koto logs web
koto port web
koto inspect web

# Lifecycle
koto stop web && koto start web
koto snapshot create web --label before-upgrade
koto rm -f web
```

## Build: firecracker.yml, packer, GitHub

Three build sources, detected in this order. **No Railpack, no BuildKit, no Dockerfile builds** — `--builder railpack|buildkit|dockerfile` is an error, by design. Details: [docs/PACKER.md](docs/PACKER.md).

**1. `firecracker.yml`** — one file for build + run. Only extras are `build:` (ext4/squashfs image builder) and `networking.firewall:`; every other top key is official Firecracker FullVmConfiguration. Unknown/extra keys (`services`, `command`, `env`, `ports`, `volumes`, `cpus`, `memory`, `jailer`, …) are rejected:

```yaml
build:
  name: py-sandbox
  from: alpine:3.20
  format: squashfs
  packages: [python3, py3-pip]
machine-config: {vcpu_count: 2, mem_size_mib: 1024, smt: false}
boot-source:
  kernel_image_path: /var/koto/vmlinux
  boot_args: "console=ttyS0 root=/dev/vda ro init=/sbin/init"
drives:
  - {drive_id: rootfs, path_on_host: py-sandbox.squashfs, is_root_device: true, is_read_only: true}
network-interfaces:
  - {iface_id: eth0, host_dev_name: tap-py, guest_mac: "06:00:AC:10:00:02"}
networking:
  firewall: {mode: deny, allow_out: [], allow_in: []}
```

```bash
koto build -f firecracker.yml .
koto run -f firecracker.yml
```

**2. Packer** — koto's own zero-config builder (`internal/packer`, reusable pure-Go package) for repos without a `firecracker.yml`. Three no-compile providers today:

| Provider | Detected by | Builder base (local store) |
| :-- | :-- | :-- |
| JS / React | `package.json` (npm/pnpm/yarn/bun by lockfile) | `node:22-alpine` |
| PHP | `composer.json` (artisan / `php -S`) | `php:8.3-cli-alpine` |
| Python | `requirements.txt` / `pyproject.toml` | `python:3.12-alpine` |

```bash
cd my-react-app
koto build --builder packer -t my-app:latest .
koto run -d --name my-app -p 3000:3000 my-app:latest
```

Install/build steps run in a labelled builder-rootfs **chroot on the host kernel** (trusted code only; no guest agent, so builder-VM exec is removed - explicit `KOTO_BUILDER_VM=1` errors plainly, auto/`=0` uses chroot and the progress line says so). A builder base image is pulled from docker.io on first use if not in the local store, or provided via `KOTO_BUILDER_ROOTFS`. Output is packed directly to ext4/squashfs, no OCI round-trip. `--plan packer-plan.json` accepts a plan JSON for UI-driven builds. Other stacks get a clear error suggesting `firecracker.yml`.

**3. GitHub / git URL** — shallow-clones, detects `firecracker.yml` or packer app, removes the clone after:

```bash
koto build github.com/owner/repo[@ref][#subdir]
koto build --builder packer github.com/owner/repo#main:app
```

Local contexts honour `.kotoignore` (`.git` is always excluded) and `copy:` paths cannot escape the context.

## Images: squashfs vs ext4

`koto build|convert|import` accept `--format ext4|squashfs` (aliases `--ext4`, `--squashfs`). Default is **squashfs**, and the result always says so — human line plus `format`, `read_only`, `writable_paths`, `warning` fields in `--json` output.

| | squashfs (default) | ext4 |
| :-- | :-- | :-- |
| Image | Read-only, compressed, one shared deduped file | Writable root filesystem |
| Writable paths | `/tmp`, `/run`, `/var/log`, `/var/tmp`, `/var/cache` via tmpfs (image directory skeletons like `/var/log/nginx` are preserved) + overlay upper layer over the whole root | Everywhere; writes persist in the VM rootfs |
| Persistence | Lost on VM removal unless `--writable-overlay VOLUME` | Persistent |
| Use when | Normal services, immutable deploys, many VMs per image | App must write anywhere persistently |

**Dedup / single-file storage:** one shared `vmlinux` per arch for every VM (hardlinked into jailer chroots), identical rootfs content stored as one physical file across tags, and a content-addressed blob cache so shared OCI layers are stored once. `koto system df` reports shared bytes honestly.

## How it works

```mermaid
flowchart LR
    CLI["koto CLI (host)"] -- "HTTP over Unix socket" --> API["api.sock<br/>Firecracker API"]
    CLI -- "virtio-vsock (CID 3, port 5000)" --> VS["vsock.sock"]
    API --> FC["Firecracker microVM"]
    VS --> INIT["/sbin/init (guest PID 1)"]
    FC --- INIT
```

**`api.sock`** at `/var/lib/koto/vms/<name>/api.sock` carries the Firecracker API — config (`/machine-config`, `/cpu-config`, `/boot-source`), devices (`/drives`, `/pmem`, `/network-interfaces`, `/device-passthrough`, `/enclave`, `/hotplug/memory`), runtime (`/balloon`, `/mmds`, `/vsock`), actions and `/snapshot/*`. Every endpoint in the official Firecracker 1.19.0 Swagger (28 paths, 45 operations) has a typed client method, a CLI command, and a mock-`api.sock` test: docs/FIRECRACKER-API-COVERAGE.md.

**No guest agent/daemon.** Guest boots own `/sbin/init`; bare VM, user SSH/SCP themselves to guest sshd (examples/ssh-alpine, default user root), `stats`/`top` host Firecracker metrics+cgroup+TAP, `health` host TCP/HTTP probe, `debug` host logs+metrics bundle. `exec`/`cp`/`agent` clear-error.

## Security and networking

- **Jailer.** On by default for new VMs when a usable `jailer` binary is present: kernel/rootfs/volumes are staged into a chroot and Firecracker launches through `jailer` (UID/GID drop, PID namespace, resource limits, cgroups v2). If the binary is missing/unusable, creation warns and falls back to unjailed Firecracker (`koto doctor` warns too); `--no-jailer` (or `jailer: false` in firecracker.yml) opts out per VM, and an explicit `--jailer` fails instead of silently downgrading. Existing VMs keep the jailer setting stored on their record. Inspect with `koto jailer status|verify|config|cgroups|limits|netns`.
- **Seccomp.** Defaults to `advanced` (Firecracker strict level 2). Also `basic`, `off`, or custom filters; see `koto security profile list|show|export|validate`.
- **Localhost isolation.** Guests cannot reach host `127.0.0.0/8` or host-local sockets by default (opt out with `--allow-localhost`). No host ports are exposed unless you pass `-p [HOST_IP:]HOST:GUEST[/tcp|udp]`.
- **Networking: deny by default, both ways.** New VMs/networks get **no inbound and no outbound** automatically — nothing goes out, no updates, no DNS — until you list it. Open egress requires writing `networking: {mode: allow-all}` explicitly. Published ports (`-p`) remain explicit inbound allows; established/related return traffic is allowed. Guests can never reach host localhost, host-local addresses, or cloud metadata `169.254.169.254`; LAN/RFC1918 is denied unless allowlisted. Enforcement is host-side per-VM nftables (rebuilt on every VM start; siblings cannot rewrite each other's policy), so guest root cannot bypass it.
- **Networking in firecracker.yml** — one clear section, three modes:
| `networking.mode` | Meaning |
|---|---|
| `deny` (default, also when `networking:` omitted) | No in/out at all, baked into image. apt/apk/pip/npm/DNS fail. |
| `allowlist` | Only `allow_out`/`allow_in` entries (domain, `*.wildcard`, URL→host:port, IP/CIDR). Everything else deny. Requires at least one entry. |
| `allow-all` | Explicit user decision: all outbound open inbound deny unless baked `allow_in`/`expose:`, metadata/LAN/loopback still blocked. Baked OPEN, warned. |

User flow (one simple way): edit the site/IP list under
`networking:` in firecracker.yml -> `koto build -t name:tag .` -> new image
with new PolicyDigest -> run anywhere, host enforces. Networking is
baked in the image; the guest can never change it. The host
operator may mutate it live per VM (`koto network firewall
allow|mode|reset`, audited; reset restores the baked baseline).

  Allowlist example (domain, wildcard, URL, or CIDR; URL paths are not filtered — host:port only):

  ```yaml
  networking:
    firewall:
      mode: allowlist
      allow_out:
        - "api.openai.com:443/tcp"
        - "*.example.com:443/tcp"
        - "1.1.1.1/32:443/tcp"
      allow_in:
        - "10.0.0.0/8:8080/tcp"
  ```

  Domain entries are enforced by a host-side DNS filter: guest DNS is forced to the gateway resolver, which answers only allowlisted names and admits returned IPs into the VM's nft set with TTL. Direct DNS/DoH elsewhere is dropped. Limits: CDN IP sharing can admit other names on the same IP:port; audit log at `$KOTO_HOME/firewall/dns-audit.log`, denied packets logged to the host kernel log (`koto-fw-deny-*`). CLI parity: `--allow-out` / `--allow-in` / `--profile ai-agent` / `--ttl 30m`. Build/run output prints the firewall state explicitly.
- **Image-level isolation:** the `networking:` policy + jailer/seccomp/user/rootfs defaults are baked into the image at build time (`image.json` Policy, mirrored to `org.koto.networking.mode` OCI label, covered by a tamper-evident `PolicyDigest`). VMs inherit it with no flags; guest cannot change it, host operator may mutate live per VM (audited, reset restores baked). Imported foreign images with no baked policy default to deny both ways. `koto images` shows a NETWORKING column (`deny|allowlist|allow-all OPEN`); build/run output prints `networking: <mode>` + `isolation:` lines.
- **Distroless images:** `from: distroless/static` (also `base`, `cc`, `python3`, `nodejs22`, `java21`; `:debug` only when explicit) aliases to `gcr.io/distroless/*-debian12:nonroot` (name only — base must be in local store or local archive; koto never pulls it). No shell/apk — copy a prebuilt artifact; `packages:`/`run:` on distroless/scratch is a clear build error. Defaults: user `65532:65532`, squashfs read-only, label `org.koto.image-type=distroless`. See `examples/distroless-static/` and `examples/ai-agent/`. Full official example: `examples/full-firecracker/`.
- Audit anytime with `koto security check` and `koto doctor` (both report firewall posture; open NAT egress warns).

## Storage

```bash
koto volume create --size 2G --format ext4 myvol
koto run -d --name db -v myvol:/data postgres:alpine
```

Volumes survive VM removal unless explicitly deleted. For databases use the recommended squashfs image + ext4 volume at the data directory — Formats: `ext4` (writable, check/resize/backup/snapshot), `squashfs` (read-only bundles), `raw`. Ephemeral guest-RAM mounts via `--tmpfs /cache:size=64M,mode=0755` (guest init/fstab mounts them).

## CLI reference

| Area | Commands |
| :-- | :-- |
| **VM lifecycle** | `run`, `create`, `ps`, `start`, `stop`, `restart`, `pause`, `unpause`, `kill`, `wait`, `rm`, `rename`, `attach`, `logs`, `stats`, `top`, `inspect`, `port`, `events`, `console` |
| **Firecracker controls** (`koto vm ...`) | `machine-config`, `cpu-config`, `boot-source`, `drive`, `pmem`, `device-passthrough`, `network-interface`, `vsock`, `balloon`, `hotplug-memory`, `entropy`, `serial`, `mmds`, `enclave`, `metrics`, `api` |
| **Images** | `pull`, `build`, `convert`, `import`, `tag`, `rmi`, `save`, `load`, `image ...`, `os import|pull`, `kernel ...` |
| **Storage and networks** | `volume ...`, `network ...`, `snapshot ...`, `checkpoint ...` |
| **Security** | `jailer ...`, `security ...`, `cpu-template ...` |
| **Declarative** | `apply`, `diff`, `delete`, `get`, `compose`, `init` |
| **System** | `doctor`, `node detail`, `system info|df|prune`, `version` |

Use `koto help <command>` for flags. Help text lives in one central file and is test-enforced.

## JSON / UI readiness and roadmap

- `--json` / `-o json` / `--format json` on list/inspect/doctor/node/stats/metrics with numeric types (bytes, counts) — no string scraping.
- Import/build stream NDJSON progress with `--json`; `KOTO_JSON_ERRORS=1` gives structured errors; exit codes are stable (below).

**Roadmap:** v1 is single-host CLI (beta now). Next is the **koto-central** web UI (Docker-Desktop-like dashboard; its backend runs on the host and talks to the CLI/`api.sock`, the UI owns auth — the Firecracker API itself is never exposed). **v1.1** adds node/cluster registration, only after v1 is stable in real use. No cluster features are faked in v1: `koto node detail` reports `standalone`.

## Pull public images — no koto registry

koto has **no registry of its own**: no push/login/logout/search.
Pulling from public registries the user names works (anonymous by
default; private via `KOTO_PULL_TOKEN` or
`KOTO_PULL_USERNAME`/`KOTO_PULL_PASSWORD`):

```bash
koto pull alpine:3.20                          # docker.io default
koto pull docker.io/library/adminer:4
koto pull ghcr.io/owner/image:tag              # any OCI registry host
koto build -f firecracker.yml -t name:tag .   # from: bases pull on first build
docker build -t name:tag . && docker save name:tag -o image.tar && koto import image.tar
koto convert oci://ghcr.io/owner/image:tag -t name:tag
```

`KOTO_NO_PULL=1` disables pulling (offline/local-store only).

Share images as files: `koto save --format oci -o image.tar` (OCI
layout tar) or a koto tar; `koto load`/`koto import` auto-detects
koto / OCI / Docker save tars on the other host. Copy/tar rule,
real microVM: tar only carries whole offline image/disk files
host-side (`save`/`load`, `vm export`/`import` stopped VM rootfs+
overlay+volumes, `commit` stopped VM disk copy, snapshot
export/import vmstate+mem; Firecracker snapshot does not carry
disk). Koto never opens/edits guest files in place on host
(`volume cp`, image/volume mount/cat removed);
live guest copy is your own `scp ./file root@<vm-ip>:/path`. Build from empty
with `from: scratch` in firecracker.yml (copy a static binary,
`cmd: ["/app"]`) — no base image needed.

## Configuration and exit codes

| Variable | Purpose |
| :-- | :-- |
| `KOTO_HOME` | Root state directory (default `/var/lib/koto`) |
| `KOTO_KERNEL` | Default `vmlinux` kernel binary path |
| `KOTO_JSON_ERRORS` | Set to `1` for structured JSON errors |
| `KOTO_BUILDER_ROOTFS` | Override packer builder rootfs directory |
| `KOTO_BUILDER_VM` | Packer builder isolation: unset/`auto` = microVM on KVM hosts, labelled chroot fallback without KVM; `0` = opt out to chroot; `1` = require microVM |
| `KOTO_BUILDER_CPUS` / `KOTO_BUILDER_MEMORY_MIB` / `KOTO_BUILDER_TIMEOUT` | Builder VM size (default 2 / 2048) and step timeout (default `30m`, `0` disables) |
| `KOTO_NO_ELEVATE` | Set to `1` to skip sudo re-exec |
| `KOTO_SNAPSHOT_EDITOR` / `KOTO_INIT_BIN` / `KOTO_GIT_BIN` | Companion binary path overrides |
| `KOTO_FC_URL` / `KOTO_KERNEL_URL` / `KOTO_DOWNLOAD_CACHE` | install.sh download mirrors/cache |

| Code | Meaning |
| :-: | :-- |
| `0` | OK |
| `1` | Failed |
| `2` | Usage error / unimplemented |
| `3` | Not found |
| `4` | Host problem |
| `5` | Build failed |

## No guest/node agent

Koto ships no guest agent and no node agent: official Firecracker
only, guest `/sbin/init`. Bare VM: no `exec`/`cp`, SSH/SCP yourself
(`ssh root@<vm-ip>`, default user root, change in image/sshd);
`stats`/`top`/`health`/`debug` host-side; `exec`/`cp`/`agent`
clear-error; use SSH / `koto console attach` / `koto logs`.

## Development and testing

```bash
go vet ./...
go test ./...                    # unit + mock-api.sock tests
make size                        # slim binary sizes
```

On a KVM host, the full-system harness exercises the real workflow (build/import → run → logs → published port via `curl` → snapshot/restore → compose) with strict PASS/FAIL and a report file:

```bash
make koto-full && sudo ./install.sh
bash scripts/test-all.sh --full
```

CI runs the hosted test tier on pushes to `main`/`feat/**`/`fix/**` and PRs to `main`; KVM end-to-end tests are gated to self-hosted/manual runs. Re-importing an already-current local archive is cheap (unchanged layers come from the blob cache); after upgrading koto, re-import/rebuild so guests get the current `/sbin/init`.

## Contributing

Issues and pull requests are welcome. Please run the tests above and `koto doctor` before opening a PR, and describe any change to the `firecracker.yml` schema in the PR text.

## License

See [`LICENSE`](LICENSE).
