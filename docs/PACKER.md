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
  is pulled from docker.io on first use if not in the local store,
  or use `KOTO_BUILDER_ROOTFS`.
- **Builder isolation**: no guest agent, so builder-VM exec is
  removed. Auto and `KOTO_BUILDER_VM=0` run exec steps in a labelled
  builder-rootfs **chroot on the host kernel** (trusted code only;
  progress line says `chroot backend`). Explicit `KOTO_BUILDER_VM=1`
  errors plainly instead of silently downgrading. Root required.

## Safety rule

Exec commands run only in the labelled builder-rootfs chroot
(trusted code only, host kernel); a missing builder base is pulled
first. Native = copy/file plans only.
Note: this isolation covers **packer** builds; `firecracker.yml`
run/packages steps still execute in a root chroot (trusted recipes).

## Roadmap / next after MVP

1. Builder isolation without guest agent (SSH-inside builder image
   alike guest sshd), then same for `firecracker.yml` run/packages steps.
2. Base-image inputs via koto's own OCI pull → rootfs lower layer.
3. Layer cache: per-step output blobs in `$KOTO_HOME/blobs` keyed by
   step cache key (today: whole-plan record only), cache mounts for npm/pip/composer.
4. More providers later (go/rust/java/ruby/elixir, monorepos),
   version resolution (mise-style), plan overrides merge.
5. Plan diff/`koto build --plan --dry-run` printing plan JSON for UI.

## Reusable package API (future extraction)

`internal/packer` is designed as a clean standalone Go package
(zero deps, no koto imports) usable by anyone:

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
