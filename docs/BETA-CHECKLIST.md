# Koto v1.0.0-beta checklist

Status: **beta, not GA.** Version reports `1.0.0-beta` until every
KVM-only item below is green on a real host and the owner tags GA.
Target: Firecracker **v1.19.0 stable** (28 paths / 45 operations,
see `docs/FIRECRACKER-API-COVERAGE.md`).

## Proven without KVM (hosted CI / unit tests)

- [x] `gofmt`, `go vet`, `go test ./...`, CLI smoke (`scripts/v1-smoke.sh`)
- [x] All 45 Firecracker 1.19 Swagger operations: typed client + CLI +
      mock `api.sock` tests; field-level table in coverage doc
- [x] OCI pull: dedup blob cache, per-layer retry/idle timeout,
      already-up-to-date cached check, `--force`
- [x] Packer (own builder, JS/PHP/Python): plan validation, cache
      hit honoured, `--no-cache`, composer provisioning
- [x] Compose parsing/flags, koto.yml combined + separate, GitHub URL build
- [x] JSON read paths + NDJSON pull/build progress, structured errors
      (`KOTO_JSON_ERRORS=1`), exit codes 0/1/2/3/4/5
- [x] install.sh: pinned Firecracker/jailer/vmlinux sha256, progress,
      resume, purge guards

## KVM-only proof still required (owner host / self-hosted runner)

Run: `make koto-full && sudo ./install.sh && ./scripts/koto-test-all.sh ./bin/koto`
Share only the summary tail + FAILED lines.

- [ ] Full test-all green (except registry-search SKIP when registry down)
- [ ] Core workflow: pull/build → run → ps → exec → `-p` curl → logs/stats
      → stop → restart → rm (nginx published port + guest IP)
- [ ] DB persistence matrix: PostgreSQL/MariaDB/SQLite × ext4-inside,
      squashfs-overlay, squashfs+ext4-volume, ext4+volume
      (write → restart → verify → rm/recreate → verify)
- [ ] Packer JS/PHP/Python + GitHub `coffeeinit/tensemi` build → run → curl
- [ ] Compose up/ps/logs/down with healthcheck `service_healthy`
- [ ] Snapshot create → stop → restore → exec; diff snapshot
- [ ] Jailer mode boot (`--jailer`) + seccomp advanced; localhost
      isolation (guest cannot reach host 127.0.0.0/8 by default)
- [ ] Balloon/hotplug-memory/mmds/entropy/serial live subset
- [ ] Clean-checkout release QA: install.sh on fresh host, doctor green

## Known limits (documented, not hidden)

- Builder isolation: packer/koto.yml build steps run in a **root chroot
  on the host kernel** in beta — trusted code only. Builder-microVM
  isolation is roadmap. Do not build untrusted repos yet.
- Jailer is **opt-in** (`--jailer`); seccomp advanced is default.
  Defaulting jailer on needs chroot staging fixes (basename collisions,
  per-VM uid) + KVM proof.
- Published ports bind all interfaces by default (Docker semantics);
  use `-p 127.0.0.1:HOST:GUEST` for localhost-only.
- Compose secondary networks: membership/alias only, no guest NIC
  (single eth0 in v1); drift on existing VMs warns, does not recreate.
- Remote `koto upgrade` download: deferred until signed release channel
  (`--check`/`--from` work; verify the binary you pass).
- `koto vm vsock listen`: impossible via Firecracker host UDS protocol.
- Enclave / device-passthrough / pmem / PCIe hotplug live proof needs
  specific host hardware; CLI + typed client + mock tests exist.
- Cluster/node scheduling, replicas, rollouts: v1.1/v2, not v1.
  `--spread/--require` exit 2.
- No Railpack, no BuildKit, no Dockerfile builds — by design.

## GA gate

1. All KVM items above green in one test-all run.
2. Owner pushes branch, opens PR, merges to main personally.
3. Bump `VERSION`/`main.Version` to `1.0.0`, update README/index/docs
   beta labels, tag `v1.0.0` (release workflow builds tarballs).
4. Only then consider requesting upstream Firecracker CLI listing.
