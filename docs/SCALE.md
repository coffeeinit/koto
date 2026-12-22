# Scale: 100 AI agents, 1000 VMs

Status: v1.0.0-beta, single-host. Numbers below are arithmetic or
measured in the dev sandbox (no KVM); VM boot/packet numbers need
the KVM ramp in `docs/RELEASE-v1-beta.md`.

Koto is the CLI layer over Firecracker + host Linux networking
(not a new VMM/firewall); scale limits below are Firecracker/host
limits, and domain allowlists are translated by koto to host
DNS + nftables IP rules.

## 100 AI agents = per-type images, not one replica set

Each agent type is its own image with its own baked `allow_out`
(`examples/ai-agents/`: python-pypi, rust-crates, node-npm,
go-proxy, java-maven, ruby-gems, dotnet-nuget, ai-openai,
ai-anthropic, git-github). A python agent cannot reach crates.io or
npm, and vice versa — enforced host-side, see `docs/SECURITY.md`.
100 agents is a mix, e.g. 40 python-pypi + 30 rust-crates +
30 node-npm (`examples/ai-agent-pool/`). Replicas
(`--replicas N`, `replicas:` in apply/compose) scale only within one
type, same policy, names `agent-001..NNN`, idempotent delta on
re-apply.

Math at profile defaults (2 vCPU, 512MiB): 100 agents =
200 vCPU allocated, 50GiB guest RAM. With CPU overcommit x4 that is
a 50-core host by CPU and 64GiB+ by RAM (no memory overcommit by
default). Smaller agents (1 vCPU/256MiB) halve both.

## 1000 VMs: honest ceiling

- RAM: 1000 x 256MiB = 250GiB; 1000 x 512MiB = 500GiB. This alone
  puts 1000 general VMs beyond one normal host.
- CPU: 1000 vCPU at overcommit x4 needs 250 physical cores.
- Per VM host cost: 1 Firecracker process (+ supervisor), 1 TAP,
  nft chain/set, sockets/FDs, jailer chroot. Thousands of processes
  and FDs are workable on a tuned host; they are not free.
- IPs: default /24 networks cap at ~253 VMs. Use /16 networks for
  pools (IPAM tested at 1000 allocations, ~110ms synthetic).
- State: JSON records scanned per list; measured 1000 records:
  list ~23ms, capacity ~20ms, Prometheus metrics ~40ms. nft script
  generation 1000 VMs ~13ms after DNS-result caching. These are
  control-plane costs, not boot costs.

Conclusion: 100 agents on one big host is the beta target. 1000 VMs
is a multi-node target (below), or one very large host with tiny
VMs. Admission control enforces the ceiling instead of falling
over: `koto host capacity`, create/run rejection past max VMs
(default 1000) or memory budget, `--force-capacity` to override.
Tune with `KOTO_MAX_VMS`, `KOTO_CPU_OVERCOMMIT`,
`KOTO_MEM_OVERCOMMIT`, `KOTO_RESERVED_MEM_MIB`.

## Implemented now

- Capacity model + `koto host capacity [--json]`, doctor line,
  admission check with `--force-capacity`.
- `koto metrics prometheus` (VMs by state, allocated vCPU/RAM,
  headroom, deny vs OPEN counts, DNS refused counter).
- Replicas in run/create/apply/compose with delta scale up/down.
- Per-agent example images + combined multi-image build
  (`koto build -f examples/ai-agents/firecracker.yml .`).
- Node-agent heartbeat carries capacity (allocatable/allocated
  vCPU, memory, VM counts, max VMs).
- Scheduler/central is future/optional, not core CLI and not a
  koto invention claim. Pure placement package `internal/scheduler` (binpack/spread,
  labels/region, volume pins, anti-affinity, unschedulable reasons)
  for koto-central; no fake central server in this repo.
- App/db example `examples/app-db/` (app + postgres + redis,
  db/cache reachable only from app, no public db port).

## Roadmap (not in beta)

- Multi-node: koto-central scheduler (using `internal/scheduler`),
  node agents with mTLS + lease/fencing, image distribution by
  digest, replicated state, cross-node overlay networking.
- Service DNS (aliases exist; nothing serves them yet), secrets in
  compose/apply, continuous health + restart-on-unhealthy,
  rolling recreate, load balancing/VIP.
- Warm pool / snapshot-fork for fast agent start (with RNG/ID
  reseeding), secrets proxy so agents never hold raw API keys.
- Builder-VM enforcement of build-step network.
