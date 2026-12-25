# Koto release notes (current)

Target runtime: Firecracker v1.19.0, one Linux host, `/dev/kvm`,
single static `koto` binary. Guest boots its own `/sbin/init`;
no guest/node agent, no exec/cp (ssh/scp `root@<vm-ip>` yourself).

- One `firecracker.yml`: official FullVmConfiguration plus exactly
  two extras — `build:` (ext4/squashfs) and `networking.firewall:`
  (host nft allowlist, deny by default, baked in image).
- Build only from explicit `firecracker.yml`; packages/run steps in
  a trusted host chroot (host kernel/network, trusted recipes
  only). No packer/autobuild, no builder microVM, no Dockerfile.
- Core CLI: build/run/create/ps/start/stop/restart/kill/pause/
  unpause/wait/rm/rename/logs/inspect/stats/top/update, image,
  volume, network ls/inspect/prune/firewall, snapshot,
  system df/prune/info, version/doctor/help/completion, plus
  jailer/firecracker/cpu-template/snapshot-editor wrappers.
- Removed with clear errors: exec/cp/agent/port/port-forward
  (no host DNAT), compose/apply/checkpoint/container/events/
  diff/commit/preset/profile/os/diagnose/node/host/
  install/uninstall/upgrade, metrics prometheus/node,
  security profile CRUD, kernel CRUD.
- See `docs/BETA-CHECKLIST.md` before tagging; `docs/CHANGELOG.md`
  for history.
