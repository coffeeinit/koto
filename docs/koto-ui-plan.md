# koto UI plan: Nuxt app on top of the koto CLI

Source material: `nuxt_app_for_koto.zip` (the mvm-runner dashboard) and the public `coffeeinit/koto` repo (0.1.0 preview).

## 1. The one design decision

koto is a **daemonless CLI**. The Nuxt app was written for **mvm-runner**, which is a long-running Go HTTP server with `/api/*`. These two do not match, so the UI needs a thin bridge.

**Decision: a separate optional binary, `koto-ui`, that serves the built Nuxt files and turns `/api/*` requests into `koto` CLI calls.**

| Option | Verdict |
|---|---|
| A. Add `koto serve` to the koto binary | Rejected for now. It changes the frozen v1 command set and breaks "no daemon". |
| B. Separate `koto-ui` binary that shells out to `koto` | **Chosen.** koto stays CLI-only, state stays in `KOTO_HOME`, the UI is started only when wanted. |
| C. Import koto internals as a Go library | Later, at 1.0.0 when the code is split into packages. |

Rules for `koto-ui`:
- Binds `127.0.0.1:8080` by default and keeps the same-origin check on writes (the Nuxt dev proxy already sends `Origin`).
- Needs root or the same access as `sudo koto`, because koto touches `/dev/kvm`, nftables and `KOTO_HOME`. Run it under systemd as an optional unit.
- Requires a bearer token (reuse `KOTO_TOKEN`) when bound to anything other than loopback.
- Never talks to Firecracker directly. Every action is a `koto` command, so the CLI stays the single source of truth.
- Long actions (`build`, `pull`, `os pull`, `push`) become **jobs**: spawn the command, stream its output, keep status in memory. This is how the existing Activity page keeps working.

> Assumption to verify: koto needs a machine-readable output (`--json` or `--format json`) on `ps`, `images`, `inspect`, `volume ls`, `network ls`, `stats`, `info` and `doctor`. If it does not exist yet, add it as a small non-breaking flag, or parse text as a stopgap. The v1 command list stays unchanged either way.

## 2. Page-by-page mapping

### Overview (`/`)
| UI element | koto command |
|---|---|
| Host status, KVM, Firecracker version, CPU cores, problems | `koto doctor`, `koto info` |
| Disk usage | `koto system df` |
| Running / total VMs | `koto ps -a` |
| Stored images and size | `koto images` |

### Images (rename "Registry images" to **Images**)
| UI action | koto command |
|---|---|
| List | `koto images`, `koto os ls` |
| Pull from registry | `koto pull <ref>` (token via `KOTO_TOKEN`, passed per call, never stored) |
| Pull a base OS | `koto os pull alpine:3.20` |
| Build from Dockerfile | `koto build` (job, streams output) |
| Inspect / verify | `koto image inspect`, `koto image verify` |
| Tag / remove / prune | `koto tag`, `koto rmi`, `koto image prune` |
| Push | `koto push` |

Not built yet: convert (0.2.0), build from GitHub URL (0.2.0). Show these as disabled actions with the target release.

### MicroVMs (`/vms`)
| UI action | koto command |
|---|---|
| List | `koto ps -a` |
| Create (+ start) | `koto create` / `koto run` |
| Start / stop / restart / kill | `koto start|stop|restart|kill` |
| Pause / resume | `koto pause`, `koto unpause` |
| Rename / delete | `koto rename`, `koto rm` |
| Live events | `koto events` (stream, replaces the 3s polling for state changes) |

Create form fields should map to `koto run` flags: image, name, vcpu, memory, `-p host:guest`, `-v volume:/path`, `--network`, env, command. Show the equivalent CLI command under the form as a copyable sample.

### VM details (`/vms/[id]`)
| Tab | koto command | Status |
|---|---|---|
| Overview | `koto inspect`, `koto stats` | Works |
| Terminal | `koto exec` (vsock agent, non-interactive) | Works. Interactive `ssh`/`attach` not built. |
| Logs | `koto logs` | Works |
| Files | `koto cp` (both directions) | Works |
| Snapshots | `koto snapshot create|ls|restore|rm` | Works, untested in 0.1.0. Label as preview. |
| Volumes (new tab) | `koto volume attach|detach` | Works. Drives need a VM restart. |
| Network | `koto network connect|disconnect` | Works |
| Port mappings | only `-p` at run/create time | **Gap**: no `port` command (not built) |
| CPU / memory edit | `vm update` | **Gap**: not built |
| Serial console | `vm console` | **Gap**: not built (use Logs) |
| Clone | `vm clone` | **Gap**: not built. Use `vm export` + `vm import` as a workaround. |
| Firecracker config / process log | `inspect`, `logs` | Partial |

### Replica sets (`/replicas`)
koto has no `replica`, `scale`, `rollout` or self-heal until **0.3.0**. Keep the page in the app but hide it behind a feature flag fed by `koto version` or a capabilities call. Do not fake it with loops of `koto run`.

