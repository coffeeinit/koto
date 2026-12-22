# No-auto audit: koto is just a Firecracker CLI

Rule: user YAML/flags are the source of truth. Koto never invents an
action the user did not declare. `apply` creates exactly what the run
YAML declares (networks, volumes, kernels, images:, services);
`build` builds exactly what the build YAML declares. Everything else
is a plain error naming the explicit command/flag.

## Removed (was auto, now plain error / explicit only)

| Behaviour | Now |
|---|---|
| Run auto-pull missing image (`--pull` default `missing`) | Default `--pull never`. Missing image = plain error. Pull only with explicit `--pull missing\|always` or `koto pull`. |
| Run auto-build missing image from cwd build file | No cwd discovery. Build only with explicit `--build` from the explicitly passed `-f` recipe, or `koto build`. |
| Apply auto-build missing image from sibling `firecracker-build.yml` | Plain error with build command, unless explicit `apply --build`. |
| Apply auto-rebuild on baked-firewall vs run-networking mismatch | Plain error with rebuild command, unless explicit `apply --build`. Never silently rebuilds. |
| Apply repack tiny squashfs volume when seed gains content | Existing volume never repacked/resized. Drift is reported; user removes/recreates. |
| Drive/pmem `path_on_host` file creation (proposed `size:`) | Never created, no `size:` key. Missing path = plain preflight error: create the file, or point at a declared `volume:`. |
| Build base-image auto-pull (`from: node:20-alpine` missing) | Plain error: `koto pull <base>` first, or declare `from: oci://...` (explicit pull). |
| Packer auto-detect recipe (package.json etc., no build YAML) | Plain error; packer only behind explicit `--builder packer`. |
| Packer builder-base pull + Composer phar download | Plain error: `koto pull <base>` / place phar in cache / `KOTO_BUILDER_ROOTFS`. |
| Apply `images:` recipe rebuild on every apply | Build only if missing; existing = unchanged. Rebuild via explicit `koto build`. |
| ext4 rootfs auto-upsize over declared `size:` | Declared size exact; content over size = plain error. Headroom default only when unset. |
| Kernel `url:` http + optional sha256 | https only, `sha256:` required. |
| Per-replica volume invention (`queue-data-001`) | Removed. Replicas sharing a writable volume = preflight conflict; declare separate volumes/services or mount `:ro`. |
| Compose undeclared named-volume create + `default` network create | Plain error; declare top-level `volumes:` / pre-create network. |

## Kept, declared in YAML/flags (apply/build creates what is declared)

- Networks, volumes (incl. seed packing), kernels (`path:`/`url:` +
  sha256), `images:` recipes, services/replicas, scale-down of extra
  replicas, service `build:` context, compose `build:` and referenced
  named volumes.
- Existing exited VM record updated from the manifest on apply
  (devices/IP become exactly the YAML's; stale drive from another
  service sharing the image drops). This is apply semantics, not heal
  invention: YAML wins.
- Build `from:` base pull, git build context clone, git context clone: explicit build arg/YAML source.
- Restart policy, TTL, `--rm`, hibernate/wake, snapshot/clone/import,
  volume resize, kernel install, diagnose bucket probe: explicit
  command/flag/YAML only.

## Kept, internal plumbing to run a declared VM (no user-visible invention)

- Default network record/bridge when no network is named (deny
  outbound/inbound), IP/MAC/vsock-CID/jailer-UID allocation, TAP/
  bridge/nft/DNS-filter daemon for the declared firewall, per-VM
  overlay ext4 + tmpfs mounts for a read-only rootfs, host-folder
  mount packing, secret/config staging, jailer chroot staging,
  stale `firecracker.pid` cleanup, supervisor restart backoff,
  log rotation, metrics files.
- Record ID backfill + Firecracker ID sanitizing (`api-data` ->
  `api_data`) on load/save. Nothing else about a record is healed
  outside apply-from-YAML.
- `--enable-pci` translation when `pcie_hotplug_ports > 0` or
  passthrough is declared (deterministic YAML -> Firecracker flag;
  explicit `enable_pci: false` + ports is a validation error).
- Defaults that are policy, not actions: firewall deny, jailer on,
  seccomp advanced, cpus/memory/tag/name defaults.

## Plain-error surfaces

Missing image, missing drive/pmem path, undeclared drive/pmem volume,
firewall mismatch, missing kernel/env_file/seed/copy paths (preflight
lists all), volume/network/kernel drift warnings. Each names the
explicit command or YAML fix.

## Slice 2 (vm/network/supervisor/jailer/snapshot/volume/kernel)
Removed: cwd firecracker.yml auto-load on bare `run` (-f only);
fabricated exit 137 on supervisor death (ExitCode nil, reason kept);
corrupt restore-opts silent File+resume fallback (plain error);
builder VM unjailed retry after jailed boot failure (plain error).
Kept with reason (plumbing / locked rules, not invented actions):
deny firewall + jailer-on + seccomp-advanced defaults (locked security
rules); default network record/bridge when no network named (deny,
no egress; named-but-missing network errors); IP/MAC/CID/TAP/UID
allocation; per-VM overlay ext4 + tmpfs for squashfs root (writable
root plumbing, --writable-overlay VOLUME for persistence); sizing
1vCPU/256MiB + ai-agent profile when explicitly selected; ID
backfill + FC ID sanitize (stable IDs everywhere rule); DNS filter
daemon spawn for declared domain allowlist; restart/TTL/--rm as
declared; snapshot pause/resume + managed UFFD handler for declared
backend; volume/kernel explicit-command defaults.
