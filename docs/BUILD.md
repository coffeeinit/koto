# Image build & rootfs formats

## Formats: squashfs (default) vs ext4

`koto pull|build|convert` accept `--format ext4|squashfs` (aliases
`--ext4`, `--squashfs`; `--fs`/`--rootfs-format` also work). Default is
**squashfs**, and the result line always says so, in human and `--json`
output (`format`, `read_only`, `writable_paths`, `warning` fields).

| | squashfs | ext4 |
|---|---|---|
| Image | read-only, compressed, one shared file, deduped | writable, larger, per-VM copy-on-write clone |
| Writable paths | `/tmp` (256MiB tmpfs), `/run` (64MiB), `/var/log` (64MiB), `/var/tmp` (128MiB), `/var/cache` (128MiB, image dir skeletons preserved under tmpfs), plus overlay upper layer over the whole root | whole root filesystem |
| Persistence | tmpfs/overlay writes lost on VM removal unless `--writable-overlay VOLUME` (ext4 volume holds overlay upper/work) | writes persist in VM rootfs |
| Use when | normal services, immutable deploys, many VMs per image | app must write anywhere persistently, package installs at runtime |

Override tmpfs sizes/paths per VM with `--tmpfs PATH:size=…,mode=…`
(firecracker.yml `tmpfs:` too); user mounts win over the defaults. If the
guest kernel lacks overlayfs, init falls back to the tmpfs paths and
logs it instead of failing the boot; a requested persistent overlay
that cannot mount is fatal (no silent data loss).

Conversion preserves OCI whiteouts (incl. opaque), hardlinks,
symlinks, modes incl. setuid/setgid/sticky, ownership (when run as
root), `SCHILY.xattr.*` xattrs, sparse files (stay sparse), and
device/fifo nodes (skipped with a warning when unprivileged; guest
devtmpfs provides `/dev`). Unknown tar entry types fail with an
actionable error instead of being silently dropped. Squashfs packing
uses `-mkfs-time 0` for reproducible image timestamps.

## Builders: firecracker-build.yml native + own packer only

**No Railpack, no BuildKit, no Dockerfile builds, no external builder
binaries.** Detection (local dir or cloned GitHub repo):

1. **firecracker-build.yml** — native, deterministic recipe.
2. **packer** (`internal/packer`, see `docs/PACKER.md`) — only three
   no-compile providers: **JS/React** (`package.json`, npm/pnpm/yarn/bun
   by lockfile), **PHP** (`composer.json`), **Python**
   (`requirements.txt`/`pyproject.toml`).
3. Dockerfile-only / other stacks → clear error suggesting firecracker-build.yml.

Force with `--builder auto|koto|packer`; `--plan packer-plan.json`
accepts plan JSON. Install/build exec steps run inside a builder
rootfs (provider base image auto-pulled by koto itself on first use,
e.g. `node:22-alpine`, cached after; or `KOTO_BUILDER_ROOTFS` dir).
On KVM hosts they run in a **throwaway builder microVM** booted by
koto (NAT egress, localhost isolated, no published ports); without
KVM — or with `KOTO_BUILDER_VM=0` — they fall back to a labelled root
chroot on the host kernel (trusted code only, progress line says so).
`KOTO_BUILDER_VM=1` requires the microVM. A builder-VM failure never
silently downgrades to chroot. `firecracker-build.yml` run/packages steps still
use the chroot. Resulting rootfs is packed
**directly** to ext4/squashfs, no OCI round-trip.

## How Fly.io / AWS do rootfs (verified notes)

- AWS Firecracker itself is format-agnostic: you supply a kernel and
  a rootfs drive (quickstart uses ext4, `is_read_only` configurable)
  over the unix-socket API; snapshots capture memory+device state.
  Koto's squashfs+overlay is a layer above that API, not an AWS
  requirement. https://sandboxdeployment.com/guides/microvm
- Fly.io Machines are Firecracker microVMs; reported guest layout
  uses a squashfs lower with an ext4 writable upper/overlay and
  checkpoints of the writable layer — the same shape as koto's
  squashfs + `--writable-overlay`, except Fly persists the upper by
  default and koto defaults to ephemeral tmpfs upper.
  https://texts-pt5.sprites.app/agents/XF7bhaAvGB6Z2QqpnUYVhqsQDLIl_HNN4ExWgJuxXwk/page/GeH8Z2aRU2o
- Networking: Firecracker provides virtio-net/TAP only; filtering
  and NAT are host responsibilities (koto: TAP+bridge+NAT+nftables,
  localhost isolation by default). Same split as AWS's design.

## Build sources

Local directory (context = firecracker-build.yml directory):

    koto build -f ./firecracker-build.yml [-t NAME:TAG] [--format ext4|squashfs] [--json]
    koto run -f ./firecracker.yml IMAGE

`copy:`/`files:` entries resolve inside the context; paths escaping
it are rejected. `.kotoignore` in the context root excludes paths
(glob per line, `#` comments, trailing `/` = directory); `.git` is
always excluded.

