# Image build & rootfs formats

## Formats: squashfs (default) vs ext4

`koto pull|build|convert` accept `--format ext4|squashfs` (aliases
`--ext4`, `--squashfs`; `--fs`/`--rootfs-format` also work). Default is
**squashfs**, and the result line always says so, in human and `--json`
output (`format`, `read_only`, `writable_paths`, `warning` fields).

| | squashfs | ext4 |
|---|---|---|
| Image | read-only, compressed, one shared file, deduped | writable, larger, per-VM copy-on-write clone |
| Writable paths | `/tmp` (256MiB tmpfs), `/run` (64MiB), `/var/log` (64MiB), `/var/tmp` (128MiB), plus overlay upper layer over the whole root | whole root filesystem |
| Persistence | tmpfs/overlay writes lost on VM removal unless `--writable-overlay VOLUME` (ext4 volume holds overlay upper/work) | writes persist in VM rootfs |
| Use when | normal services, immutable deploys, many VMs per image | app must write anywhere persistently, package installs at runtime |

Override tmpfs sizes/paths per VM with `--tmpfs PATH:size=…,mode=…`
(koto.yml `tmpfs:` too); user mounts win over the defaults. If the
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

## BuildKit decision (v1: leave it, adopt later behind koto.yml)

Current builder: pure-Go, koto.yml steps (from/packages/copy/run),
layer/blob dedup on pull, no daemon, zero external Go deps, slim
static binary. It is not a Dockerfile builder by design.

BuildKit would add: content-addressed cache mounts, parallel
multi-stage graph, secret/SSH mounts that never land in layers,
remote cache, multi-platform, provenance/SBOM. Costs: a daemon
(buildkitd) or embedded library, Dockerfile semantics koto
deliberately avoids, rootless setup complexity, bigger binary,
another trust boundary on the node.

**Recommendation: do not adopt in v1.** The beta claim is the
Firecracker CLI; build cache/multi-stage are not on that path.
Migration path when needed (v1.1+): optional `koto build --buildkit`
that shells out to a user-installed `buildctl` to produce an OCI
image, then feeds the existing convert pipeline
(`--format ext4|squashfs`). koto.yml stays the native recipe;
secrets stay out of layers either way. Revisit if users demand
Dockerfile builds or shared remote cache.
Sources: BuildKit capabilities per Docker docs summaries
(cache/secret mounts, multi-stage, remote cache, rootless buildkitd):
https://www.varcore.dev/blog/container-image-builds-buildkit-buildah-and-kaniko-compared/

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

Local directory (context = koto.yml directory):

    koto build -f ./koto.yml [-t NAME:TAG] [--format ext4|squashfs] [--json]
    koto run -f ./koto.yml IMAGE

`copy:`/`files:` entries resolve inside the context; paths escaping
it are rejected. `.kotoignore` in the context root excludes paths
(glob per line, `#` comments, trailing `/` = directory); `.git` is
always excluded.

GitHub / git URL (shallow clone, koto.yml found at repo root or
subdir, clone removed after build, credentials in URLs are redacted
from logs/errors and never stored):

    koto build github.com/owner/repo[@ref][#subdir] [--json]
    koto build https://github.com/owner/repo.git#branch:subdir
    koto convert github.com/owner/repo@ref

This is the entry point koto-central calls: backend runs the build
on the host and streams `--json` NDJSON progress to the UI.
