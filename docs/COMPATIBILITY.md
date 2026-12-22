# Compatibility & versioning policy

Owner decision (2026-12-18): **v1.0.0-beta now; for ~6 months after
1.0.0 only bug fixes in 1.x; no new commands and no breaking changes
until v2.0.0** (~6 months after 1.0.0). v1.1.0 may only add
non-breaking behaviour behind existing commands/flags (e.g. cluster
join under `koto node`). Anything major had to land before this
freeze — OCI standard export/push, scratch builds, `manifest`,
Docker-essential aliases and record schema versions landed in the
beta for exactly that reason. The web UI comes after v2
(Kubernetes-like), not in 1.x.

## Semver rules for 1.x

- **Patch (1.0.x):** bug fixes only. No new commands, flags, fields
  with new meaning, or changed defaults.
- **Minor (1.1.0):** non-breaking additions only — new *optional*
  flags/fields on existing commands, new values where previously an
  error, performance work. Existing scripts must keep working
  unchanged: same command names, flags, exit codes (0 ok, 1 failed,
  2 usage, 3 not found, 4 host, 5 build), JSON field names/types, and
  human output columns may gain fields but not lose/rename them.
- **Major (2.0.0):** the only place breaking changes, removed/renamed
  commands or flags, and state-format migrations that old binaries
  cannot read may happen. Announced with a migration guide.

## Frozen CLI surface (v1)

Top-level commands (frozen; subcommand verbs under each group are
frozen the same way):

```
agent apply attach build checkpoint commit completion compose console
convert cp cpu-template create debug delete diff doctor events exec
export firecracker get help history host image images import info
init inspect install jailer kernel kill load login logout logs
manifest metrics network node os pause port port-forward preset
profile ps pull push registry rename restart rm rmi run save search
security snapshot snapshot-editor start stats stop supervisor system
tag top uninstall unpause up update upgrade version vm volume wait
```

Deprecation in 1.x: a command/flag may be marked deprecated in help
and docs (with the replacement named) but keeps working until 2.0.0.
Nothing is removed in 1.x.

## State & config format versioning

- `image.json` and `vm.json` carry `schema_version` (currently `1`).
  Records written before the freeze have no field = version 0 and are
  read as-is. A record with a **newer** schema than the running koto
  understands is refused with a clear "upgrade koto" error — never
  silently rewritten or dropped.
- 1.x may add optional JSON fields (old binaries ignore unknown
  fields); it must not rename/remove fields or change their meaning.
  A schema bump inside 1.x is only for additive fields, and the
  previous 1.x binary must still read the record.
- `firecracker.yml` / compose files: unknown keys are errors (strict), so
  new keys in 1.1 are additive and old files keep parsing.
- Snapshot format follows Firecracker (1.19.0 → snapshot `13.0.0`);
  restore refuses a mismatched snapshot format explicitly.
- Image archives: `koto save` (koto tar) and `--format oci`
  (standard OCI layout tar) are both frozen formats; `koto load`
  auto-detects koto / OCI / Docker save tars. `koto push` defaults to
  koto-native OCI; `--oci` pushes a standard OCI image. Both forms
  stay supported through 1.x.

## What is deliberately NOT in 1.x

Cluster/scheduling, web UI, Kubernetes API (v1.1 node join is
non-breaking groundwork only; full cluster + UI after v2), Dockerfile
builds, Railpack/BuildKit, remote daemon/context. Requests for these
are v2 planning input, not 1.x scope creep.
