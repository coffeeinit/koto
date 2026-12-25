# Changelog

## v1.0.0-beta.4 — revamp: official-only, simpler, no silent no-ops

Config: cpu-config string path, true v1.19.0 swagger vendored,
incompatibility matrix (enclave/passthrough/DMB/vhost/balloon/
pmem/hotplug), gdb_socket_path clear error, silent-drop fields
rejected, YAML validation (pcie ports, cpu_template, huge_pages
Transparent even mem, enclave cpu/numa), arch memory cap,
socket-drive subset, metrics properties typed, balloon amount
required, cpu_template+cpu-config conflict error, defaults table
docs/FIRECRACKER-YML.md, full example = labelled catalogues.
Lifecycle: snapshot sync default true, rw cache Writeback default,
serial/log bounds, Firecracker >=1.19 version gate, live ps/inspect
reconcile, pre-boot stop-first errors, action state guards, MMDS
disable_host_get, canonical device ids, paused snapshot create,
diff dirty precheck, resume-failure state, clone warning,
logger/metrics before load, jailer fail-closed, graceful unplug poll.
Central: docs/CENTRAL-PLAN.md plan only, no code.

Simpler surface:

Removed with clear errors (never silent no-ops): port publishing/
DNAT (`-p`, `port`, `port-forward`; guest IP + baked
networking.firewall allow_in instead), compose/apply/checkpoint/
container/events/diff/commit/preset/profile/os/diagnose/node/host/
install/uninstall/upgrade, metrics prometheus/node, security
profile + kernel CRUD, network create/connect (ls/inspect/prune/
firewall only), system status/start/stop/restart/logs
(df/prune/info only), packer/autobuild + builder microVM (trusted
firecracker.yml chroot build only). Run COMMAND/--env/--env-file/
--user/--workdir/--entrypoint/--tmpfs/--hostname/--stop-signal/
--dns clear-error: bake into image or MMDS, rebuild. Labels are
host-only; explicit volume preferred, host folder = snapshot pack
at start, not a live mount. Doctor requires mksquashfs/unsquashfs/
mkfs.ext4/resize2fs/debugfs. Root help core first, advanced last.

## v1.0.0-beta.3 — translator complete

exec/cp + volume cp removed (bare VM, ssh/scp root@vm-ip yourself, no host in-place guest edit; tar = whole offline disk/image files only, commit/export/clone carry stopped VM disk), host stats/top/health/debug, container group, builder prune, Firecracker audit 28 API/15 yml, kernel bake + firewall packet + v1 verify scripts. Exactly 2 extras: build ext4/squashfs + networking.firewall.

## v1.0.0-beta.2 — official-only internals, full Docker-v1 surface

- **One file, official only.** `firecracker.yml` is Firecracker
  v1.19.0 FullVmConfiguration same-to-same, plus exactly two koto
  extras: `build:` (ext4/squashfs image builder) and
  `networking.firewall:` (host nft allowlist, deny by default,
  baked in image, host-operator mutable live, guest never).
  Kernel `/var/koto/vmlinux`, guest `/sbin/init` (or
  `boot_args init=`). No koto-init, guestagent, compose schema,
  apply manifest, central/node agent, or koto registry.
- **Command surface unchanged.** All Docker-v1 commands/flags keep
  working host-side (run/create/ps/start/stop/restart/wait/rename/
  attach/console/logs/inspect/update/port/commit/diff/events,
  image/volume/network/snapshot/checkpoint/system/metrics/
  security/preset/profile/compose/apply/delete/get/init/upgrade
  and the `vm`/`firecracker`/`jailer`/`kernel` groups). Compose/
  apply map to the one firecracker.yml VM. Only guest-agent verbs
  (`exec`/`cp`/`stats`/`top`/`health`/`debug`/`agent`) exit with a
  clear error: official Firecracker has no guest exec API.
- **DNS filter fixed.** Domain `allow_out` / allow-all spawns the
  host DNS filter daemon reliably (flock-serialised, stale-pid
  checked); deny and IP/CIDR-only allowlists need no daemon and no
  longer warn on every run. DNS still fails closed, never open.
- Internal legacy plumbing stripped where the command surface is
  unchanged (bootcfg config-drive fields, YML run-profile
  env/ports/volumes/tmpfs/command/entrypoint internals — user
  firecracker.yml already rejected those keys; use CLI
  `-e`/`-p`/`-v`/`--tmpfs` and official `drives:`).

## Unreleased — no koto registry, public pull, cmd/koto restructure

- **No koto registry; pull public images.** Removed push/login/
  logout/search, registry ls|add|inspect|login|logout|rm|search,
  manifest inspect|create, image push, compose pull. Kept/restored
  pull from public registries the user names: `koto pull alpine`
  (docker.io), `koto pull docker.io/library/adminer:4`,
  `koto pull ghcr.io/owner/image:tag`; build `from:` bases pull on
  first build; anonymous, private via `KOTO_PULL_TOKEN` or
  `KOTO_PULL_USERNAME`/`KOTO_PULL_PASSWORD`; `KOTO_NO_PULL=1`
  offline. Commands 385 -> 373.
