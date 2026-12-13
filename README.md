

<img width="1660" height="365" alt="koto-banner-dark" src="https://github.com/user-attachments/assets/bb1e6d07-3d16-4c94-ad36-365d6da8de40" />

# koto

koto runs Firecracker microVMs on one Linux host. It uses Docker-style commands.

koto is a single binary. It has no cluster and no daemon.

**Status:** 0.1.0 preview. The core single-host runtime is implemented, but
this release does not implement every command in the Docker-style v1 reference.

## What koto does

- Runs a VM from an image with one command.
- Builds an image from a Dockerfile.
- Stores data on ext4 volumes. The data stays when a VM is removed.
- Publishes a VM port on the host with `-p`.
- Gives each VM its own IP address on the `10.44.0.0/16` network.
- Runs commands inside a VM with `exec`.

## Tested with

- PostgreSQL 16
- Redis 7
- nginx (alpine)
- Alpine Linux 3.20 (test image)

## Requirements

- Linux with `/dev/kvm`
- Firecracker v1.18.0
- An uncompressed x86_64 `vmlinux` kernel (ELF)
- `iproute2`, `nftables`, `e2fsprogs`
- `skopeo`, `umoci`, `squashfs-tools`
- `buildah` (only for `koto build`)

Check your host with:

```bash
sudo koto doctor
```

## Install

Build the binary. It must be static, because it also runs as PID 1 inside each VM.

```bash
CGO_ENABLED=0 go build -o koto .
sudo install -m 0755 koto /usr/local/bin/koto
```

## Set up the kernel

```bash
sudo koto kernel install default --file ./vmlinux --version 6.1
sudo koto kernel use default
sudo koto kernel verify default
```

## First run

```bash
sudo koto os pull alpine:3.20
sudo koto run --rm os/alpine:3.20 echo "hello from a microVM"
```

## Run a server

```bash
sudo koto run -d --name web --memory 128 -p 8080:80 nginx:alpine
curl http://127.0.0.1:8080/
```

## Build an image from a Dockerfile

Write the full image name in `FROM`:

```dockerfile
FROM docker.io/library/redis:7-alpine
```

Then build it:

```bash
sudo koto build -t redis:7 ./myimage
```

## Volumes

```bash
sudo koto volume create --size 1g pgdata
sudo koto run -d --name db --memory 512 \
  --tmpfs /dev/shm:size=128m \
  -e PGDATA=/var/lib/postgresql/data/pgdata \
  -v pgdata:/var/lib/postgresql/data \
  -p 5432:5432 pg:16
```

Some databases refuse a data folder that holds `lost+found`. Use a subfolder with `-e`.

## Commands

| Group | Commands | Status |
|---|---|---|
| VMs | `run`, `create`, `start`, `stop`, `restart`, `kill`, `pause`, `unpause`, `wait`, `rm`, `rename` | Works |
| VM tools | `ps`, `logs`, `exec`, `cp`, `stats`, `top`, `inspect`, `events` | Works |
| Images | `build`, `images`, `image inspect/verify/prune`, `tag`, `rmi`, `push`, `pull` | Works |
| Base images | `os pull`, `os ls` | Works |
| Volumes | `volume create/ls/inspect/attach/detach/resize/clone/check/format/rm` | Works |
| Networks | `network create/ls/inspect/connect/disconnect/rm` | Works |
| Snapshots | `snapshot create/ls/restore/rm` | Works, not tested in this release |
| Host | `kernel`, `profile`, `info`, `doctor`, `version`, `security check`, `system df/prune` | Works |
| Registry | `token` | Works |
| Export | `vm export`, `vm import` | Works |
| Compose | `compose up/down/ps/logs` | Works, not tested in this release |

### Not built yet

These commands exit with code 2 and a message:

- `init`, `convert`, `up`, `down`
- `replica`, `deploy`, `rollout`
- `service`, `route`, `secret`, `config`
- `job`, `cron`
- `port`, `registry`
- `ssh`, `attach`, `tunnel`, `metrics`, `diff`, `debug`, `commit`
- `vm update`, `vm console`, `vm clone`
- Build from a GitHub URL
- Health probes (`--liveness`, `--readiness`, `--startup`)
- Network mode `user`

## Exit codes

| Code | Meaning |
|---|---|
| 0 | ok |
| 1 | failed |
| 2 | usage error, or not built yet |
| 3 | not found |
| 4 | host problem |
| 5 | build failed |

## Environment

| Variable | Meaning |
|---|---|
| `KOTO_HOME` | State folder. Default `/var/lib/koto` |
| `KOTO_KERNEL` | Path to the `vmlinux` kernel |
| `KOTO_TOKEN` | Registry token |
| `KOTO_REGISTRY` | Default registry host |

## How it works

- The root file system is a read-only squashfs image.
- Writable data is on ext4 volumes. Each volume is a separate disk for the VM.
- A small config disk gives the VM its command, user, environment, and mounts.
- `/koto-init` runs as PID 1 inside the VM. It mounts the disks, starts a vsock agent on port 5000, and runs your command.
- `exec`, `cp`, and `stats` use the vsock agent.
- State files are in `KOTO_HOME`.

## Known issues

- Firecracker prints `Net: The device is not yet activated`. This is harmless.
- VMs do not start again after a host reboot. Use `koto run` again.
- Only one VM can use a volume at a time, unless the mount is read-only.
- Drives cannot be added to a running VM. Restart the VM after `volume attach`.
- Host folders (`-v ./dir:/path`) are copied into the VM at start. Changes do not go back to the host.

## Roadmap

| Release | Scope |
|---|---|
| 0.2.0 | Build from a GitHub URL, `koto.yml`, `up`, `down`, `convert` |
| 0.3.0 | `replica`, scale, rolling update, rollback, self-heal |
| 0.4.0 | Probes, restart on exit, `system start` |
| 0.5.0 | Services, routes by hostname, secrets, configs |
| 0.6.0 | Jobs, cron, autoscale |
| 1.0.0 | Every command in the reference works, tests, code split into packages |

## License

Add a license before a public release.
