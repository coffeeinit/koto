# Installing and running koto

Docker-style CLI for Firecracker v1.19.0 microVMs. One binary, one
machine, no daemon, no guest agent: guest boots its own `/sbin/init`,
you ssh/scp `root@<vm-ip>` yourself (default user root, change in
image/sshd). One `firecracker.yml`: official Firecracker config +
`build:` (ext4/squashfs) + `networking.firewall:`.

## Requirements (host)

- Linux x86_64 or aarch64 with KVM (`/dev/kvm` read/write).
- `firecracker` v1.19.0 and `jailer` on `PATH`.
- Shared guest `vmlinux` at `/var/koto/vmlinux` (install.sh fetches
  the pinned official CI kernel; `KOTO_KERNEL` overrides).
- Host tools `koto doctor` requires: `ip`, `nft`, `mksquashfs`,
  `unsquashfs`, `mkfs.ext4`, `resize2fs`, `debugfs`.
- Root/sudo for TAP/bridge/nft firewall and jailer operations.

## Install

```bash
git clone https://github.com/coffeeinit/koto.git && cd koto
sudo ./install.sh            # checks host, installs firecracker+jailer
                             # v1.19.0 + koto + shared vmlinux, runs doctor
./install.sh --dry-run       # print actions, change nothing
sudo ./install.sh --uninstall          # remove binaries, keep state
sudo ./install.sh --uninstall --purge  # also delete state
```

`koto install|uninstall|upgrade` are removed (clear error): use
`install.sh`. From source: `make koto-full`, then install
`bin/koto` atomically (temp + rename; plain cp onto a running
binary fails "Text file busy"), then `koto doctor`.

## First run

```bash
koto doctor
koto init --simple                 # starter firecracker.yml
koto build -f firecracker.yml .
koto run -d -f firecracker.yml --name web IMAGE
koto ps                            # guest IP
koto logs web
ssh root@<vm-ip>                   # if the image runs sshd
koto stop web && koto rm web
```

Build is explicit `firecracker.yml` only — no packer/autobuild, no
Dockerfile. Build steps run in a trusted host chroot (host kernel
and network; trusted recipes only). Networking is baked
`networking.firewall` (deny by default); no host ports are
published and there is no DNAT — reach the guest at its IP per
baked `allow_in`, edit + rebuild to change.

## State

`$KOTO_HOME` (default `/var/lib/koto`, mode 0700): images, VMs
(`vms/<name>/api.sock` Firecracker API, console/metrics logs),
volumes, networks, kernels, tmp. Vsock, when configured in
firecracker.yml, is the official Firecracker device for your own
guest app protocol only — koto ships no vsock agent.

## Like Docker, and not

Same lifecycle shapes (`run/ps/logs/stats/top/inspect/start/stop`),
but: microVM with own guest kernel (not shared host kernel), no
daemon, no Dockerfile, no exec/cp (ssh/scp yourself), no compose/
apply, no port publishing, no registry of its own (pull public
registries you name; no push/login/search). See `docs/COMMANDS.md`
for the core surface and removed commands.
