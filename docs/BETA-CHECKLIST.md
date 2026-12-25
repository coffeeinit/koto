# Koto beta checklist (v1.0.0-beta.4)

Run on a real KVM host before tagging. One script, summary only:

```bash
go vet ./...
go test -p 1 ./...
bash scripts/test-all.sh --full   # real VMs; needs root + KVM + firecracker
koto doctor
koto version                      # 1.0.0-beta.4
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
- [ ] Volume persists across stop/start; network ls/inspect/prune/firewall;
      system df/prune/info; snapshot create/restore.
- [ ] `koto exec/cp VM` clear-error removed; `ssh root@<vm-ip>` yourself works on ssh-alpine. `koto stats/top/health/debug VM` host-side.
- [ ] No `-p`/DNAT (`koto port` clear-errors); guest reachable at
      its IP only per baked networking.firewall allow_in.
- [ ] Removed surface clear-errors: compose/apply/checkpoint/
      container/events/diff/commit/preset/profile/os/diagnose/
      node/host/install/uninstall/upgrade/metrics prometheus.
- [ ] Packer/autobuild clear-errors; build only from firecracker.yml
      (trusted chroot steps).
