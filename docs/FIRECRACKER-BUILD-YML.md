# firecracker-build.yml — image build only

> **Plain truth:** Firecracker itself has **no build step and no
> YAML**. Upstream Firecracker takes a JSON `--config-file` (or API
> calls) and a **prebuilt ext4 rootfs**; it never builds images.
> `firecracker-build.yml` is therefore a **koto CLI layer** — like
> Docker build for containers, but producing a microVM rootfs
> (squashfs/ext4) instead of an OCI image. It is not a Firecracker
> format. The run file, `firecracker.yml`, is the opposite: its
> `firecracker:` sections mirror the Firecracker Swagger schema
> same-to-same.

One of the two canonical files:

| File | Purpose | Command |
|---|---|---|
| `firecracker-build.yml` | Image build only: rootfs recipe + baked `networking.firewall` baseline | `koto build -f firecracker-build.yml -t name:tag .` |
| `firecracker.yml` | Run VM only: full Firecracker schema, jailer, networks, mutable `networking.firewall` | `koto run -f firecracker.yml` / `koto apply -f firecracker.yml` |

`koto.yml` is the deprecated legacy mixed alias: still accepted
everywhere (one-time warning), discovery order is canonical first
(`firecracker-build.yml` for build, `firecracker.yml` for run),
then `koto.yml`. Unknown keys are an **error** in both files;
run-VM keys in this file error with "move it to firecracker.yml".
Build keys in `firecracker.yml` are accepted as carry-over (old
mixed `koto.yml` content moved as-is still loads there); canonical
placement is this file. `x-*`
extension keys are allowed anywhere. See
[FIRECRACKER-YML.md](FIRECRACKER-YML.md) for the run file.

## Single image (top level)

```yaml
name: py-sandbox            # image name (with tag: -> py-sandbox:latest)
tag: latest
from: alpine:3.20           # base: OCI ref | distroless/* | scratch
format: squashfs            # squashfs | ext4 (rootfs_format: alias)
squashfs_comp: zstd         # zstd | gzip | xz | lz4
size: 512M                  # optional ext4 size
packages: [python3, tini]   # apk packages installed at build
copy:                       # host -> guest files (or "src:dst" strings)
  - src: ./app.py
    dst: /app/app.py
    mode: "0755"            # octal chmod (chmod: alias)
    chown: "1000:1000"      # uid:gid in rootfs
run:                        # shell commands in the rootfs at build
  - "python3 --version"
raw:                        # raw build steps (FROM/COPY/RUN/ENV/...)
  - "RUN echo hi"
steps: []                   # same as raw:
symlinks:
  /init: /sbin/tini
env: {PYTHONUNBUFFERED: "1"}
labels: {team: core}
workdir: /workspace
user: "1000:1000"
entrypoint: ["/entry"]
cmd: ["python3", "/app/app.py"]
exposed: ["8080/tcp"]       # expose: alias; baked image config
stopsignal: SIGTERM         # stop_signal: alias
strip: [/usr/share/doc]     # paths removed from rootfs
keep: []                    # paths kept when stripping
args:                       # build args (build_args: alias), defaults
  TAG: "3.20"               # ${TAG}/$TAG substituted in from/copy/run/env
  APP: myapp                # override: koto build --build-arg TAG=3.21
profile: ai-agent           # optional preset (deny/jailer/seccomp defaults)
volumes: [/data]            # guest paths declared as volumes (image config)
healthcheck:                # baked into image config, shown by inspect
  test: ["CMD", "curl", "-f", "http://localhost/"]
  interval: 30s             # also: timeout, start_period, retries
                            # or plain string: healthcheck: "curl -f http://localhost/"
kernel: vmlinux-6.1         # optional kernel name recorded with image
context: .                  # build context dir
networking:                 # THE one koto addition: firewall allowlist
  firewall:                 # baseline baked into the image, immutable
    mode: allowlist         # deny (default) | allowlist | allow-all
    allow_out: ["pypi.org:443", "files.pythonhosted.org:443"]
    allow_in: []
```

`koto apply -f firecracker.yml` builds from this file
automatically when the run file's image is missing locally (see
[FIRECRACKER-YML.md](FIRECRACKER-YML.md)); manual build stays
available. `koto build -t name:tag .` (no `-f`) discovers
`firecracker-build.yml` first, then legacy `koto.yml`.
No Dockerfile, ever: YAML recipe or koto's zero-config packer.

## Multiple images (`images:` map)

```yaml
koto: 1
name: ai-agents
images:
  python-pypi:
    from: distroless/python3
    format: squashfs
    cmd: ["python3", "-c", "print(1)"]
    profile: ai-agent
    networking:
      firewall:
        mode: allowlist
        allow_out: ["pypi.org:443", "files.pythonhosted.org:443"]
        allow_in: []
  rust-crates:
    from: distroless/cc
    format: squashfs
    cmd: ["/app"]
    networking:
      firewall:
        mode: allowlist
        allow_out: ["crates.io:443", "index.crates.io:443"]
        allow_in: []
```

