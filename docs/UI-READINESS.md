# UI readiness: koto CLI as a backend for a web dashboard

Goal: a Docker-Desktop-like experience as a **web dashboard** (like
Kubernetes apps), not a native desktop app. The planned UI is
**koto-central** (Frappe Central-style Vue dashboard + FastAPI backend;
currently sample data). This page records how the v1 CLI is kept
UI-ready so koto-central can drive it without screen-scraping.

## Contract for UI/backend callers

1. **JSON everywhere it matters.** List/inspect/stats-type commands
   accept `--json`, `-o json` / `--output json`, and `--format json`
   (aliases, same output). Verified core set:
   `ps` / `vm ls`, `inspect`, `images` / `image ls`, `volume ls`,
   `network ls`, `stats`, `events`, `info`, `version`, `doctor`
   (`{"ok":bool,"checks":[{name,status,detail}]}`).
   Lists render `[]`, never null, when empty.
2. **Stable exit codes** (`internal/errs/codes.go`): 0 ok, 1 failed,
   2 usage/not-built, 3 not found, 4 host problem, 5 build failed.
   A UI must branch on the code, not on message text.
3. **Structured errors:** set `KOTO_JSON_ERRORS=1` and errors print to
   stderr as `{"error":"...","code":N}` with the same exit code.
4. **No human-only parsing:** `--filter K=V`, `-q` (IDs only) and
   `--format TEMPLATE` (Go templates) exist on list commands for
   scripting; JSON is the supported machine interface.
5. **Logic in libraries, not handlers:** core logic lives in
   `internal/*` packages (vm, image, network, volume, snapshot,
   supervisor, guestagent, fc...). CLI handlers parse flags and render.
   A backend can either shell out to the CLI JSON contract (simplest,
   process-isolated, sudo elevation already handled) or, later, import
   the same internal packages behind a Go service. Help text is
   centralised in `internal/cli/help_text.go`, so a UI can also render
   command help from one source.

## koto-central integration path

- FastAPI backend shells out to `koto ... --json` with
  `KOTO_JSON_ERRORS=1`, maps exit codes to HTTP status
  (3→404, 2→400, 4→503 host, 5→422 build, 1→500), streams
  `koto logs -f` / `koto events -f --json` over SSE/WebSocket.
- Vue dashboard pages map 1:1 to resources: VMs (`ps`+`inspect`+
  `stats`), Images, Volumes, Networks, Snapshots, Host (`doctor`+
  `info`+`version`), mirroring Docker Desktop's Containers/Images/
  Volumes layout.
- Mutations call the same canonical commands a human would
  (`run/start/stop/rm`, `volume create`, `network create`,
  `port publish`); no UI-only code paths in the CLI.
- Replace koto-central sample data page by page, starting read-only
  (ps/images/volumes/networks/doctor), then lifecycle actions.

## Positioning

`firecracker-containerd` was archived 2026-11-10; its README points
users to alternatives (Nitro Sandboxes, Kata, apple/container,
nerdbox, Lima). There is no maintained Docker-style CLI reference for
Firecracker in that list. Koto's aim: be good enough — verified v1
commands, JSON contract, CI, docs — to request listing as a
Firecracker CLI reference. **Do not contact upstream** until v1 beta
is proven on a KVM host and the owner decides.

## Known gaps for UI use

- Build/pull report NDJSON progress with `--json` (terminal event
  carries image/digest/size/format/cached); `koto events --json` exists.
  Run/start have no progress stream yet.
- Some partial commands (see v1 spec matrix) still lack JSON forms;
  add them with the command, using `cli.ListFlags`/`RenderRows`.
- No auth/multi-user in CLI; koto-central owns users/sessions and
  must run the CLI as a privileged service account only.

## Architecture and roadmap (owner direction, 2026-12-18)

- **v1 (now): single-host CLI, local socket only.** The CLI talks
  directly to each VM's Firecracker `api.sock` Unix socket via
  `internal/fc/client.go`. There is no HTTP daemon/server in the
  codebase and no remote API. `api.sock` is a local-only control
  surface and must never be exposed remotely.
- **Future Web UI (koto-central):** the backend runs on the same
  host as koto/Firecracker and talks to koto via the CLI JSON
  contract above (or, later, the internal library packages). It
  never proxies `api.sock` to the network. The Web UI is the only
  remote surface, so authentication/authorisation live there.
- **v1.1: node/cluster, after v1 is stable.** Cluster features
  come only after v1 is stable, public, and user-reported issues
  are fixed. This revises the earlier placement of cluster work
  as v2-only (see `docs/koto-cli-kubernetes-v2-release.md`):
  node/cluster is now the first post-v1 step (v1.1), with further
  features added incrementally afterwards. Roadmap only — no
  cluster code is implemented in v1.
