# Release v1 beta — feature freeze

Proposed version: **v1.0.0-beta.2** (not tagged; Jana tags/pushes).
Single-host beta. KVM verification pending. Not GA.

## In beta

- Docker-style CLI for Firecracker v1.19.0 microVMs; YAML-only
  `koto.yml`, no Dockerfile; BuildKit-style build output.
- **Deny-default firewall baked into every image** (in + out).
  `firewall: allow_out/allow_in` per image; policy travels with
  save/load, OCI export/import, registry push/pull; tamper-evident
  PolicyDigest; run may narrow, never widen (except explicit
  `--firewall-widen`, logged). Host nft + DNS enforcement outside
  the guest. `egress: nat` only as explicit user decision.
- Distroless bases, `profile: ai-agent` (jailer fail-closed,
  seccomp, TTL, no published ports), per-agent example images.
- Jailer + seccomp defaults, per-VM jailer UID/GID, lifecycle
  locks, PID identity checks, inspect secret redaction.
- Capacity admission, `koto host capacity`, Prometheus metrics,
  replicas (same-policy), scheduler primitives, heartbeat capacity.

## v1 command-loop closure

385 documented leaf/alias commands audited vs CLI: 211
implemented+tested, 90 implemented-untested (smoke-probed),
82 blocked-no-KVM, 2 stub-notbuilt (`vm vsock listen`, remote
`upgrade`), 0 missing. See `docs/COMMANDS.md`; guard:
`make commands-check`. Canonical `networking: {mode:
deny|allowlist|allow-all, allow_out, allow_in}` in koto.yml
(legacy `firewall:`/`egress:` mapped, mixing = error); mode
baked into image + `org.koto.networking.mode` label.
Koto is a CLI layer over Firecracker + host Linux networking,
not a new VMM/firewall primitive.

## Not in beta

Multi-node scheduling/overlay, service DNS, rolling updates, LB,
compose/apply secrets, warm pool/snapshot fork, secrets proxy,
builder-VM network enforcement, node-agent mTLS, release signing.

## GA blockers

1. KVM verification ramp below, on real hardware.
2. Registry push/pull e2e against a real registry.
3. Alpine `packages:` build on an unrestricted network.
4. Squashfs rebuild digest stability (same content, new digest
   breaks rootfs dedup for policy variants).
5. Node-agent transport security (mTLS) if central ships.

## KVM verification checklist (Jana, staged ramp)

```bash
koto doctor && koto host capacity
# 10 -> 100 -> 1000: create, start, exec, stop, rm at each stage
time koto run -d --name t1 --profile ai-agent python-pypi:latest
time koto exec t1 true
# firewall curl matrix per agent type (allowed must pass, others fail)
koto exec py-001 curl -I https://pypi.org        # PASS
koto exec py-001 curl -I https://crates.io       # must FAIL
koto exec rs-001 curl -I https://index.crates.io # PASS
koto exec rs-001 curl -I https://registry.npmjs.org # must FAIL
koto exec py-001 curl -I https://169.254.169.254 # must FAIL always
# apt/apk with no allow must fail; with baked allow_out must pass
koto metrics prometheus | head -50
```

## Known limitations

See `docs/SECURITY.md` (gaps) and `docs/SCALE.md` (ceilings).
Build steps run with host network; trusted recipes only.
