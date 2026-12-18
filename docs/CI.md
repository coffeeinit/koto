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

## Tier 0 — hosted, every push/PR/nightly (exists)

`.github/workflows/v1-verification.yml` job `verify`, matrix
amd64 (`ubuntu-latest`) + arm64 (`ubuntu-24.04-arm`), plus `ci.yml`
cross-compile: gofmt check, vet, build CLI+guest, `go test ./...`
(race + coverage artifact on amd64), shell test cases
`scripts/v1-smoke.sh bin/koto`, `bash -n` on all shell scripts,
mock-`api.sock` swagger coverage test (all 45 ops). No KVM needed.
`scripts/koto-test-all.sh` itself is Tier 1: it needs root, `/dev/kvm`
and Firecracker, so hosted runners only syntax-check it.

Add next: fuzz seed corpus for tar/OCI/YAML parsers (upstream
sanitizer pipeline equivalent: Go race + fuzz, not ASan).

## Tier 1 — self-hosted KVM shell test cases (exists, gated)

`.github/workflows/v1-verification.yml` jobs `kvm-matrix` + `kvm-e2e`:

- **When:** manual `workflow_dispatch` (inputs: `run_kvm_e2e`,
  `profile` full|quick, `arch` x86_64|aarch64|all), or nightly
  02:17 UTC **only when repository variable `KOTO_KVM_CI=true`** —
  otherwise the job is skipped instead of queueing forever for a
  runner that does not exist. Nightly arches come from repository
  variable `KOTO_KVM_ARCHES` (comma-separated, default `x86_64`).
- **Runner:** self-hosted Linux with labels
  `self-hosted, linux, kvm, x86_64` (or `aarch64`), `/dev/kvm`
  read/write for the runner user, passwordless `sudo` (install.sh,
  nft, state dirs), outbound network for image pulls and GitHub
  packer builds. One job per arch at a time (concurrency group,
  never cancelled mid-run).
- **Steps:** host facts → `make koto-full` → `sudo ./install.sh --yes`
  (Firecracker/jailer 1.19.0 + vmlinux, idempotent) → version gate
  (exactly v1.19.0) + `koto doctor` → Go host e2e
  (`KOTO_E2E_HOST=1`) → **`./scripts/koto-test-all.sh ./bin/koto`**
  (strict PASS/FAIL shell test cases: CLI surface, pull/packer
  JS/PHP/Python, VM lifecycle, HTTP port, snapshot, compose, DB
  persistence matrix, GitHub builds tensemi/Laravel/Flask, ~90 CLI
  commands, swagger live subset). `profile=quick` sets
  `KOTO_TEST_DB/GITHUB/LARAVEL/FLASK=0`; full is the default.
- **Artifacts (always, 14 days):**
  `koto-test-report-<arch>-<run_id>` containing
  `koto-test-report-<arch>.txt` + `ci-diagnostics/` (host facts,
  doctor, node metrics JSON, ps, images, `nft list ruleset`,
  PASS/FAIL summary; also in the job summary). Never upload state
  dirs or credentials.
- **Matrix:** x86_64 first; aarch64 joins by labelling a runner and
  setting `KOTO_KVM_ARCHES=x86_64,aarch64`. Snapshot/restore
  compatibility claims need the cross-instance/kernel pipeline shape:
  create on host A, restore on host B, artifact-passed — do not claim
  portability from a single host.
- **Popular containers:** upstream builds rootfs artifacts for popular
  Docker images and boots them. Koto equivalent: test-all pull+run
  matrix (alpine, nginx, node, php, python, postgres, mariadb).
  This caught real tar/symlink/overlay bugs; keep it.
- **Shared build (future):** build `bin/koto`+`bin/koto-init` once
  per arch in Tier 0 and pass as artifact to the KVM job instead of
  rebuilding (upstream `shared_build`).

Local equivalent of Tier 1, any KVM host:

```bash
make koto-full && sudo ./install.sh --yes
./scripts/koto-test-all.sh ./bin/koto   # report: koto-test-report.txt
```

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
