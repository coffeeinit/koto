# koto.yml: reference file and JSON Schema

This folder has two files for the koto project format:

| File | What it is |
|---|---|
| `koto.full.yml` | A complete reference. It uses every key of the format once. It is an example, not a real app. |
| `koto.schema.json` | The JSON Schema for `koto.yml`. It describes every valid key, type and value. |

Use the reference file to learn the format. Use the schema to check your own `koto.yml` files and to get help in an editor.

## 1. The format in brief

- A `koto.yml` file describes a project. The project runs on koto as Firecracker microVMs.
- The main blocks are `services`, `jobs`, `databases`, `images`, `kernels`, `volumes`, `networks`, `configs` and `secrets`.
- A service is a group of replicas. Each replica is one microVM with its own kernel.
- A job runs to the end, once or on a schedule.
- A database is a ready-to-use engine with its own data volume.
- The file is read as **YAML 1.2**. In YAML 1.2, the words `on`, `off`, `yes` and `no` are plain text. Write `backup: off`, not `backup: false`.

## 2. Top-level keys

| Key | Purpose |
|---|---|
| `koto` | Format version. Always `1`. |
| `name` | Project name. Used as a prefix for every VM, volume and network. |
| `defaults` | Values that every service and job uses, unless it sets its own. |
| `env`, `env_file` | Environment for every service and job. |
| `registries` | Login details for image registries, per host. |
| `kernels` | Your Linux kernels for the VMs. |
| `images` | Named root images. Each one is built or converted by koto. |
| `services` | Long-running workloads, with replicas and autoscale. |
| `jobs` | Run-to-end workloads, with an optional schedule. |
| `databases` | Managed database engines. |
| `volumes` | Disks that keep data. |
| `networks` | Private networks for the VMs. |
| `configs` | Read-only, non-secret files for the VMs. |
| `secrets` | Read-only, secret files for the VMs. |
| `include` | Other files to merge in first. |

At least one of `services`, `jobs` or `databases` must exist.

## 3. Key groups in the reference file

**Images and builds**
- Use `from` for an existing image. Pin it with a digest and add `verify.cosign_key` for a signature check.
- Use `build` for an image built from a Dockerfile. Build options include secrets, SSH, network, pull policy, cache, labels and reproducible builds.
- `fs: squashfs` (the default) gives a read-only root shared by all replicas. `fs: ext4` gives each VM a writable copy of the root.
- `drive` sets the root Firecracker drive: device, read-only flag, partition UUID and I/O settings.

**Services and replica groups**
- `replicas` is the starting count.
- `scale` sets autoscale. It can use a short form (`2-6`) or a full form with CPU, memory and connection targets, step sizes, cooldowns, a time schedule and scale to zero.
- `group.order` is `parallel` (all at once) or `ordered` (one at a time, in order).
- `rollout` controls updates: `rolling` or `recreate`, with `canary`, waits and rollback or pause on failure.
- `update.mode` is `auto`, `live` or `rollout`. `auto` changes a running VM when it can. Otherwise it rolls out.
- `health` has one check, or three checks: `startup`, `readiness` and `liveness`.
- `hooks` runs commands at `pre_start`, `post_start` and `pre_stop`.
- `reload` sends a signal, such as SIGHUP, when a config changes. The VM is not replaced.
- `selfheal` restarts failed replicas. It can be turned off.

**Volumes**

| Type | Meaning |
|---|---|
| `block` (default) | Durable disk. One read-write user, or many read-only users. Can have backup and encryption. |
| `scratch` | Temporary disk. Deleted with its VM. Each replica gets its own. |
| `memory` | RAM only, using `tmpfs`. It counts against the VM memory. |
| `readonly` | Shared, fixed content, such as models or static files. Must be mounted read-only. |

Volumes can also set a filesystem (`ext4`, `xfs`, `tmpfs` or `squashfs`), encryption with a secret, backup, `seed` content, and I/O settings.

**Machine settings (Firecracker)**
- `boot`: kernel command line, initrd and init path.
- `vm`: SMT, CPU template, CPU set, huge pages, dirty page tracking, entropy, clock, console and boot timeout.
- `balloon`: memory target, stats interval, free page reporting and hinting.
- `io`: disk and network rate limits with burst, and the entropy rate limit. Disk engine and cache.
- `snapshot`: fast start from a saved state. Can be encrypted.
- `security`: jailer, seccomp, namespaces, file limits and mitigations.
- `metadata`: the metadata service. Its version, data and network.
- `agent`: the koto guest agent. Can be turned off.
- `metrics`: VM metrics and their interval.

**Networks**
- `policy: closed` denies traffic between VMs, unless `allow` rules open it.
- `internal: true` blocks access to the internet.
- A service can set `aliases`, a fixed `ip` (only if it cannot scale), `queues` and `mtu`.

**Databases**
- Supported engines: `postgres`, `mysql`, `mariadb`, `redis` and `mongodb`.
- Short form: `db: postgres:16`.
- `upgrade: in_place` needs a backup. Backups can be encrypted.
- `tls`, `maintenance` and `restore_from` are also available.

## 3a. How to write a new koto.yml from these two files

Use only `koto.full.yml` and `koto.schema.json` as references. Do not guess key names.

