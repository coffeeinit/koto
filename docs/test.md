# Koto test checklist

One script, summary only; fix, rerun the same script.

```bash
go vet ./...
go test -p 1 ./...
koto doctor   # KVM, firecracker/jailer, ip/nft, mksquashfs/unsquashfs,
              # mkfs.ext4/resize2fs/debugfs, kernel, disk
```

KVM host (root + Firecracker v1.19.0):

- [ ] `koto init` firecracker.yml builds and runs; logs/ps/inspect.
- [ ] Little config and full official config parse/boot.
- [ ] Squashfs + ext4 image build; volume persists across stop/start.
- [ ] networking.firewall deny: no in/out. Allowlist domain resolves
      via host DNS filter; non-allowlisted refused + audited.
      Allow-all only when explicitly baked.
- [ ] No `-p`/DNAT: guest reachable at its IP only per baked
      `allow_in`; `koto port`/`port-forward` clear-error.
- [ ] `exec`/`cp`/`agent` clear-error; ssh/scp `root@<vm-ip>` works
      on examples/ssh-alpine; stats/top/health/debug host-side.
- [ ] Snapshot create/restore; system df/prune/info.
- [ ] Removed surface clear-errors: compose/apply/checkpoint/
      container/events/diff/commit/preset/profile/os/diagnose/
      node/host/install/uninstall/upgrade/metrics prometheus.
- [ ] Run COMMAND/--env/--user/--workdir/--entrypoint/--tmpfs/
      --hostname/--stop-signal clear-error (bake/MMDS guidance).