### Activity (`/jobs`)
Merge two sources: UI-spawned jobs (pull, build, push) and `koto events`. `job` and `cron` commands are not built, so this page is only history for now.

### New pages the CLI supports but the Nuxt app lacks
- **Volumes**: create, resize, clone, check, format, attach/detach, remove.
- **Networks**: create, connect, disconnect, remove.
- **Kernels**: `kernel install|use|verify`, plus `profile`.
- **System**: `doctor`, `security check`, `system df`, `system prune`.
- **Compose**: `compose up|down|ps|logs` (marked preview, untested).
- **Export / import**: `vm export`, `vm import`.
- **Registry token**: `koto token`.

## 3. API contract: mvm-runner to koto-ui

Keep the Nuxt `useRunner` composable and the `/api` prefix. Only the bridge changes.

| Nuxt calls today | `koto-ui` handler runs |
|---|---|
| `GET /api/health` | `koto doctor` + `koto info` |
| `GET /api/images` | `koto images` |
| `POST /api/images/pull` | job: `koto pull` or `koto os pull` |
| `DELETE /api/images/:name` | `koto rmi` |
| `GET /api/jobs`, `/api/jobs/:id` | in-memory job table |
| `GET /api/vms`, `GET /api/vms/:id` | `koto ps -a`, `koto inspect` |
| `POST /api/vms` | `koto create` or `koto run -d` |
| `POST /api/vms/:id/{start,stop,restart,kill,pause,resume}` | matching koto command |
| `GET /api/vms/:id/console` | `koto logs` (until `vm console` exists) |
| `GET /api/vms/:id/stats` | `koto stats --no-stream` |
| `POST /api/vms/:id/exec` | `koto exec` |
| `GET/POST /api/vms/:id/files` | `koto cp` through a temp file |
| `POST/DELETE /api/vms/:id/snapshots...` | `koto snapshot ...` |
| `POST /api/vms/:id/clone` | 501 (not built) |
| `POST /api/vms/:id/live`, `/forwards` | 501 (not built) |
| `/api/replicasets/*` | 501 (not built) |
| **new** `GET /api/capabilities` | version + list of unbuilt commands (exit code 2 probe) |

Unbuilt commands return `501` with `{ "error": "...", "available_in": "0.3.0" }`. The UI reads `/api/capabilities` once and disables the matching buttons with the release name as the tooltip. When a command ships, the button turns on with no UI release.

## 4. Changes inside the Nuxt app

1. **Rename** everything "MicroVM Runner" to **koto**; replace the "Registry images" nav item with Images.
2. **Types**: `RunnerVM`, `RunnerImage`, `HostHealth` become `KotoVM`, `KotoImage`, `KotoHost`. Add `KotoVolume`, `KotoNetwork`, `KotoSnapshot`. Drop `RunnerReplicaSet` until 0.3.0.
3. **Capabilities store** (`useCapabilities`) used by every action button.
4. **Command samples**: a small `<CommandHint>` component that shows the exact `koto ...` command a click will run, with a copy button. This keeps the UI honest about being a view over the CLI.
5. **Polling**: replace the 3s `refreshAll` with a server-sent-events stream from `koto events`, falling back to polling every 5s.
6. **Remove or gate**: replica sets page, port-mapping form, CPU/memory edit, clone button, serial console tab.
7. **Cleanup from the review**: remove unused icon imports, drop the hard-coded `http://127.0.0.1:3000` registry default (koto has no default registry), keep the `Origin` proxy trick for dev.
8. **Add pages**: Volumes, Networks, Kernels and System, in that order.

## 5. Suggested build order

1. `koto-ui` skeleton: static file server, auth token, `/api/health`, `/api/capabilities`.
2. Read-only pages: Overview, Images, MicroVMs, VM details (inspect, logs, stats).
3. Actions: start/stop/restart/kill/pause/rm, exec, cp.
4. Jobs: pull, build and push with streamed output.
5. Volumes and Networks pages.
6. Snapshots, export/import, System page.
7. As each koto release lands (0.2.0 convert/GitHub build, 0.3.0 replicas, ...), flip the capability and enable the UI.

## 6. Risks to keep in mind

- Running a web server as root that shells out to a root CLI is a large attack surface. Loopback only by default, token required elsewhere, and never build a shell string: pass arguments as an array, validate names with the same regex koto uses.
- The `koto exec` terminal is request/response, not a real TTY. Do not promise an interactive terminal before `ssh`/`attach` exist.
- Snapshots and compose are marked "not tested in this release" in the README, so label them as preview in the UI.
- VMs do not restart after a host reboot (known issue). Show that on the Overview page instead of letting users think a stopped VM is a bug in the UI.
- One VM per volume at a time. The attach dialog should block a second attach and say which VM holds the volume.