# Koto beta checklist (v1.0.0-beta.3)

Run on a real KVM host before tagging. One script, summary only:

```bash
go vet ./...
go test -p 1 ./...
bash scripts/test-all.sh --full   # real VMs; needs root + KVM + firecracker
koto doctor
koto version                      # 1.0.0-beta.3
```

Manual spot checks:

- [ ] `koto init` writes one firecracker.yml that builds and runs.
- [ ] Little config (build + machine-config + boot-source + drives
      + network-interfaces + networking.firewall deny) boots.
- [ ] Full official config (all FullVmConfiguration keys) parses.
- [ ] Build python image squashfs + ext4; run, logs, ps, inspect.
- [ ] Domain allowlist (e.g. pypi.org:443) resolves via DNS filter;
      non-allowlisted name refused + audited; IP-only allowlist and
      deny runs print no DNS daemon warning.
- [ ] Volume persists across stop/start; network create/inspect/rm;
      system df/prune; snapshot create/restore.
- [ ] `koto exec/cp VM` clear-error removed; `ssh root@<vm-ip>` yourself works on ssh-alpine. `koto stats/top/health/debug VM` host-side.
- [ ] Published port `-p 127.0.0.1:8080:80` reachable only with
      baked allow_in for it.
