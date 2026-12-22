# Koto v1.0.0-beta

**Beta, not GA.** Docker-style CLI for Firecracker **v1.19.0 stable**
microVMs on one Linux host. One static Go binary (`koto`, ~10 MB) +
slim guest init (`/koto-init`, ~2.5 MB), zero external Go dependencies,
no daemon, no Dockerfiles.

## Highlights

- **Full Firecracker 1.19 Swagger coverage:** 28 paths / 45 operations,
  each with a typed client method and a CLI command
  ([coverage table](FIRECRACKER-API-COVERAGE.md)).
- **Docker-style workflow:** `pull/build → run → ps → exec → -p port →
  logs/stats → stop → restart → rm`, plus compose, declarative
  `apply/diff/delete/get`, volumes, networks, snapshots/checkpoints.
- **Images:** pure-Go OCI pull with dedup blob cache, per-layer retry,
  already-up-to-date cached check; squashfs (default, read-only +
  overlay/tmpfs writable paths) or ext4 rootfs, `--format` explicit.
- **Builds:** YAML-only `firecracker.yml` (combined build+runtime or separate
  build/runner files), GitHub URL builds, and koto's own **packer**
  zero-config builder for JS/React, PHP/composer, Python — direct
  ext4/squashfs output. No Railpack, no BuildKit, no Dockerfile builds.
- **Secure defaults:** guest cannot reach host localhost, no implicit
  host ports, jailer on by default for new VMs (warned fallback,
  `--no-jailer` opt-out), seccomp advanced, state in `/var/lib/koto`
  mode `0700`, CLI talks only to per-VM `api.sock` Unix sockets.
- **Databases:** PostgreSQL/MariaDB/SQLite persistence patterns —
  recommended squashfs image + ext4 volume at the data directory
  ([DATABASES.md](DATABASES.md)).
- **UI-ready JSON:** `--json`/`-o json` read paths, NDJSON pull/build
  progress, structured errors, stable exit codes.

## Install

```bash
tar xzf koto-v1.0.0-beta-linux-amd64.tar.gz   # or arm64
sudo ./install.sh        # checks KVM/tools, installs Firecracker+jailer
                         # v1.19.0 and shared vmlinux 6.1.155, pinned sha256
koto doctor
koto pull nginx:alpine
koto run -d --name web -p 127.0.0.1:8080:80 nginx:alpine
curl http://127.0.0.1:8080/
```

Verify downloads against `SHA256SUMS` in the release assets.

## Known limits (beta)

- Live KVM verification is in progress on the owner's host; see
  [BETA-CHECKLIST.md](BETA-CHECKLIST.md) for proven vs pending items.
- Packer builder-microVM isolation and jailed boot: implemented,
  KVM proof pending. `firecracker.yml` steps run in a root chroot —
  trusted recipes only.
- Remote `koto upgrade` download deferred until a signed release
  channel exists (`--check`/`--from` work).
- Enclave / device-passthrough / pmem live proof needs specific
  hardware; CLI + typed client + mock tests exist.
- Cluster/node scheduling is v1.1/v2, not v1. Web UI comes after v2.

## Credit

Koto is created and maintained by **Janarthanan** ([@coffeeinit](https://github.com/coffeeinit), Black Lover Tech). Copyright (c) 2026 Janarthanan — see LICENSE.

## Tagging (owner only)

Do not tag until the KVM test-all run is green (except registry-search
SKIP when no registry is running) and the branch is merged to main by
the owner:

```bash
git checkout main && git pull
git tag -a v1.0.0-beta -m "Koto v1.0.0-beta"
git push origin v1.0.0-beta   # release workflow builds tarballs,
                              # marks prerelease, uses these notes
```

GA (`v1.0.0`) additionally requires every BETA-CHECKLIST KVM item
green and version strings bumped from `1.0.0-beta` to `1.0.0`.
