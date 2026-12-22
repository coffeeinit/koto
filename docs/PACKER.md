# internal/packer — koto's own zero-config builder (MVP)

Own builder only — no Railpack, no BuildKit. Pure Go, zero external
dependencies, main binary stays slim (~10.4MB stripped, no go.sum).

## MVP (implemented)

- `internal/packer/plan.go` — plan types + validation. Accepts
  Railpack BuildPlan JSON (steps array) and railpack.json style
  (steps map). Inputs: `step|image|local` (+include/exclude).
  Commands: exec/copy/file/path (string or object forms). Secrets are
  names only, validated. Forward/unknown step refs rejected.
- `detect.go` — ONLY 3 providers to start, no-compile stacks:
  1. **JS/React** (`package.json`; npm/pnpm/yarn/bun by lockfile,
     install, `build` script if present, start script / vite dist /
     node main)
  2. **PHP/Laravel** (`composer.json`; `composer install --no-dev`,
     artisan serve / `php -S` with `public/` docroot detection).
     Laravel (`artisan` present) wins over `package.json` (Vite
     assets); build prepares `.env` from `.env.example`,
     `key:generate`, storage skeleton + sqlite migrate, deploy env
     `SESSION_DRIVER=file CACHE_STORE=file QUEUE_CONNECTION=sync`,
     start `php artisan serve --host=0.0.0.0 --port=8080`.
     Verified shape: `github.com/laravel/laravel`.
  3. **Python/Flask/FastAPI/Django** (`requirements.txt`/
     `pyproject.toml`; pip install). Framework start detection:
     Flask+gunicorn → `gunicorn --bind 0.0.0.0:8080 app:app`,
     Flask alone → `flask --app app run --port 8080` (app.py with no
     `__main__` still serves), FastAPI → `uvicorn main:app`,
     Django (`manage.py`) → migrate + gunicorn/runserver.
     Verified shape: `github.com/render-examples/flask-hello-world`.
  Other stacks (go/rust/java/…) return nil → fall back to
  firecracker.yml (error suggesting it).
- `exec.go` — cache key = canonical plan + per-file digests, records
  in `$KOTO_HOME/blobs/packer/<key>.json`; native executor assembles
  rootfs with copy/file/path only.
- CLI: `koto build --builder packer [CONTEXT]`,
  `koto build --plan packer-plan.json [CONTEXT]`
  (`--format ext4|squashfs` direct packing via existing conversion).
- Dockerfile builds are unsupported (error suggests firecracker.yml/packer).
- Exec steps run in a builder rootfs: provider base image
  (`node:22-alpine` / `php:8.3-cli-alpine` / `python:3.12-alpine`)
  auto-pulled with progress on first use and cached in koto's own
  store (no manual `koto pull` needed), or `KOTO_BUILDER_ROOTFS`.
  The build only fails if the auto-pull fails.
- **Builder isolation** (`internal/image/builder_isolation.go` +
  `internal/supervisor/builder_vm.go`): on a KVM host (`/dev/kvm`
  accessible) exec steps run in a **throwaway builder microVM** booted
  by koto itself — prepared rootfs packed as ext4, agent-only VM
  (2 vCPU / 2048MiB default), NAT egress for installs, host-localhost
  isolation, no published ports, seccomp advanced, jailer when a
  usable binary is present. Steps run via the guest agent; the VM is
  powered off, its root drive extracted back, and VM + temp image
  removed. A builder-VM failure fails the build — there is **no
  silent downgrade** to chroot on a KVM host. Boot errors carry the
  builder console + supervisor log tails (the VM is deleted after).
  One exception, labelled in progress output: if the *jailed* builder
  VM fails to boot, it retries once unjailed (throwaway VM; KVM +
  seccomp + NAT isolation still apply) — never chroot.
  - No KVM → labelled **chroot fallback** on the host kernel
    (progress line says `chroot backend — no KVM available`;
    trusted code only).
  - `KOTO_BUILDER_VM=0` opts out to chroot explicitly (labelled);
    `KOTO_BUILDER_VM=1` requires the microVM and errors without KVM.
  - `KOTO_BUILDER_CPUS`, `KOTO_BUILDER_MEMORY_MIB`,
    `KOTO_BUILDER_TIMEOUT` (default `30m`, `0` disables) size/bound
    the builder VM. Root is required for either backend.

## Safety rule

Exec commands are **never run on the host**. A plan needing exec or a
base image runs in the builder microVM on KVM hosts, or the labelled
chroot fallback without KVM / on explicit opt-out; a missing builder
base is auto-pulled first. Native = copy/file plans only.
Note: this isolation covers **packer** builds; `firecracker.yml`
run/packages steps still execute in a root chroot (trusted recipes).

## Roadmap / next after MVP

1. KVM proof of the builder microVM backend (JS/PHP/Python build →
   run → curl on a real KVM host; see docs/BETA-CHECKLIST.md), then
   consider the same isolation for `firecracker.yml` run/packages steps.
2. Base-image inputs via koto's own OCI pull → rootfs lower layer.
3. Layer cache: per-step output blobs in `$KOTO_HOME/blobs` keyed by
   step cache key (today: whole-plan record only), cache mounts for npm/pip/composer.
4. More providers later (go/rust/java/ruby/elixir, monorepos),
   version resolution (mise-style), plan overrides merge.
5. Plan diff/`koto build --plan --dry-run` printing plan JSON for UI.

## Reusable package API (future extraction)

`internal/packer` is designed as a clean standalone Go package
(zero deps, no koto imports) usable by koto-registry or anyone:

```go
plan := packer.Detect(dir)              // nil = unsupported stack
plan, err := packer.Parse(planJSON)     // railpack BuildPlan JSON
err = plan.Validate()
why := plan.NeedsExternal()             // "" = native-safe
key, err := packer.CacheKey(plan, dir)  // content-addressed
err = packer.ExecuteNative(plan, dir, workDir, rootfsDir)
rec, ok := packer.CacheLookup(blobsDir, key)
err = packer.CacheStore(blobsDir, rec)
```

Extraction path: move to `github.com/coffeeinit/packer` unchanged;
koto keeps the image-packing (ext4/squashfs) and external-backend
wiring. Output is always a rootfs directory → direct ext4/squashfs.
