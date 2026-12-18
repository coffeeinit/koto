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

## Builders: koto.yml native, Railpack zero-config, BuildKit engine

GitHub repos usually have no koto.yml, so `koto build` auto-detects
(local dir or cloned GitHub repo), in this order:

1. **koto.yml** — native, deterministic recipe (pure-Go builder:
   from/packages/copy/run, layer/blob dedup, no daemon, slim binary).
2. **Dockerfile / Containerfile** — BuildKit engine via user-installed
   `buildctl` (preferred) or `docker buildx`, exporting an OCI tarball
   into the existing convert pipeline (`--format ext4|squashfs`).
3. **Railpack auto-detect** — `package.json`, `requirements.txt`,
   `pyproject.toml`, `go.mod`, `Cargo.toml`, `Gemfile`, `composer.json`,
   `pom.xml`, `build.gradle`, `mix.exs`, `Procfile`, … Railpack
   (Railway's zero-config builder, itself on BuildKit) builds the app;
   koto takes its exported rootfs + detected start command
   (railpack.json / Procfile / package.json `start`) and packs
   squashfs/ext4 with `/koto-init`.
4. Nothing recognizable → clear error suggesting a koto.yml.

Force a path with `--builder auto|koto|dockerfile|railpack`
(`-f Dockerfile` also works). External builders are never faked:
missing `railpack`/`buildctl`/`docker` (or no BuildKit engine /
`BUILDKIT_HOST`) fails with install guidance, and `koto doctor`
reports railpack/buildctl/buildkitd/docker presence + versions as
warnings (native koto.yml builds need none of them).

Decision: **Railpack = zero-config GitHub path, BuildKit = engine
under it + Dockerfile path, koto.yml = native deterministic path.**
BuildKit is shelled out to, never embedded: no daemon in koto, no
bigger binary, cache/multi-stage/secret mounts come from the user's
BuildKit. Railpack CLI: `railpack build --name NAME --output DIR
CONTEXT` (https://railpack.com/reference/cli).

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

GitHub / git URL (shallow clone, clone removed after build,
credentials in URLs are redacted from logs/errors and never stored).
Repos without koto.yml build via Dockerfile/Railpack auto-detect:

    koto build github.com/owner/repo[@ref][#subdir] [--json]
    koto build https://github.com/owner/repo.git#branch:subdir
    koto build --builder railpack github.com/owner/repo
    koto convert github.com/owner/repo@ref

This is the entry point koto-central calls: backend runs the build
on the host and streams `--json` NDJSON progress to the UI.

## Direct rootfs export (no OCI round-trip) + Go package options

Dockerfile/Railpack/packer builds prefer BuildKit `exporter=local`
(rootfs directory) or Railpack's rootfs export, then koto packs
**directly** with `mkfs.ext4`/`mksquashfs`. OCI exporter is fallback
only (it preserves full image config; local exporter drops it, so
final-stage CMD/ENTRYPOINT/ENV/WORKDIR/USER/EXPOSE are parsed from
the Dockerfile). `koto build --plan railpack-plan.json` accepts a
Railpack BuildPlan JSON, validates steps/deploy/start command, and
executes natively (safe copy/file plans) or via external
railpack/BuildKit — see `docs/PACKER.md`.

Go packages exist if embedding were wanted:
`github.com/railwayapp/railpack/core/plan` (BuildPlan JSON),
`railpack/buildkit` (`ConvertPlanToLLB`), `github.com/moby/buildkit/client`
+ `client/llb`, exporters local/tar/oci/image. **Not imported.**
Measured here: main `koto` is ~10.4MB stripped with **zero** external
deps (no go.sum). A throwaway module importing only
`moby/buildkit/client`+`llb` did not finish `go mod tidy` within
100s of downloads (containerd, grpc, otel, … transitives) — estimate
150+ modules and +15–30MB binary, plus a BuildKit daemon still
required at runtime. Recommendation: keep shelling out to
railpack/buildctl today; if embedding is ever needed, ship a separate
optional **`koto-builder` helper binary** so main `koto` stays slim
and zero-dep. `internal/packer` is the in-tree, zero-dep path.