GitHub / git URL (shallow clone, clone removed after build,
credentials in URLs are redacted from logs/errors and never stored).
Repos without firecracker-build.yml build via packer auto-detect (JS/PHP/Python):

    koto build github.com/owner/repo[@ref][#subdir] [--json]
    koto build https://github.com/owner/repo.git#branch:subdir
    koto build --builder packer github.com/owner/repo
    koto convert github.com/owner/repo@ref

This is the entry point koto-central calls: backend runs the build
on the host and streams `--json` NDJSON progress to the UI.

## Direct rootfs export + why no embedded BuildKit/Railpack

Packer output is a rootfs directory packed directly with
`mkfs.ext4`/`mksquashfs` — no OCI image round-trip. Go packages for
Railpack/BuildKit exist (`railwayapp/railpack/core/plan`,
`moby/buildkit/client+llb`) but are **not used**: decision is own
packer only. Main `koto` stays ~10.4MB stripped, zero external deps
(no go.sum); importing buildkit client alone pulls 150+ transitive
modules (measured: `go mod tidy` did not finish in 100s) and still
needs a daemon. `internal/packer` is the reusable zero-dep package.

## From scratch (empty rootfs)

`from: scratch` starts from an empty rootfs — no base image pull.
Copy a static binary (Go/Rust/Zig `CGO_ENABLED=0` style) and set
`cmd: ["/app"]`; koto adds guest dirs (`/proc /sys /dev /tmp /run
/etc`) and `/koto-init` (PID 1) at pack time. Example:
`examples/scratch-static/firecracker-build.yml`. Scratch OCI images pulled from a
registry (only `/app`, no `bin/`/`usr/`) are accepted the same way.

## Sharing images: koto-native vs standard OCI

- `koto push REGISTRY/REPO:TAG` — koto-native OCI (image.json +
  rootfs.squashfs/ext4 layer); another koto pulls the exact microVM
  rootfs back. Default registry `localhost:5000` (koto-registry).
- `koto push --oci ghcr.io/OWNER/IMAGE:TAG` — standard OCI image
  (rootfs files layer + OCI config, `/koto-init` removed): Docker,
  GHCR and any OCI client can pull/run it; `koto pull` of the same
  ref repacks it as a microVM rootfs. GitHub-built images (packer /
  firecracker-build.yml) push the same way after `koto build github.com/owner/repo`.
- `koto save IMAGE -o f.tar` (koto tar) / `--format oci` (OCI layout
  tar); `koto load f.tar` auto-detects koto / OCI / Docker save.
- `koto manifest inspect REF`, `koto manifest create REF MANIFEST...`
  for multi-arch indexes. `search|history|commit|export|import` are
  top-level Docker-style aliases.

## Image-level isolation (baked at build time)

The `networking:` block and isolation defaults are baked into the image
itself, not just the VM: `image.json` carries `Config.Policy`
(default deny, allow_out, allow_in, jailer, seccomp, user, rootfs
format, exposed ports), mirrored to OCI label `org.koto.networking.mode`
so policy survives push/pull/save/load, and covered by
`PolicyDigest` (sha256 of rootfs digest + canonical config/policy).
Editing `image.json` to widen policy fails load with a digest
mismatch. Build output prints `networking: <mode>` and `isolation:`
lines; `koto images` shows a NETWORKING column; `koto image inspect`
shows the full policy.

Run-time inherits the baked networking with no flags. Networking
is immutable at runtime: flags, run `-f firecracker.yml`, compose, apply
and node-agent cannot change mode or lists (widen, narrow, or mode
change all error). User flow: edit the site/IP list under
`networking:` in firecracker-build.yml -> `koto build -t name:tag .` -> new image
PolicyDigest -> run anywhere, host enforces. Published ports need
baked `allow_in`/`expose:`.
Pulled foreign OCI images with no baked policy default to deny both
ways; distroless/scratch builds bake deny-default even without a
`networking:` block. Example: `examples/ai-agent/firecracker-build.yml`.

## Networking is mandatory — no baked allow = no access

| `networking.mode` | Meaning |
|---|---|
| `deny` (default, also when `networking:` omitted) | No in/out at all, baked into image. apt/apk/pip/npm/DNS fail. |
| `allowlist` | Only `allow_out`/`allow_in` entries (domain, `*.wildcard`, URL→host:port, IP/CIDR). Everything else deny. Requires at least one entry. |
| `allow-all` | Explicit user decision: all outbound open inbound deny unless baked `allow_in`/`expose:`, metadata/LAN/loopback still blocked. Baked OPEN, warned. |

User flow (one simple way): edit the site/IP list under
`networking:` in firecracker-build.yml -> `koto build -t name:tag .` -> new image
with new PolicyDigest -> run anywhere, host enforces. Networking is
immutable at runtime: run/compose/apply/node-agent cannot change
mode or lists (widen, narrow, or mode change all error with rebuild
guidance); published ports need baked `allow_in`/`expose:`.

No `networking:` block means mode deny: deny all in + out, baked into the image.
Even `apt update` / `apk update` / `pip` / `npm` / DNS inside the VM
fail until you bake `allow_out` for that repo (apk
`dl-cdn.alpinelinux.org:443`; apt `deb.debian.org:80/443` +
`security.debian.org`; pip `pypi.org` + `files.pythonhosted.org`;
npm `registry.npmjs.org`; crates `index.crates.io` +
`static.crates.io`). Prefer `packages:` at build time and a deny
runtime image. Example: `examples/package-update/`.

Build-time honesty: `packages:`/`run:` steps execute in a host
chroot with host network + host DNS — NOT firewalled. Build output
warns. Trusted recipes only; baked policy governs the running VM.

`networking: {mode: allow-all}` explicitly opens all outbound — your decision, your
responsibility (dev/unknown endpoints). Still blocked: loopback,
host-local, metadata, LAN unless allowlisted. Inbound stays deny.
Baked `allow-all OPEN`, warned at build and in security check.
Example: `examples/dev-open-egress/`. Full model: `docs/SECURITY.md`.