- Entry point moved to `cmd/koto/main.go`: build with
  `go build -o koto ./cmd/koto`.
- Full shop example restored at `examples/full/` on top of the
  organised tree (bd0eee3); branch order feat/agent-join-run ->
  main -> scale-security already ancestral, no merge needed.

## v1.0.0-beta.2 — proposed, not tagged (deny-default + scale)

### CLI-complete: two files, full FC schema, mutable firewall allowlist
- Two canonical files: `firecracker.yml` (image build, koto
  Docker-like layer; Firecracker itself has no build/YAML) and
  `firecracker.yml` (run VM, Firecracker config schema same-to-same
  vs swagger: machine-config, boot-source, drives,
  network-interfaces, vsock, balloon, entropy, mmds-config+data,
  logger, metrics, cpu-config, pmem, memory-hotplug, serial,
  enclave, device-passthrough) + full jailer section + networks
  plumbing. `koto.yml` legacy alias, deprecation warning, content
  carries over as-is. Unknown keys error in both files.
- Build detail: args/build-args substitution + --build-arg,
  healthcheck/volumes/exposed/stopsignal/labels stored in image
  config, copy mode/chown. No build/image command removed.
- Firewall allowlist (sole koto addition, AI env): canonical
  `networking.firewall.{mode,allow_out,allow_in}`; baked baseline
  in image; host operator may mutate live per-VM
  (`koto network firewall allow|mode|reset`), audited, reset
  restores baked; guest/AI can never mutate.
- UI-ready JSON: status, port ls/inspect, build cache ls,
  cpu-template list/show, firecracker version/info, network audit
  (allowed/blocked/change), inspect/ps networking
  baked/host_override/effective. Group help complete.
- Docs: FIRECRACKER-YML.md, FIRECRACKER-BUILD-YML.md,
  REFERENCES.md (dummie), SECURITY.md perfect-block checklist.


### v1 command-loop closure + canonical networking:
- Audited every command in `docs/koto-cli-docker-v1-release.md`
  against the CLI: **385 leaf/alias commands** — 211
  implemented+tested, 90 implemented-untested (help/no-args
  smoke-probed), 82 blocked-no-KVM (routed+validated, need a
  running VM/Firecracker host to prove), 2 stub-notbuilt
  (`vm vsock listen`, remote `upgrade`), 0 missing. Matrix:
  `docs/COMMANDS.md`; drift guard `commands_test.go` /
  `make commands-check` fails if doc and CLI registry disagree.
- Fixed misrouted no-args paths: `console attach|detach|logs|inspect`,
  `vm config show|diff|export|apply|validate|full`,
  `vm network-interface mac set`, `port <vm>`, `port publish|update`
  validation order.
- **Canonical `networking:` in koto.yml** (simple, full
  services/defaults/networks, compose, apply):
  `mode: deny|allowlist|allow-all` + `allow_out`/`allow_in`.
  Omitted = deny baked into image (apt/apk/pip/DNS fail).
  `allowlist` requires entries; `deny`+lists and
  `allow-all`+`allow_out` are validation errors. `allow-all` =
  explicit user decision, inbound deny, metadata/LAN/loopback
  blocked, baked OPEN + warnings. One simple way only: the old
  pre-networking fields are removed (migration error). Networking
  is baked into the image and **immutable at runtime** — run/
  compose/apply/node-agent cannot change mode or lists (widen,
  narrow, or mode change error; published ports need baked
  `allow_in`/`expose:`). Change flow: edit site/IP list in koto.yml
  -> `koto build -t name:tag .` -> new PolicyDigest -> run anywhere.
  `org.koto.networking.*` OCI labels; `koto images` NETWORKING
  column; examples `networking-{deny,allowlist,allow-all}/`.
- Positioning: koto is a CLI layer over Firecracker (microVM/
  jailer/seccomp/vsock/snapshot) + host Linux (TAP/bridge/nft/DNS),
  not a new VMM/firewall. Firecracker does no traffic filtering;
  koto translates domain allowlists to host DNS + per-VM nft rules.

### BREAKING: deny-default networking baked into every image
- **No baked allow = no access.** Images built/pulled/converted/loaded
  without a `networking:` policy now carry explicit deny-all (in + out)
  in the image record. `apt`/`apk`/`pip`/`npm` updates, DNS, NTP and
  telemetry inside a VM fail until `allow_out` is baked.
  Migration: add `networking: {mode: allowlist, allow_out: [...]}`
  for exactly what the VM may reach (preferred), or
  `networking: {mode: allow-all}` to explicitly open outbound
  (your responsibility; inbound stays deny, metadata/LAN/loopback
  still blocked). Networking is immutable at runtime; change =
  edit koto.yml and rebuild the image.
- Per-agent images (`examples/ai-agents/`): separate image + baked
  allowlist per agent type (PyPI-only, crates-only, npm-only, ...).
  Policy travels via save/load, OCI export/import, push/pull;
  tamper-evident PolicyDigest; baked `profile: ai-agent` enforced
  at run (jailer fail-closed, no -p, TTL).
