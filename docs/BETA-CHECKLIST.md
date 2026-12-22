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
- [x] Compose parsing/flags, firecracker.yml combined + separate, GitHub URL build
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
      (builder microVM backend on KVM; `KOTO_BUILDER_VM=0` chroot and
      no-KVM fallback both labelled in progress output)
- [ ] Compose up/ps/logs/down with healthcheck `service_healthy`
- [ ] Snapshot create → stop → restore → exec; diff snapshot
- [ ] Jailer mode boot (default for new VMs; `--no-jailer` opt-out) + seccomp advanced; localhost
      isolation (guest cannot reach host 127.0.0.0/8 by default)
- [ ] Balloon/hotplug-memory/mmds/entropy/serial live subset
- [ ] Clean-checkout release QA: install.sh on fresh host, doctor green

## Known limits (documented, not hidden)

- Builder isolation: **packer** exec steps run in a throwaway builder
  microVM on KVM hosts (labelled chroot fallback without KVM or with
  `KOTO_BUILDER_VM=0`; no silent downgrade) — implemented, KVM proof
  still pending above, so treat untrusted-repo builds as unproven
  until that item is green. `firecracker.yml` run/packages steps still run
  in a **root chroot on the host kernel** — trusted recipes only.
- Jailer is **default-on for new VMs** when a usable `jailer` binary is
  present (warned fallback to unjailed Firecracker when it is not;
  `--no-jailer` / `jailer: false` opts out; existing records unchanged);
  seccomp advanced is default. KVM proof of the jailed boot path is still
  pending (see checklist above), as are chroot staging hardening items
  (basename collisions, per-VM uid).
- Published ports bind all interfaces by default (Docker semantics);
  use `-p 127.0.0.1:HOST:GUEST` for localhost-only.
- Compose secondary networks get real guest NICs (eth1+, tap/IPAM,
  guest-init IP config; `--extra-network`); drift on existing VMs
  warns, does not recreate — down/up to add NICs to an existing VM.
  Live multi-NIC ping proof is a KVM item above.
- Remote `koto upgrade` download: deferred until signed release channel
  (`--check`/`--from` work; verify the binary you pass).
  Design stub only: docs/SIGNED-UPGRADE.md — no key, no channel, no code.
- `koto vm vsock listen`: impossible via Firecracker host UDS protocol.
- Enclave / device-passthrough / pmem / PCIe hotplug live proof needs
  specific host hardware; CLI + typed client + mock tests exist.
- Cluster/node scheduling, replicas, rollouts: v1.1/v2, not v1.
  `--spread/--require` exit 2.
- No Railpack, no BuildKit, no Dockerfile builds — by design.

## Beta tag gate (owner only, do not automate)

1. KVM test-all green (except registry-search SKIP).
2. Owner merges branch to main personally.
3. Tag `v1.0.0-beta` — release workflow builds amd64/arm64 tarballs +
   SHA256SUMS, marks the GitHub release **prerelease**, notes from
   `docs/RELEASE-v1.0.0-beta.md`. Full instructions there.

## GA gate

1. All KVM items above green in one test-all run.
2. Owner pushes branch, opens PR, merges to main personally.
3. Bump `VERSION`/`main.Version` to `1.0.0`, update README/index/docs
   beta labels, tag `v1.0.0` (release workflow builds tarballs).
4. Only then consider requesting upstream Firecracker CLI listing.
