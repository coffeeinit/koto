# Koto v1.0.0-beta

Docker-style CLI for Firecracker v1.19.0 microVMs. Single-host beta, not GA.

- One `firecracker.yml`: official FullVmConfiguration plus exactly
  two extras — `build:` (ext4/squashfs) and `networking.firewall:`
  (host nft allowlist, deny by default, baked into the image).
- Guest boots its own `/sbin/init`, kernel `/var/koto/vmlinux`.
  No guest/node agent, no exec/cp/port DNAT: ssh/scp
  `root@<vm-ip>` yourself, guest IP subject to baked `allow_in`.
  stats/top/health/debug are host-side.
- Core surface: build/run/create/ps/start/stop/restart/kill/pause/
  unpause/wait/rm/rename/logs/inspect/stats/top/update, image,
  volume, network ls/inspect/prune/firewall, snapshot,
  system df/prune/info, version/doctor/help/completion, plus
  jailer/firecracker/cpu-template/snapshot-editor wrappers.
  Removed commands clear-error (see docs/COMMANDS.md).
- Build only from explicit firecracker.yml, trusted host chroot
  steps; no packer/autobuild/builder microVM/Dockerfile.
- Host DNS filter (domain allowlists) fails closed, never open.

Install: see docs/INSTALL.md. Known limit: single host, no
scheduler/cluster.
