# Installing and running koto

koto is a Docker-style CLI for Firecracker microVMs. This page describes
how it is actually built, installed and run, from the code in this repo
(`Makefile`, `.github/workflows/release.yml`, `internal/state/paths.go`,
`internal/host/doctor.go`). Target runtime: **Firecracker v1.19.0 stable**.

## Requirements (host)

- Linux x86_64 or aarch64 with KVM: `/dev/kvm` readable/writable
  (bare metal, or a VM with nested virtualisation).
- `firecracker` **v1.19.0** and its `jailer` binary on `PATH`
  (koto finds them with `exec.LookPath`; `/usr/local/bin` is typical).
- A guest `vmlinux` kernel (e.g. Firecracker's 6.1/6.18 CI kernels).
- Host tools checked by `koto doctor`: `ip`, `nft` (iproute2/nftables),
  `mkfs.ext4` (e2fsprogs), `mksquashfs`/`unsquashfs` (squashfs-tools).
- Root/sudo for TAP/bridge/NAT/firewall and jailer operations
  (koto re-runs itself under sudo where needed, preserving
  `KOTO_HOME,KOTO_KERNEL`).
- To build from source: Go as declared in `go.mod` (currently 1.25).

Run `koto doctor` after installing; it exits 4 and lists what is missing.

## Install

### One script (recommended)

```bash
git clone https://github.com/coffeeinit/koto.git && cd koto
sudo ./install.sh            # checks KVM/tools, asks before apt/dnf/pacman installs
sudo ./install.sh --yes      # unattended
./install.sh --dry-run       # print every action, change nothing
sudo ./install.sh --uninstall          # remove binaries, keep /var/lib/koto
sudo ./install.sh --uninstall --purge  # also delete state
```

`install.sh` is idempotent: checks OS/arch, `/dev/kvm` + vmx/svm flags,
required tools (`ip nft mkfs.ext4 mksquashfs git curl`, installs missing
via apt/dnf/pacman after confirmation), downloads **Firecracker+jailer
v1.19.0** from the official GitHub release and verifies the pinned
sha256, installs koto to `/usr/local/bin`, creates `/var/lib/koto`
(0700 layout), downloads the official AWS Firecracker CI **vmlinux
6.1.155** (pinned sha256 per arch, one shared file in
`/var/lib/koto/kernels/`, registered as default kernel), then runs
`koto doctor`. A hash mismatch aborts before installing anything from
that download. The same vmlinux is shared by every VM — it is a common
guest kernel, not per-image; images differ in rootfs, not kernel.

### From a release tarball

Release workflow (`.github/workflows/release.yml`, on `v*` tags) builds
static `koto` + `koto` for linux/amd64 and linux/arm64 and publishes
`koto-<tag>-linux-<arch>.tar.gz` plus `SHA256SUMS`:

```bash
tar -xzf koto-vX.Y.Z-linux-amd64.tar.gz
# Atomic replace (temp + rename) — plain cp/install onto a running
# koto binary fails with "Text file busy" while supervisors execute it.
sudo install -m 0755 koto /usr/local/bin/.koto.tmp && sudo mv -f /usr/local/bin/.koto.tmp /usr/local/bin/koto
sudo install -m 0755 koto /usr/local/bin/.koto.tmp && sudo mv -f /usr/local/bin/.koto.tmp /usr/local/bin/sbin/init
koto doctor
```

### From source

```bash
git clone https://github.com/coffeeinit/koto.git
cd koto
make koto-full        # bin/koto (host CLI) + bin/sbin/init (guest PID 1)
sudo make install     # installs both to $(PREFIX), default /usr/local/bin
koto doctor
```

Makefile targets as they really are: `koto`, `koto`, `koto-full`,
`build-all` (cross-compile amd64+arm64 into `dist/` with SHA256SUMS),
`vet`, `test`, `test-race`, `install`, `clean`. Both binaries are static
(`CGO_ENABLED=0`); the host CLI can also act as `/sbin/init` inside a
guest, the standalone `koto` is the slim guest PID 1.

Once you have a `koto` binary, it can install itself:

```bash
sudo ./koto install            # -> /usr/local/bin/koto (+ sibling koto),
                               #    creates state dirs, then runs doctor checks
sudo koto uninstall            # removes the binaries, preserves state
sudo koto uninstall --purge    # also deletes $KOTO_HOME
koto upgrade --check           # running/installed versions
sudo koto upgrade --from ./koto  # install a newer local binary (version-checked)
```

`--prefix DIR` changes the install directory (default `/usr/local/bin`);
`koto install --skip-doctor` skips the host checks. Beta limits, by
design: `koto install` itself does not download Firecracker/kernel — `install.sh` does that, and plain `koto upgrade` exits 2 —
there is no signed release channel configured yet
(design stub: docs/SIGNED-UPGRADE.md), so koto will not
fetch binaries; download a release tarball and use `--from`.

## First run

```bash
koto kernel install fc-6.1 --file /path/to/vmlinux-6.1 --version 6.1 --default
koto init --simple                 # writes a starter firecracker.yml
koto build -f firecracker.yml -t py-sandbox:latest .
koto run -d --name py-test -f firecracker.yml py-sandbox:latest
koto ps  # guest IP; ssh yourself if image runs sshd: ssh root@<vm-ip>
koto logs py-test
koto stop py-test && koto rm py-test
```

## Where things live

| What | Where |
|---|---|
| Binaries | `$(PREFIX)` default `/usr/local/bin/koto`, `/usr/local/bin/sbin/init` |
| State root | `$KOTO_HOME`, default **`/var/lib/koto`** (mode 0700) |
| State subdirs | `images/ vms/ volumes/ networks/ network-groups/ kernels/ profiles/ tmp/`, plus `events.log` |
| Per-VM runtime | `$KOTO_HOME/vms/<name>/api.sock` (Firecracker API), `vsock.sock` (guest /sbin/init, CID 3), `metrics.json` (Firecracker metrics file, one JSON record per flush; rotated to `metrics.json.1` past 16MiB) |
| Guest | `/sbin/init` as PID 1 inside the microVM rootfs |

Environment: `KOTO_HOME` (state root), `KOTO_KERNEL` (default vmlinux,
wins over config/installed default). Images pull from public
registries (`koto pull [docker.io/|ghcr.io/]REPO[:TAG]`), are built
(`koto build -f firecracker.yml`), or imported locally.
Koto has no registry of its own: no push/login/search.

## How it runs (no daemon)

There is no koto daemon and no Docker daemon. Each `koto` invocation
talks directly to each VM's Firecracker API over its Unix socket
(`api.sock`: machine-config, boot-source, drives, network-interfaces,
vsock, balloon, mmds, snapshot, actions) and to the guest /sbin/init
(`/sbin/init`, PID 1) over virtio-vsock (`vsock.sock`, CID 3) for
`exec`, `cp`, `stats`, `top`, `health`. Host networking (TAP, bridge,
IPAM, NAT, nftables firewall, port publishing) and storage (ext4/
squashfs/raw volumes) are managed by the CLI on the host. New VMs run Firecracker through the jailer by default when a usable
`jailer` binary is present: chroot with UID/GID drop, PID namespace,
cgroups v2 and seccomp (default `advanced`). When the binary is
missing/unusable, creation warns and falls back to unjailed
Firecracker (`koto doctor` reports the same warning); pass
`--no-jailer` (or `jailer: false` in firecracker.yml) to opt out per VM.
Existing VMs keep the jailer setting stored on their record.

Secure defaults: guests cannot reach host localhost, and **no host
ports are published unless you pass `-p HOST:GUEST`**.

## How it is like Docker — and how it is not

| Docker | koto | Notes |
|---|---|---|
| `docker run/ps/exec/logs/cp/stats/top/inspect` | `koto run/ps/exec/logs/cp/stats/top/inspect` | Same shapes; `run` never auto-builds or auto-pulls; image must be local (`koto build` / `koto pull docker.io/...`), or pass explicit `--build` / `--pull missing` |
| `docker build -t img .` (Dockerfile) | `koto build -f firecracker.yml -t img .` | **YAML-only recipes, no Dockerfile**; packs squashfs/ext4 rootfs + kernel + `/sbin/init` |
| `docker images/tag/rmi/save/load/pull` | `koto images/tag/rmi/save/load/import/pull` | Pull from public registries; no koto registry (no push/login), no daemon |
| `docker volume/network` | `koto volume/network` | Volumes are ext4/squashfs/raw block files; networks are TAP/bridge/NAT/firewall |
| `docker compose up/down/ps/logs/exec` | `koto compose up/down/ps/logs/exec`, `koto up/down` | Alias layer over declarative `firecracker.yml` (`koto: 1` multi-service) |
| `docker start/stop/kill/pause/rm/rename/wait/update` | same names in koto | stop = graceful signal, kill = stop Firecracker process, rm never deletes persistent volumes by default |
| Container = shared host kernel | microVM = **own guest kernel + KVM boundary** | Stronger isolation, slower start, needs `/dev/kvm` + vmlinux |
| dockerd daemon | **no daemon** | CLI ↔ per-VM Unix sockets |
| `docker system prune/df`, `docker info/version` | `koto system prune/df`, `koto info/version/doctor` | `doctor` is koto-specific host checking |

Canonical grammar is `koto <noun> <verb>` (`koto vm ls`,
`koto image import`); Docker-style shortcuts (`koto ps`)
are aliases to the canonical commands, never a second implementation.

### Missing vs Docker / v1 spec

- `koto debug` works (toolbox shell via guest /sbin/init). `koto install|uninstall`
  work locally (see above); remote `koto upgrade` is deferred until a
  signed release channel exists (`--from`/`--check` work).
- `koto snapshot-editor`: passthrough to Firecracker companion tool;
  exit 4 with install hint when the binary is absent.
- `koto vm vsock listen`: not possible via Firecracker host UDS protocol
  (host-to-guest only); exit 2 with explanation.
- Placement flags `--spread/--require`: v2 cluster, exit 2 in v1.
- No Docker equivalents by design: no Dockerfile, no daemon, no
  Swarm/Kubernetes orchestration in v1 (that is the separate v2 spec:
  cluster/node/scheduler/vmgroup/deployment — not in this release).
- Full per-command status (implemented/partial/stub/missing) is tracked
  against `docs/koto-cli-docker-v1-release.md`; a command counts as
  implemented only when its tests pass (spec Appendix D).

## Help text

All `--help`/`help` text lives in **one file**:
`internal/cli/help_text.go` (root help, per-command help, and every
one-line usage string). Edit there only; a test enforces that no usage
literals are scattered in other files and that every top-level command
has a help entry.
