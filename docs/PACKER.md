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
- `detect.go` — providers: node, python, go, rust, static (minimal).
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
4. More providers (php/java/ruby/elixir/deno/bun, monorepos),
   version resolution (mise-style), `railpack.json` overrides merge.
5. Optional separate `koto-builder` helper binary if BuildKit/Railpack
   Go libraries are ever embedded (see BUILD.md size analysis) —
   never in main `koto`.
6. Plan diff/`koto build --plan --dry-run` printing plan JSON for UI.
