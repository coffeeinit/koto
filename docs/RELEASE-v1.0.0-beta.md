# Koto v1.0.0-beta.2

Docker-style CLI for Firecracker v1.19.0 microVMs. Single-host beta, not GA.

## What is in it

- One `firecracker.yml`: official Firecracker FullVmConfiguration
  same-to-same, plus exactly two koto extras — `build:`
  (ext4/squashfs image builder) and `networking.firewall:` (host
  nft allowlist, deny by default, baked into the image,
  host-operator mutable live per VM, guest can never change it).
- Guest boots its own `/sbin/init` (or `boot_args init=`), kernel
  `/var/koto/vmlinux`. No koto-init, guestagent, compose schema,
  central/node agent, or koto registry. Public registry pull
  (docker.io/ghcr.io/…) works; push/login/search do not exist.
- Full Docker-v1 command surface host-side: build/import/pull,
  run/create/ps/start/stop/restart/wait/rename/attach/console/
  logs/inspect/update/port/commit/diff/events, image/volume/
  network/snapshot/checkpoint/system/metrics/security/preset/
  profile/compose/apply/delete/get/init/install/uninstall/upgrade
  and the vm/firecracker/jailer/kernel/cpu-template groups.
  Compose/apply map to the one firecracker.yml VM.
- Only guest-agent verbs (`exec`/`cp`/`stats`/`top`/`health`/
  `debug`/`agent`) cannot work without a guest agent and exit with
  a clear error; use SSH or `koto console attach`/`koto logs`.
- DNS filter daemon (domain allowlists / allow-all) starts
  reliably; deny and IP-only allowlists need no daemon and do not
  warn. DNS fails closed, never open.

## Install

See INSTALL.md in this tarball. Requires a Linux KVM host,
Firecracker v1.19.0 (+ jailer), nftables, iproute2, mkfs.ext4,
and mksquashfs for squashfs images.

## Known limits

- Single host; no scheduler/cluster/central.
- Env/command/entrypoint/user/workdir/tmpfs are recorded on the VM
  and shown in inspect; guest `/sbin/init`/fstab applies them —
  there is no host injection into the guest.