Each `images.<name>` takes the same fields as the single-image
form (minus `name`/`tag`; the key is the name). Each image bakes
**only its own** `networking.firewall` baseline — per-agent-type
images never share an allowlist. Build all, or one with `-t`:

```sh
koto build -f firecracker-build.yml .
koto build -f firecracker-build.yml -t python-pypi:latest .
```

## networking.firewall baseline (baked)

| mode | Meaning |
|---|---|
| `deny` (default, also when omitted) | No in/out at all. apt/apk/pip/npm/DNS fail in the VM. |
| `allowlist` | Only `allow_out`/`allow_in` entries (domain, `*.wildcard`, URL→host:port, IP, CIDR[:port[/proto]]). |
| `allow-all` | Explicit user decision: outbound open, inbound still deny, metadata/LAN/loopback still blocked. Baked `OPEN`, warnings. |

The baseline travels with the image (build → save/load/push/pull →
run anywhere, host enforces). The run file's
`networking.firewall` is the host-operator mutable layer on top;
the guest can never mutate either. Legacy `firewall:`/`egress:`
keys are a hard migration error pointing here.

Build steps (`packages:`/`run:`/`raw:`) execute with host network
in a builder chroot/VM — trusted recipes only; the baked policy
governs the running VM, not the build.

## Field reference (all build fields)

| Field | Stored in image config | Notes |
|---|---|---|
| `name` / `tag` | image ref | `-t name:tag` CLI wins |
| `args` / `build_args` | — (build-time) | `${VAR}`/`$VAR` in `from`/`copy`/`run`/`raw`/`env`/`packages`; undeclared `$VAR` left for shell; `--build-arg K=V` overrides |
| `from` | history | OCI ref, `distroless/*`, `scratch` |
| `format` / `rootfs_format` | RootfsFormat | `squashfs` (default) or `ext4`; `size:` ext4 size; `squashfs_comp:` zstd/gzip/xz/lz4 |
| `packages` | history | apk install step |
| `copy[]` | history | `src`/`dst` (+`from`/`to` aliases), `mode`/`chmod`, `chown`; context-confined, `.kotoignore` honoured |
| `run[]` | history | shell in rootfs (builder chroot/VM, scrubbed env) |
| `raw[]` / `steps[]` | per instruction | FROM COPY ADD RUN SYMLINK ENV LABEL WORKDIR USER STOPSIGNAL EXPOSE VOLUME HEALTHCHECK ENTRYPOINT CMD |
| `symlinks` | history | link -> target map |
| `env` / `labels` | Env / Labels | `--label` CLI adds labels |
| `workdir` / `user` | WorkingDir / User | |
| `entrypoint` / `cmd` | Entrypoint / Cmd | list or string |
| `exposed` / `expose` | Exposed | e.g. `8080/tcp` |
| `volumes` | Volumes | absolute guest paths declared |
| `healthcheck` | Healthcheck | string, or map test/interval/timeout/start_period/retries |
| `stopsignal` / `stop_signal` | StopSignal | |
| `strip` / `keep` | — | rootfs pruning (`--strip` CLI too) |
| `profile` | Policy | preset defaults |
| `kernel` / `context` | Kernel / — | paired kernel name, build context |
| `networking.firewall` | Policy (baked) | baseline allowlist, see below |

`koto image inspect <ref>` / `koto inspect` show the stored
config (env, cmd, entrypoint, user, workdir, exposed, volumes,
healthcheck, stopsignal, labels, baked policy). Unknown keys
error everywhere, including inside `copy[]` entries.

## Old koto.yml -> new files (nothing lost)

Old mixed `koto.yml` content moved as-is to `firecracker.yml`
still loads (build section included); `koto.yml` itself remains a
deprecated legacy alias with a one-time warning. Canonical split:

| Old koto.yml field | New home |
|---|---|
| name/tag/from/format/packages/copy/run/raw/symlinks/env/labels/workdir/user/entrypoint/cmd/exposed/stopsignal/args/healthcheck/volumes/profile | `firecracker-build.yml` |
| images: map | `firecracker-build.yml` |
| networking.firewall (baseline) | `firecracker-build.yml` (baked) |
| cpus/memory/cpu_template/ports/tmpfs/jailer/seccomp/isolate_localhost/ttl/restart | `firecracker.yml` |
| services/defaults/networks/volumes(named)/kernels | `firecracker.yml` |
| firecracker: block, drives/pmem/devices | `firecracker.yml` (full FC schema, more than old) |
| networking.firewall (mutable) | `firecracker.yml` (host-operator layer) |
| egress/firewall legacy keys | hard migration error -> `networking.firewall` |

All existing build/image commands keep their spelling: `build`
(incl. packer auto-detect, `--builder packer`), `images`, `image`,
`tag`, `rmi`, `save`, `load`, `push`, `pull`, `convert`,
`manifest`, `search`, `history`, `commit`, `export`, `import`,
`registry`, `login`, `logout`.