- Scale: capacity admission + `koto host capacity`, Prometheus
  `koto metrics prometheus`, replicas (same-policy) in
  run/apply/compose, scheduler primitives, heartbeat capacity.
- Security: per-VM jailer UID/GID, lifecycle flock, PID identity
  before kill, snapshot path validation, MMDS disable_host_get
  default, inspect secret redaction, build-step host-network warning.
- Docs: `docs/SECURITY.md`, `docs/SCALE.md`, `docs/RELEASE-v1-beta.md`.

## v1.0.0-beta — Docker-style CLI for Firecracker `v1.19.0` (not GA; KVM verification in progress)

### Highlights
- **Single Static Go Binary + Slim Guest Init (`koto` / `/sbin/init`)**: Zero runtime dependencies outside standard Linux tools (`firecracker`, `jailer`, `ip`, `nft`, `mksquashfs`, `mkfs.ext4`). Invoking `koto` as `/sbin/init` (or PID 1) boots the embedded virtio-vsock guest /sbin/init directly.
- **YAML-Only MicroVM Image Builder (`koto build`) & Exclusive OCI/Docker Converter (`koto convert`)**:
  - Supports **Simple Docker-like `koto.yml`** and **Full `koto: 1`** manifests (strictly rejecting `Dockerfile`).
  - Packs read-only `squashfs` (`zstd|gzip|xz|lz4`) or writable `ext4` rootfs with paired `vmlinux` kernels.
  - Converts exclusive OCI layouts (`oci-dir:`, `oci-archive:`, `oci://`), Docker `docker save` tarballs (`docker-archive:`, `docker://`), or `koto.yml` / GitHub repositories (`#ref:subdir`).
  - `koto run` hydrates unset VM, network, storage, and security defaults from `koto.yml` while CLI flags always override, and runs cleanly from pure CLI flags without any YAML file.
- **Defense-in-Depth Isolation**:
  - **Jailer + Seccomp**: Per-VM jailer chroot staging, UID/GID drop, PID namespace isolation, resource limits, cgroups v2, and Firecracker seccomp profiles (`advanced` | `basic` | `off` | `.json`/`.bpf`). The jailer is on by default for new VMs when a usable `jailer` binary is present, with a warned fallback to unjailed Firecracker when it is missing/unusable (`koto doctor` warns too); `--no-jailer` / `jailer: false` opts out, explicit `--jailer` fails closed, and existing VM records are unchanged.
  - **Localhost-Isolated Networking by Default**: Blocks guest access to host `127.0.0.0/8` and host-local sockets (`fib daddr type local`), exposes **zero ports** unless explicitly published (`-p`), and enforces outbound (`nat` | `none` | `restricted` with CIDR:port rules), inbound (`deny` | `allow`), and custom DNS resolvers.
- **Firecracker `v1.19.0` Coverage**:
  - Built-in (`None`, `C3`, `T2`, `T2S`, `T2CL`, `T2A`, `V1N1`) and custom `/cpu-config` templates (`koto cpu-template init|show|validate`).
  - Typed Firecracker Unix-socket client for `/machine-config` (`pcie_hotplug_ports`, `huge_pages`, `track_dirty_pages`), `/pmem`, `/device-passthrough`, `/enclave`, `/hotplug/memory`, `/balloon/hinting`, `/mmds`, `/snapshot/*` (`SharedMemfd`, `clock_realtime`, diff snapshots).
  - Storage volumes (`ext4`, `squashfs`, `raw` with `--seed` & `--label`) and guest `tmpfs` (`size=`, `mode=`).
- **Companion Registry (`koto-registry`)**: Standalone pure-Go OCI Distribution v2 server with a pluggable `engine.StorageEngine` interface and embedded WAL/CAS engine.

## v0.15.0 — Firecracker `v1.19.0` Preview
- Typed Swagger/OpenAPI structs, `koto: 1` manifest parser, `apply`/`diff`/`delete`/`get`, PCIe hotplug, pmem, VFIO passthrough, memory hotplug, and SharedMemfd snapshots.

## v0.1.0 — Initial Prototype
- Core VM lifecycle, initial squashfs packing, guest vsock agent, bridge + nftables NAT, and ext4 volumes.

## Unreleased — diagnose, hibernation, logic core (celld lessons, CLI-sized)

- `koto diagnose [--json] [--bucket s3://bucket/prefix]`: doctor host
  checks (now incl. cgroup v2 + seccomp) plus an S3 conditional-write
  probe — create-if-absent and CAS must reject stale writes (412) or
  the store is flagged UNSAFE for fleet ownership. Probe key cleaned up.
- `koto vm hibernate NAME` / `koto vm wake NAME`: snapshot (label
  `hibernate`, replaced each time) + stop releases guest RAM; wake
  restores and resumes. State `hibernated` in `ps`/`inspect`, excluded
  from capacity accounting. Manual only — no idle daemon, no
  wake-on-request proxy (koto-central scope).
- `internal/logic`: pure admission/placement/shedding decisions with a
  seeded simulation test (crash/partition/clock-drift) proving capacity,
  one-owner and never-shed-active invariants without KVM.
