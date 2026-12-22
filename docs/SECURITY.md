# Security model

Status: v1.0.0-beta, single-host, KVM verification pending. Not GA.

## The one rule

**No baked allow = no access.** Every image carries an explicit
networking policy baked in at creation time. No `networking:` block in
`firecracker.yml` means mode deny: deny all inbound and outbound — even `apt update`,
`apk update`, `pip install`, `npm install`, DNS, NTP and telemetry
fail. To reach anything, bake `allow_out` for exactly that host, or
explicitly write `networking: {mode: allow-all}` (below). There is no silent open path:
build, packer, OCI pull, convert and load all stamp a deny policy
into the image record when the source carries none.

## Who provides what

Koto is a CLI layer, not a VMM and not a firewall primitive.
Firecracker provides the microVM, jailer, seccomp, vsock and
snapshots. Host Linux provides TAP/bridge/nftables/DNS. Firecracker
does no traffic filtering and knows no domains. Koto translates the
user's domain `allow_out`/`allow_in` (firecracker.yml, baked into the image)
into host DNS-filter answers + per-VM nftables IP rules, deny by
default, so nobody hand-writes IP firewall rules per VM.

One simple schema only: `networking: {mode: deny|allowlist|allow-all, allow_out, allow_in}`
(simple, full services/defaults/networks, compose, apply). The old
pre-networking fields are removed (migration error). Mode is baked
into the image (`org.koto.networking.mode` label), immutable at
runtime, shown in build/run/inspect output. Change flow: edit the
site/IP list in firecracker.yml -> `koto build -t name:tag .` -> new image
PolicyDigest -> run anywhere, host enforces.

## Guest asks, host says no

Enforcement is **not** in guest code. A Python/Node/app file inside
the VM is never trusted. The host enforces, outside the VM:

