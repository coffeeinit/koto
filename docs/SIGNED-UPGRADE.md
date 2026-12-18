# Signed upgrade channel — design stub (NOT implemented)

Status: **design only. There is no signed release channel, no signing
key, and no remote download code in koto today.** This document exists
so the gap is explicit and the eventual implementation has agreed
requirements to meet, instead of a download feature bolted on later.

## What exists today (honest baseline)

- `koto upgrade --check` reports the running/installed versions and
  says the remote check is not built.
- `koto upgrade --from PATH` installs a **local** binary the operator
  already has, after a version comparison (downgrades need `--force`).
  It does **not** verify a signature or checksum of that binary — the
  operator is responsible for trusting the file they pass.
- Plain `koto upgrade` exits 2: koto will not download binaries.
- `install.sh` downloads Firecracker/jailer and the guest `vmlinux`
  with **pinned sha256** checks baked into the script. That protects
  those third-party artifacts; it is not a koto self-upgrade channel.
- Release tarballs publish `SHA256SUMS` next to the artifacts. A
  checksum file served from the same place as the tarball detects
  corruption, not a compromised release host — it is not a signature.

## Threat model for a future channel

`koto` runs as root and controls microVMs, networking (bridge/TAP/
nftables) and `/var/lib/koto`. A malicious or substituted upgrade
binary is therefore a full host compromise. The channel must defend
against, at minimum:

1. Compromised/mirrored download host or CDN serving altered binaries.
2. Network attacker (even with TLS: mis-issued certs, captive
   portals, operator-configured mirrors).
3. Rollback: serving an old, validly signed but vulnerable release.
4. Partial/interrupted download leaving a half-installed binary.
5. Signing-key compromise (blast radius, rotation, revocation).

Out of scope: a host that is already root-compromised, and building
from source (operators who build from source need no channel).

## Proposed design (to be decided before any code)

### Signed manifest, not signed binaries alone

The release process publishes a small manifest, signed offline:

```json
{
  "version": "1.1.0",
  "released": "2027-01-01T00:00:00Z",
  "expires": "2027-07-01T00:00:00Z",
  "min_upgrade_from": "1.0.0",
  "artifacts": [
    {"name": "koto",      "os": "linux", "arch": "amd64",
     "url": "https://…/koto-1.1.0-linux-amd64.tar.gz",
     "sha256": "…", "size": 12345678},
    {"name": "koto-init", "os": "linux", "arch": "amd64",
     "url": "https://…/koto-init-1.1.0-linux-amd64.tar.gz",
     "sha256": "…", "size": 2345678}
  ]
}
```

- The manifest signature is verified against a public key **embedded
  in the running binary** before anything is downloaded. Artifact
  sha256/size from the verified manifest are checked after download,
  before anything is executed or installed.
- `expires` bounds replay of an old manifest; `min_upgrade_from` plus
  "never install a version older than the running one without
  `--force`" bounds rollback. A monotonic release counter is an open
  alternative to compare.
- `koto` and `koto-init` upgrade together from the same manifest so
  host CLI and guest PID 1 never skew silently.

### Signature scheme — decision needed

Candidates, none chosen yet:

- **Ed25519 with an offline release key** (minisign-style): simple,
  zero-dependency verification in Go stdlib (`crypto/ed25519`), key
  kept off CI. Rotation = ship a release signed by the old key that
  embeds the new key; revocation after compromise is the hard part.
- **Sigstore/cosign keyless**: no long-lived key, but adds a
  transparency-log/identity dependency and verification weight to a
  deliberately slim, zero-dependency binary.
- **Threshold/offline multi-signer**: strongest, most operational
  burden for a single-maintainer project.

Whichever is chosen, the private key must never live in CI or the
repo, and the public key fingerprint must be published in more than
one place (repo + release notes) so operators can cross-check.

### Install procedure

1. Fetch manifest + signature over HTTPS from the configured channel
   (default: none configured until this ships; a mirror URL may be
   operator-set, but the signature check is not optional).
2. Verify signature, expiry, version monotonicity.
3. Download artifacts to a temp dir on the same filesystem as the
   prefix; verify sha256 + size; never execute the new binary before
   verification (not even `--version` — version comes from the
   manifest).
4. Install atomically (rename over the old binary, keep the previous
   one as `koto.prev`), then run `koto doctor` with the new binary;
   on failure, restore `koto.prev` and report.
5. Running VMs are not restarted by an upgrade; the new CLI must keep
   reading existing VM/image records (record-format compatibility is
   a release gate, as today).

### Failure behaviour

Every verification failure is a hard stop with a specific error
(signature invalid / manifest expired / checksum mismatch / rollback
refused), exit code 4 (host) or 5, and no partial state. There is no
`--skip-verify` flag; `--from PATH` remains the explicit,
operator-trusted local path and keeps saying so.

## Open questions

- Scheme choice above, and who holds the key(s) / succession plan.
- Channel hosting (GitHub releases vs own host) and mirror policy.
- Update cadence / `--check` frequency; koto has no daemon, so checks
  are operator-invoked only — no background phone-home.
- Whether Firecracker/kernel updates join the same manifest or stay
  pinned in `install.sh`.
- Downgrade/rollback UX beyond `--force` + `koto.prev`.

## Acceptance criteria before this doc loses the stub label

- [ ] Scheme + key custody decided and recorded here.
- [ ] Manifest format frozen; test vectors (valid, tampered, expired,
      rollback, wrong-arch) in unit tests with a test key.
- [ ] `koto upgrade` (remote) verifies before download-exec, installs
      atomically, rolls back on doctor failure — proven in tests with
      a local fake channel, no network.
- [ ] Key rotation rehearsed: a release signed by key A embeds key B,
      next release signed by B verifies on both.
- [ ] Docs (`INSTALL.md`, README, help text) updated in the same
      change; until then they must keep saying no signed channel.