1. **Start from the right block.** Copy the block you need from `koto.full.yml`. Keep the key names and the value forms exactly as they appear there.
2. **Build the images first.** For code you build yourself, add an `images` entry with `build`. For an existing image, use `from` with a full registry path. Use `fs: squashfs` unless a tool must write to its root, in which case use `fs: ext4`.
3. **Add services and jobs.** Each service uses an image by name (a name with no `/`) or by registry path. Add `ports`, `env`, `volumes`, `networks` and `after` only where needed.
4. **Add databases and volumes.** Use the short form for a simple database (`db: postgres:16`). For a volume, pick a `type` from the table in section 3: `block` for durable data, `scratch` for temporary files, `memory` for RAM, `readonly` for shared content.
5. **Add scaling only where it is needed.** A single replica needs only `replicas` or nothing. Use `scale` for autoscale. Remember that scale to zero needs `snapshot` and a published port.
6. **Check the schema.** Run the check in section 4. Fix every error before you go on.
7. **Check the rules the schema cannot see.** Work through the table in section 6. In particular: names are unique, every reference exists, a block volume is not read-write on a scaled service, a fixed IP is not used on a scaled service, and each kernel has the features the workloads need.

Keep every key name and value form that you copy from the reference. Do not add a key that is not in `koto.schema.json`. The schema rejects unknown keys.

## 4. How to check a file

Install two Python packages:

```
pip install jsonschema ruamel.yaml
```

Then run this check. It loads the schema and the YAML file, then prints every schema error:

```python
import json
from ruamel.yaml import YAML
from jsonschema import Draft202012Validator

schema = json.load(open("koto.schema.json"))
doc = YAML(typ="safe", pure=True).load(open("koto.yml"))   # YAML 1.2 mode

errors = sorted(Draft202012Validator(schema).iter_errors(doc), key=lambda e: list(e.path))
for e in errors:
    print("/".join(map(str, e.path)) or "(root)", "->", e.message)
print(len(errors), "error(s)")
```

No output with `0 error(s)` means the file has the right shape.

## 5. Editor support

The first line of `koto.full.yml` tells editors where the schema is:

```yaml
# yaml-language-server: $schema=koto.schema.json
```

Editors that use the YAML language server (for example VS Code with the YAML extension) then give autocomplete, hover help and red underlines for unknown keys. To use it in your own project, copy this line to the top of `koto.yml` and keep `koto.schema.json` next to it.

## 6. What the schema checks and what it does not

**The schema checks:**
- Every key name. An unknown key is an error.
- Types, such as number, text, list or map.
- Allowed values, such as `block`, `ext4`, `closed` or `rolling`.
- Patterns, such as names, sizes, durations, cron text, MAC addresses and kernel checksums.
- Limits, such as minimum and maximum values.
- Exactly one source where it matters: a service needs `image` or `build`; a secret needs one of `file`, `env`, `generate` or `external`; a config needs one of `file`, `content` or `external`; a kernel needs `file` or `url`.

**The schema does not check the rules that depend on other keys.** A file can pass the schema and still break these rules. A koto host rejects such a file:

| Rule | Meaning |
|---|---|
| Names | A name can be used only once across services, jobs and databases. |
| References | Every image, kernel, volume, config, secret, network, database and `after` target must be defined. |
| Dependency cycles | `after` links must not loop. |
| Port collisions | Two services cannot publish the same host port. |
| Scale | `min` must not be greater than `max`. `replicas` must be inside the range. Scale to zero needs `snapshot` and a published port. |
| Read-write volumes | A block volume cannot be read-write on a service with several replicas, unless it uses `per_replica`. |
| Fixed IP | A fixed IP cannot be used on a service that can have several replicas. The IP must be inside its subnet. |
| Subnets | Network subnets must not overlap. |
| Mount targets | Two mounts cannot use the same target path. |
| Root and read-only | A read-only service cannot have a writable root. A tmpfs root cannot be used with an ext4 image. |
| Kernel features | The features a workload needs (for example `squashfs`, `ext4`, `xfs` or `balloon`) must be in the kernel's `features` list. |
| Volume types | Each type has its own limits (for example, backup only for `block`, and `tmpfs` only for `memory`). |
| Memory volumes | A `memory` volume must be smaller than the VM memory. |
| Database upgrade | `upgrade: in_place` needs a backup. |
| Snapshots | `huge_pages: 2M` cannot be used with snapshot diffs. |
| Bind mounts | Host folder mounts are not supported. Use a volume. |
| Image roots | A squashfs root drive must be read-only. |

The error codes in the table above are the codes that koto uses in its messages. The rules are part of koto's behaviour. They are not part of the JSON Schema.

## 7. Limits in version 1

- One machine only. Multi-node keys (`nodes`, `placement`) are reserved.
- No build from a Git URL, and no Railpack builder.
- No multi-architecture builds.
- No host folder bind mounts.
- No raw Firecracker API pass-through.
- Jailer cgroup settings are not exposed.
- Memory hotplug, vhost-user disks, PCI passthrough and persistent memory are not supported.

## 8. Minimal example

This is a valid file for a small web app with a database:

```yaml
# yaml-language-server: $schema=koto.schema.json
koto: 1
name: notes

databases:
  db: postgres:16

services:
  api:
    image: ghcr.io/acme/notes:1
    ports: ["80:3000"]
    uses: [db]
    health:
      liveness: http://:3000/health
```

Check it with the code in section 4. It should show `0 error(s)`. Then add the other blocks you need. Use `koto.full.yml` as a list of every key and its form.

## 9. Files

| File | Use |
|---|---|
| `koto.full.yml` | Reference. Every key used once. |
| `koto.schema.json` | Schema for checks and editor help. |
| `README.md` | This file. |
