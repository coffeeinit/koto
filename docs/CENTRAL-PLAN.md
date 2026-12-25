# Koto Central — future plan only, not built

Status: plan only. No central code in this release. Build starts
only when Jana says start + name. Koto CLI revamp first.

## Decision

- Central lives later in this same koto repo, same release train.
- VueJS UI in same koto. Central alone for now, because koto was
  reduced/simpler: one translator core, central is a view over it.
- Move/build central here later, not a separate product first.

## Shape

```
browser -> Vue UI (embedded or served by central)
        -> central host API (same repo, optional process)
        -> koto state store + Firecracker Unix socket translator
        -> jailer -> firecracker -> microVM
guest: own /sbin/init, SSH/SCP by user, no guest agent ever
```

- Central is optional. CLI stays daemonless and fully works
  without central. Central must not break daemonless CLI:
  no required daemon, no state format lock-in, CLI and central
  read/write same per-VM records safely (locking/atomic writes).
- Central calls same translator paths as CLI. No second VMM,
  no own device/network/snapshot logic. One owner per state:
  Firecracker owns live VM, koto store owns host records,
  central owns only UI session/auth state.

## Pages

VM list/detail, create from firecracker.yml, start/stop/pause/
resume/snapshot, image build/list, snapshot list/restore,
network + firewall allowlist view/edit (baked policy shown,
runtime widening never silent), logs (logger + serial files),
metrics (Firecracker metrics JSON), doctor/host, settings.
Exec/cp terminal: not planned. Show SSH/SCP hint only.

## Security

- Auth required before any mutating API. Localhost bind default,
  explicit flag + TLS/reverse-proxy guidance for remote.
- Least privilege: central runs unprivileged where possible,
  jailer still drops VM uid/gid, seccomp default stays.
- Firewall policy, snapshot files, MMDS data are sensitive:
  never expose MMDS host GET when disable_host_get set,
  clone/restore warnings shown in UI, audit log of actions.
- CSRF + session cookie hardening, no secrets in UI bundle/logs.

## Build/embed decision later

Decide at start: Vue build embedded via go:embed in koto binary
(single file, larger binary) vs separate central binary in same
repo (cleaner CLI size). Measure binary size + update flow first.
No Node runtime required on host in either option.

## Not yet triggers

Multi-host fleet, scheduler, replicas, Kubernetes-like control:
not central v1. Add only on measured need, recorded here first.
