<p align="center">
  <a href="https://github.com/coffeeinit/koto/actions">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/ci/coffeeinit/koto.svg?variant=secondary&size=sm&mode=dark" />
      <img alt="CI status" src="https://shieldcn.dev/github/ci/coffeeinit/koto.svg?variant=secondary&size=sm&mode=light" />
    </picture>
  </a>
  <a href="https://github.com/coffeeinit/koto/releases">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/release/coffeeinit/koto.svg?variant=secondary&size=sm&mode=dark" />
      <img alt="Latest release" src="https://shieldcn.dev/github/release/coffeeinit/koto.svg?variant=secondary&size=sm&mode=light" />
    </picture>
  </a>
  <a href="https://github.com/coffeeinit/koto">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/license/coffeeinit/koto.svg?variant=secondary&size=sm&mode=dark" />
      <img alt="License" src="https://shieldcn.dev/github/license/coffeeinit/koto.svg?variant=secondary&size=sm&mode=light" />
    </picture>
  </a>
  <a href="https://github.com/coffeeinit/koto/stargazers">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/stars/coffeeinit/koto.svg?variant=secondary&size=sm&mode=dark" />
      <img alt="GitHub stars" src="https://shieldcn.dev/github/stars/coffeeinit/koto.svg?variant=secondary&size=sm&mode=light" />
    </picture>
  </a>
  <a href="https://github.com/coffeeinit/koto/commits/main">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://shieldcn.dev/github/last-commit/coffeeinit/koto.svg?variant=secondary&size=sm&mode=dark" />
      <img alt="Last commit" src="https://shieldcn.dev/github/last-commit/coffeeinit/koto.svg?variant=secondary&size=sm&mode=light" />
    </picture>
  </a>
</p>

<img width="1660" height="365" alt="koto-banner-dark" src="https://github.com/user-attachments/assets/bb1e6d07-3d16-4c94-ad36-365d6da8de40" />

<h3 align="center">Docker-style commands for Firecracker microVMs.<br/>One binary. One Linux host. No daemon.</h3>

<p align="center">
  <a href="https://coffeeinit.github.io/koto/">Website</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#commands">Commands</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#roadmap">Roadmap</a>
</p>

> **Status: 0.1.0 preview.** The core single-host runtime works. Some commands from the v1 reference are not built yet; they exit with code `2` and a clear message. See [Not built yet](#not-built-yet).

## Why koto

Containers share the host kernel. MicroVMs do not. koto gives you the hardware isolation of [Firecracker](https://github.com/firecracker-microvm/firecracker) with the commands you already know from Docker.

- **Familiar.** `run`, `ps`, `logs`, `exec`, `cp`, `stats`, `volume`, `network`, `build`.
- **Isolated.** Every workload gets its own kernel, read-only root and virtual disks.
- **Small.** One static binary. No server process, no cluster, nothing to keep running.
- **Persistent.** ext4 volumes keep your data when a VM is removed.

## Quick start

**1. Check your host**

```bash
sudo koto doctor
```

**2. Build and install** (the binary must be static: it also runs as PID 1 inside each VM)

```bash
CGO_ENABLED=0 go build -o koto .
sudo install -m 0755 koto /usr/local/bin/koto
```

**3. Install a kernel**

```bash
sudo koto kernel install default --file ./vmlinux --version 6.1
sudo koto kernel use default
sudo koto kernel verify default
```

**4. Run your first microVM**

```bash
sudo koto os pull alpine:3.20
sudo koto run --rm os/alpine:3.20 echo "hello from a microVM"
```

## Requirements

| Need | Details |
|---|---|
| Host | Linux with `/dev/kvm`, x86_64 |
| Firecracker | v1.18.0 |
| Kernel | Uncompressed x86_64 `vmlinux` (ELF) |
| Networking and disks | `iproute2`, `nftables`, `e2fsprogs` |
| Images | `skopeo`, `umoci`, `squashfs-tools` |
| Builds | `buildah` (only for `koto build`) |

Tested with PostgreSQL 16, Redis 7, nginx (alpine) and Alpine Linux 3.20.

## Guides

<details>
<summary><b>Run a server</b></summary>

```bash
sudo koto run -d --name web --memory 128 -p 8080:80 nginx:alpine
curl http://127.0.0.1:8080/
sudo koto exec web nginx -v
sudo koto logs web
```

</details>

<details>
<summary><b>Build an image from a Dockerfile</b></summary>

Write the full image name in `FROM`:

```dockerfile
FROM docker.io/library/redis:7-alpine
```

Then build it:

```bash
sudo koto build -t redis:7 ./myimage
```

</details>

<details>
<summary><b>Keep data with volumes</b></summary>

```bash
sudo koto volume create --size 1g pgdata
sudo koto run -d --name db --memory 512 \
  --tmpfs /dev/shm:size=128m \
  -e PGDATA=/var/lib/postgresql/data/pgdata \
  -v pgdata:/var/lib/postgresql/data \
  -p 5432:5432 pg:16
```

Some databases refuse a data folder that holds `lost+found`. Point `PGDATA` at a subfolder with `-e`, as above.

</details>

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

These commands exit with code `2` and a message:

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

## How it works

```text
 host                                    microVM (Firecracker)
+-------------------------+             +--------------------------------+
| koto  (CLI, no daemon)  |   vsock     | /koto-init  (PID 1)            |
|   images, volumes, nets |<----------->|   mounts disks, runs command   |
|   state in KOTO_HOME    |   port 5000 |   agent: exec, cp, stats       |
+-------------------------+             +--------------------------------+
        |                                  |  vda  read-only squashfs root
        |  10.44.0.0/16 bridge, nftables   |  vdb  config disk
        +----------------------------------+  vdc+ ext4 volumes
```

- The root file system is a read-only squashfs image.
- Writable data lives on ext4 volumes. Each volume is a separate disk for the VM.
- A small config disk gives the VM its command, user, environment and mounts.
- `/koto-init` runs as PID 1. It mounts the disks, starts a vsock agent on port 5000 and runs your command.
- `exec`, `cp` and `stats` talk to that agent.
- Each VM gets its own IP on `10.44.0.0/16`. `-p host:guest` publishes a port on the host.

## Configuration

| Variable | Meaning |
|---|---|
| `KOTO_HOME` | State folder. Default `/var/lib/koto` |
| `KOTO_KERNEL` | Path to the `vmlinux` kernel |
| `KOTO_TOKEN` | Registry token |
| `KOTO_REGISTRY` | Default registry host |

| Exit code | Meaning |
|---|---|
| 0 | ok |
| 1 | failed |
| 2 | usage error, or not built yet |
| 3 | not found |
| 4 | host problem |
| 5 | build failed |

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

## Docs

- [Docker-style command list (v1)](koto-cli-docker-v1-release.md)
- [Kubernetes-style command list (v2)](koto-cli-kubernetes-v2-release.md)
- [Release notes](RELEASE.md)

## Contributing

Issues and pull requests are welcome. Run `go test ./...` before you open a PR, and run `sudo koto doctor` first if you hit a host problem.

## License

MIT 