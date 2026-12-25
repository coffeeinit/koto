# Koto commands

Core surface only. `koto help` lists core first, advanced
Firecracker wrappers last; `koto help <command>` has flags.
One `firecracker.yml`: official Firecracker config + `build:`
(ext4/squashfs) + `networking.firewall:`. No guest agent, no
exec/cp, no host port publishing/DNAT: ssh/scp `root@<vm-ip>`
yourself (default user root, change in image/sshd), reachability
is baked `networking.firewall` `allow_in` (edit + rebuild).

## Core

| Area | Commands |
|---|---|
| Build/run | `build -f firecracker.yml .`, `run`, `create`, `ps`, `start`, `stop`, `restart`, `kill`, `pause`, `unpause`, `wait`, `rm`, `rename`, `logs`, `inspect`, `stats`, `top`, `update` |
| Images | `image ls\|inspect\|verify\|tag\|rm\|history\|export\|import\|save\|load\|prune\|convert\|pull`, `images`, `pull`, `convert`, `tag`, `rmi`, `save`, `load`, `export`, `import`, `history` |
| Storage/network | `volume create\|ls\|inspect\|attach\|detach\|resize\|clone\|snapshot\|backup\|restore\|check\|format\|usage\|prune\|rm`, `network ls\|inspect\|prune\|firewall\|audit` |
| Snapshots/system | `snapshot create\|ls\|inspect\|restore\|export\|import\|prune\|rm`, `system df\|prune\|info` |
| Host | `version`, `doctor`, `help`, `completion`, `init`, `info`, `status`, `security check`, `kernel ls\|inspect\|verify`, `metrics host\|firecracker VM`, `health`, `debug`, `attach`, `console` |

Volumes: explicit named volume preferred (`koto run -v VOLUME:/data
IMAGE`, persistent drive). A host folder `-v /host/dir:/data` is
snapshot-packed into a drive at VM start, not a live mount: later
host edits are invisible and guest writes do not come back.
`--writable-overlay VOLUME` puts squashfs-root writes in that
explicit ext4 volume. Labels are host-only record metadata.

Run flags with no guest effect clear-error (bake into image or
MMDS, then rebuild): COMMAND, `-e/--env`, `--env-file`,
`-u/--user`, `-w/--workdir`, `--entrypoint`, `--tmpfs`,
`--hostname`, `--stop-signal`, `--dns`, and `-p` (no DNAT).

## Advanced Firecracker wrappers

`vm <verb>` (machine-config, cpu-config, boot-source, drive, pmem,
balloon, entropy, serial, logger, enclave, device-passthrough,
mmds, network-interface, vsock, api, action, config,
instance-info), `jailer`, `firecracker`, `cpu-template`,
`snapshot-editor`, `build cache ls|prune`, `builder prune`.

Vsock is the official Firecracker device only (your own guest app
protocol); koto ships no vsock agent and no fixed guest CID service.

## Removed (clear error, never silent no-op)

`exec`, `cp`, `agent`, `port`, `port-forward`, `compose`, `up`,
`down`, `apply`, `delete`, `get`, `diff`, `commit`, `checkpoint`,
`container`, `events`, `preset`, `profile`, `os`, `diagnose`,
`node`, `host`, `install`, `uninstall`, `upgrade`,
`metrics prometheus|node`, `security profile`,
`kernel add|install|use|rm`, `network create|connect|...`,
`system status|start|stop|restart|logs`, packer/autobuild
(`--builder packer`, `--plan`).
