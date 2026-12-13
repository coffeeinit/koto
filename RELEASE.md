# koto 0.1.0 (preview)

Runs Firecracker microVMs on one Linux host with KVM.

## Works
- VMs: run, create, start, stop, restart, kill, rm, ps, logs, exec, cp, stats, top, inspect
- Images: build from a Dockerfile (buildah), os pull, images, rmi, tag, push, pull
- Volumes: create, attach, detach, ls, inspect, resize, clone, check
- Networks: VM IP addresses, published ports (-p), 127.0.0.1 forwarding
- Tested with PostgreSQL 16, Redis 7 and nginx (alpine)

## Release scope

This is a **0.1.0 preview**, not a complete implementation of every command in
the Docker-style v1 release reference. Core single-host VM lifecycle is
implemented. Remaining reference commands are either routed to a clear
`exit 2 / not built` response or are state-only or host-level placeholders
until pinned Firecracker v1.18.0 behavior is verified.

## Not built yet (exit code 2)
- koto up / koto down (koto.yml)
- koto replica and scaling
- koto convert
- Build from a GitHub URL
- Health probes, secrets, cron, jobs, services

## Requirements
- Linux with /dev/kvm
- Firecracker v1.18.0
- Uncompressed x86_64 vmlinux kernel
- skopeo, umoci, squashfs-tools, nftables, iproute2, e2fsprogs, buildah

## Known issues
- Firecracker prints "Net: The device is not yet activated". It is harmless.
- VMs do not restart after a host reboot.