- per-VM nftables chains (default drop in + out, rebuilt every start;
  siblings cannot rewrite each other's policy),
- host DNS filter: only allowlisted names are answered, everything
  else is REFUSED; returned IPs are admitted to that VM's nft set,
  port-scoped, with a short TTL,
- always denied: host loopback `127.0.0.0/8`, host-local addresses,
  cloud metadata `169.254.169.254`, LAN/RFC1918 unless allowlisted.

Guest root cannot bypass host nftables. The vsock guest agent has no
network/policy operation (audited: ping, exec, cp, stats, shutdown,
grow-fs only). Node-agent `vm.create` carries no egress/firewall
fields, so it inherits the baked networking and cannot change it.
Networking is immutable at runtime: run/compose/apply/node-agent
attempts to change mode or lists (widen, narrow, or mode change)
error with rebuild guidance. Published ports need baked
`allow_in`/`expose:`. There is no runtime override.

## Policy travels with the image

`allow_out` and `allow_in` are baked into `image.json`
(`Config.Policy`), mirrored to OCI labels `org.koto.networking.mode` /
`org.koto.profile`, and covered by `PolicyDigest` (tamper-evident:
editing `image.json` after transport is detected on load/verify).
Save/load into a fresh `KOTO_HOME`, OCI export/import, and registry
push/pull therefore carry the same policy to another host; a VM
created there inherits exactly its image's networking, and runtime
changes are rejected there too. Per-agent images are the intended pattern: a
python agent image allows only PyPI, a rust agent only crates.io —
see `examples/ai-agents/`. Replicas are only same-policy scaling
within one agent type.

## networking allow-all — your explicit decision

`networking: {mode: allow-all}` in `firecracker.yml` opens **all outbound**. Why: development, unknown
endpoints, debugging. What you give up: exfiltration resistance,
update/telemetry control, per-registry restriction. Still blocked
even with allow-all: host loopback, host-local, metadata
`169.254.169.254`, LAN/RFC1918 unless allowlisted. Inbound stays
deny unless baked `allow_in`/`expose:` permits a published port.
The image is baked `allow-all OPEN`, shown in `koto images`, build +
`koto security check` warn. Example: `examples/dev-open-egress/`
(dev only, your responsibility).

## Build-time network honesty

`packages:`/`run:` steps in `firecracker.yml` execute in a chroot on the
host kernel with **host network and host DNS — not firewalled**.
Build output warns when such steps are present. The baked policy
governs the running VM only. Only build trusted recipes.
Roadmap: builder-VM enforcement of build-step network.

Prefer baking packages at build time and shipping a deny image. If a
running VM must update, bake the repo allowlist, e.g. apk
`dl-cdn.alpinelinux.org:443`; apt `deb.debian.org:80/443` +
`security.debian.org:80/443`; pip `pypi.org:443` +
`files.pythonhosted.org:443`; npm `registry.npmjs.org:443`; crates
`index.crates.io:443` + `static.crates.io:443`.
Example: `examples/package-update/`.

## Isolation layers

- KVM hardware boundary, own guest kernel per VM.
- Firecracker jailer (chroot, UID/GID drop, PID namespace, cgroups)
  on by default when a usable binary exists; explicit `--jailer` and
  `profile: ai-agent` (flag or baked in image) fail closed when the
  jailer is unusable — never silently unjailed. Each VM gets a
  unique jailer UID/GID from 100000, stored in its record, reused on
  restart, freed on rm.
- Seccomp `advanced` by default.
- MMDS: `disable_host_get` defaults on.
- Per-VM lifecycle flock; PID identity verified before kill (a
  recycled PID is not killed); snapshot names/paths validated;
  secret-looking env values redacted in `inspect` by default
  (`--show-secrets` opts in).

## Known gaps (honest)

- Non-profile VMs fall back to unjailed (warned) if jailer missing.
- Build steps: host network (above); chroot builder runs as root
  (host env scrubbed: no KOTO_TOKEN inheritance).
- Node agent to koto-central: https required (http loopback only,
  downgrade redirects refused); no mTLS yet; command idempotency
  and lease/fencing incomplete; Central health is shallow.
- Snapshot clone must reseed RNG/IDs/MAC/IP/vsock — operator care.
- Domain allowlists are L3/L4: URL path is not filtered; CDN IP
  sharing and DNS TTL windows apply.
- Service DNS, rolling updates, load balancing, cross-node overlay:
  not in beta (see `docs/SCALE.md`).
- No release signing/SBOM in CI yet.

## Firewall allowlist: baked baseline + host-operator mutable

Canonical config (firecracker.yml, legacy firecracker.yml alias):

```yaml
networking:
  firewall:
    mode: allowlist   # deny | allowlist | allow-all
    allow_out: ["pypi.org:443"]   # egress
    allow_in: []                  # ingress
```

Firecracker has no allowlist/firewall config (it does not perform
network traffic filtering; docs recommend host firewall rules with
nft). This allowlist is koto's one addition, enforced by host
networking. Baked into the image at build = baseline/default,
travels anywhere. The host operator may mutate the live per-VM
allowlist (`koto network firewall allow add|remove|list <vm>`,
`mode`, `reset`); every change is audited (who/when/old/new),
persisted host-side (0600), reapplied to per-VM nft + DNS filter
immediately, survives VM restart, and `reset` restores the baked
baseline. `allow-all` needs an explicit host flag + warning.

Guest/AI can NEVER mutate: no vsock policy operation, no
Firecracker api.sock access from the guest, and
firecracker.yml/build files inside the guest or workspace are
untrusted data — editing them changes nothing running. Only a
human host build creates a new baseline. Node-agent/compose
cannot widen.

### Perfect-block checklist

- Default deny both ways; no baked allow = no access, including
  apt/apk/pip/npm/DNS updates.
- Host nft per-VM chain outside the guest; guest root cannot
  change it. Siblings cannot rewrite each other's policy.
- DNS filter answers only allowlisted names; others REFUSED and
  audited (`koto network audit --json`, allowed + blocked).
- Direct-IP egress denied unless the IP/CIDR is listed.
- Cloud metadata 169.254.169.254, LAN/RFC1918, host loopback and
  host-local denied unless explicitly allowlisted.
- IPv6: no guest IPv6 route/address is configured; only IPv4
  TAP/bridge/NAT exists, so IPv6 egress has no path.
- DNS-over-HTTPS to an unlisted resolver is denied by IP like any
  other unlisted destination; DoH to an allowlisted domain is
  allowed traffic to that domain (documented limit).
- Allowed-domain CDN IP sharing caveat: admitting a domain admits
  its resolved IPs on the allowed port for the TTL window; other
  sites sharing that CDN IP:port may be reachable. Pin IP/CIDR
  entries where that matters.
- URL entries filter host:port only (L3/L4); URL paths are not
  filtered.
