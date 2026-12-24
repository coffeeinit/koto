# koto-central API mapping

The Web UI backend (FastAPI in coffeeinit/koto-central) runs on the
same host and shells out to the koto CLI with `--json` /
`-o json`. It must never scrape human tables and never expose
Firecracker's `api.sock` remotely; auth lives in the UI backend.
Numeric fields below are JSON numbers (bytes, percent, counts),
verified by tests; human strings (`Size`, `Mem`, …) are display-only
duplicates. Exit codes: 0 ok, 1 failed, 2 usage, 3 not found,
4 host/KVM, 5 build failed. `KOTO_JSON_ERRORS=1` gives
`{"error":…,"code":N}` on stderr.

| UI panel | Command | Key fields (type/unit) |
|---|---|---|
| VM list | `koto ps -a --json` | Name, Image, State, IP, Ports; inspect for CPUs/MemoryMiB numbers |
| VM detail | `koto inspect NAME` | CPUs (int), MemoryMiB (int MiB), Mounts, Tmpfs, WritableOverlay |
| Metrics chart | `koto stats --json NAME` | cpu_percent (float %), mem_used_bytes, mem_total_bytes, disk_read_bytes, disk_write_bytes, net_rx_bytes, net_tx_bytes (int bytes, cumulative) |
| Firecracker metrics | `koto vm metrics NAME --json` | full latest metrics.json record, every section/field numeric (api_server, balloon, block[_drive], net[_iface], vsock, vcpu, uart, entropy, latencies_us, get/patch/put api_requests, …); human form groups all fields, `--raw` one-line record. `koto stats --json` embeds the same record flattened under `firecracker` plus all guest fields numeric |
| Logs | `koto logs --tail N NAME` / `-f` stream | plain text lines; `--grep/--since/--source/--export` |
| Machine config | `koto vm machine-config show NAME --json` | vcpu_count, mem_size_mib (int), smt (bool), cpu_template, mem_backend |
| Full VM config | `koto vm config full NAME` | live GET /vm/config JSON |
| Node detail | `koto node detail --json` | cpus, memory_bytes, disk_free_bytes, storage_bytes (int bytes), vms_total/running/paused/exited, images, volumes, networks (int counts), kvm/kvm_read_write (bool) |
| Doctor | `koto doctor --json` | ok (bool), checks[{name,status,detail}] |
| Images | `koto images --json` | size_bytes (int), format (squashfs/ext4), read_only (bool), Digest |
| Image detail | `koto image inspect NAME` | Size (int bytes), RootfsFormat, Config |
| Build from GitHub | `koto build --json github.com/owner/repo[@ref][#subdir]` | NDJSON progress events (same fields) |
| Build local | `koto build --json -f ./firecracker.yml` | NDJSON progress events |
| Import/build progress | `koto import --json FILE` / `build --json` | NDJSON events: stage, status, digest, size, format, read_only, writable_paths, warning, deduped_bytes, cached_layers |
| Networks | `koto network ls --json` | name, subnet, gateway |
| Volumes | `koto volume ls --json` | name, format, size fields |
| Snapshots | `koto snapshot ls NAME` | label, created, size |
| Storage widget | `koto system df --json` | Type, Count (int), size_bytes (int bytes) |
| Version | `koto version --json` | version strings |

Polling guidance: stats/node/df are cheap local reads; poll 2–5s.
Logs: stream `-f` as SSE/WebSocket from the backend. Actions
(start/stop/rm/run) map to the same CLI verbs; surface exit code +
stderr JSON error as the HTTP error body.
