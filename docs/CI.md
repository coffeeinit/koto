# CI strategy — lessons from Firecracker Buildkite

Checked 2026-12-18 against upstream
`firecracker-microvm/firecracker/.buildkite` (main). Upstream uses
dynamic Python-generated Buildkite pipelines (`common.py` `BKPipeline`)
fanning tests out over bare-metal instance × kernel × arch matrices,
with shared build artifacts, `depends_on` groups, and dedicated
pipelines: PR (style, functional, security, performance), perf A/B
(two revisions compared), cross snapshot/restore across instances and
kernels, coverage, sanitizers, CPU-template, release QA, and
`pipeline_docker_popular.py` (build popular-container rootfs squashfs
artifacts per arch, upload, then boot-test them on KVM hosts after
`devtool setup_kvm`).

Koto does not need Buildkite or bare-metal fleets. Adopt the patterns,
scaled to GitHub Actions + one self-hosted KVM runner:

## Tier 0 — hosted, every push/PR (exists)

`.github/workflows/v1-verification.yml` `verify` + `ci.yml`:
vet, build CLI+guest (amd64+arm64 cross), `go test ./...` (race in
ci.yml), CLI smoke, mock-`api.sock` swagger coverage test
(`TestSwagger119AllEndpoints`, all 45 ops). No KVM needed.

Add next: `gofmt` check, `go test -cover` artifact, fuzz seed corpus
for tar/OCI/YAML parsers (upstream sanitizer pipeline equivalent:
Go race + fuzz, not ASan).

## Tier 1 — self-hosted KVM, manual + nightly (exists, gated)

`kvm-e2e` job (`workflow_dispatch`, `[self-hosted, linux, kvm]`):
`/dev/kvm` + Firecracker/jailer version gate, then
`KOTO_E2E_HOST=1 go test -run TestEndToEndWorkflow|TestLocalhostIsolation`
and `scripts/koto-test-all.sh ./bin/koto` (strict PASS/FAIL report).

Adopt from upstream:

- **Matrix, small:** x86_64 first; add aarch64 runner when available.
  Record host kernel, CPU model, Firecracker version in the report
  header (test-all already prints host/kernel). Snapshot/restore
  compatibility claims need the cross-instance/kernel pipeline shape:
  create on host A, restore on host B, artifact-passed — do not claim
  portability from a single host.
- **Popular containers:** upstream builds rootfs artifacts for popular
  Docker images and boots them. Koto equivalent: nightly pull+run
  matrix (alpine, nginx, node, php, python — the packer bases) via
  test-all; extend with postgres/redis when packer grows. This caught
  real tar/symlink/overlay bugs; keep it.
- **Failure artifacts:** upload `koto-test-report.txt`, VM logs and
  `nft list ruleset` on failure (upstream dumps post-failure memory
  snapshots; koto only needs logs + report). Never upload state dirs
  with credentials.
- **Shared build:** build `bin/koto`+`bin/koto-init` once per arch,
  pass as artifact to KVM job instead of rebuilding (upstream
  `shared_build`).

## Performance (not yet — add before GA claims)

Upstream perf pipeline A/B-compares two revisions on pinned,
NUMA-isolated bare metal (boot time, block/net throughput, snapshot
restore latency). Koto version, single runner:

- `scripts/bench.sh` exists; wire a nightly job measuring: cold boot
  to exec-ready, snapshot create/restore, pull dedup hit, packer
  build, port-publish curl latency. Store JSON, compare vs previous
  run, warn on >20% regression. No perf claims in README until this
  runs on the KVM host repeatedly.

## Security (partial)

Upstream PR pipeline includes security tests (seccomp, jailer,
vulnerability/CVE checks). Koto equivalents to gate in Tier 1:
guest cannot reach host localhost, no implicit host ports, jailer
chroot/uid-drop verified, seccomp advanced default, `koto security
check` clean. Tier 0: `govulncheck` in CI (zero external deps keeps
this small).

## Release QA

Upstream has a dedicated release-QA pipeline. Koto: before tagging
`v1.0.0-beta`, run Tier 0 + Tier 1 + test-all on the KVM host from a
clean checkout via `install.sh`, and record the report in the release
notes. Target stays Firecracker **1.19.0 stable**; main/1.20-dev is
tracked in `docs/FIRECRACKER-API-COVERAGE.md`, never pinned early.
