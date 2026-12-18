# internal/packer — koto's own zero-config builder (MVP)

Learned from Railpack + BuildKit, implemented in pure Go, zero external
dependencies, main binary stays slim (~10.4MB stripped, no go.sum).

## What we learned / copied (concepts, not code)

- **Railpack**: build = JSON *plan* — `steps[]` (inputs, commands,
  caches, secrets-by-name), `deploy` (inputs, `startCommand`,
  variables, paths). Detection is providers looking at marker files.
  Plan is builder-independent.
- **BuildKit**: content-addressed cache keyed by input digests;
  exporters (`local`/`tar`/`oci`/`image`) — `local` gives a rootfs
  directory directly, so koto can pack ext4/squashfs with **no OCI
  round-trip**.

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
  2. **PHP** (`composer.json`; `composer install --no-dev`, artisan
     serve / `php -S` with `public/` docroot detection)
  3. **Python** (`requirements.txt`/`pyproject.toml`; pip install,
     app/main/server/wsgi start detection)
  Other stacks (go/rust/java/…) return nil → fall back to
  railpack/buildkit external or koto.yml.
- `exec.go` — cache key = canonical plan + per-file digests, records
  in `$KOTO_HOME/blobs/packer/<key>.json`; native executor assembles
  rootfs with copy/file/path only.
- CLI: `koto build --builder packer [CONTEXT]`,
  `koto build --plan railpack-plan.json [CONTEXT]`
  (`--format ext4|squashfs` direct packing via existing conversion).
- Dockerfile builds now prefer BuildKit `exporter=local` rootfs →
  direct ext4/squashfs, OCI exporter fallback (full config). Local
  exporter drops image config, so final-stage CMD/ENTRYPOINT/ENV/
  WORKDIR/USER/EXPOSE are parsed from the Dockerfile.
- Railpack builds already exported rootfs directly; unchanged.

## Safety rule

Exec commands are **never run on the host**. A plan needing exec or a
base image delegates to external railpack+BuildKit if installed, else
fails with install guidance. Native = static/copy/file plans only.

## Roadmap / next after MVP

1. **Sandboxed exec executor**: run install/build steps inside a
   throwaway koto microVM (dogfooding) or jailer+rootfs chroot —
   removes railpack/buildkit dependency for node/python/go/rust.
2. Base-image inputs via koto's own OCI pull → rootfs lower layer.
3. Layer cache: per-step output blobs in `$KOTO_HOME/blobs` keyed by
   step cache key (today: whole-plan record only), cache mounts for
   npm/pip/cargo/go-build.
4. More providers later (go/rust/java/ruby/elixir, monorepos),
   version resolution (mise-style), `railpack.json` overrides merge.
5. Optional separate `koto-builder` helper binary if BuildKit/Railpack
   Go libraries are ever embedded (see BUILD.md size analysis) —
   never in main `koto`.
6. Plan diff/`koto build --plan --dry-run` printing plan JSON for UI.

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
