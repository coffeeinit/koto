# examples/full — shop, updated from old `docs/koto.full.yml`

Old file: one mixed `koto.full.yml`, every key used once (668 key
occurrences, 344 distinct names, 11 sections). It no longer parses
under the strict schema (unknown keys error, legacy `egress:` is a
migration error, block scalars unsupported by yamlx).

New format, two files:

| File | What | Command |
|---|---|---|
| `firecracker-build.yml` | 7 images: report, app, web-static, db, cache, queue, adminer. Baked `networking.firewall` baseline per image. Public bases declared `from: oci://...` = explicit pull on first build. | see block below |
| `firecracker.yml` | 8 services: web, api, db, cache, queue, adminer, migrate, nightly-report. 2 networks, 7 volumes, default installed kernel, defaults, hyphen Swagger `firecracker:` block on api. | `koto apply -f firecracker.yml --dry-run` |

```bash
ROOT="$(git rev-parse --show-toplevel)"; cd "$ROOT"
CGO_ENABLED=0 go build -o koto ./cmd/koto
"$ROOT/koto" build -f examples/full/firecracker-build.yml examples/full
"$ROOT/koto" apply -f examples/full/firecracker.yml --dry-run
```

Validated: `koto apply -f firecracker.yml --dry-run` exit 0 (plan:
2 networks, 7 volumes, 7 image builds, 8 VMs) and
`TestExamplesFullLoads` loads both files through the strict parser.
Unknown keys error in both files.

Firewall (deny by default, explicit per service): web in 443 only,
out to api:8080; api in from front:8080, out only db:5432 +
cache:6379 + queue:5672; db/cache/queue no egress, in only from
api; adminer out db only, in host:8082; jobs out db only.

## Old -> new mapping

| Old section/key | New home |
|---|---|
| `defaults` restart/memory/stop_timeout/labels/kernel | `firecracker.yml` defaults (same) |
| `defaults.boot.cmdline` | `defaults.boot.args` / `firecracker.boot-source.boot_args` |
| `defaults.vm.smt/entropy` | `defaults.vm.smt`, `defaults.entropy.enabled` |
| `defaults.security` jailer/seccomp/pid_ns | `defaults.security` (same); `mitigations/netns:true` dropped: jailer `netns:` takes a path, mitigations are host CPU config |
| `defaults.metrics/update` | no home: `firecracker.metrics` per service; updates are rebuild/re-pull + manual rollout (no koto registry) |
| top `env` | `firecracker.yml` env (same); top `env_file` -> per-service `env_file:` |
| `registries` | removed: no koto registry; bases pull from docker.io/ghcr.io/... or local archive |
| `kernels` file/url/sha256/arch/version/default | `kernels:` path/url/sha256/arch/version/default (same) |
| `kernels.cmdline/modules/features/initrd` | cmdline -> `boot.args`; initrd -> `firecracker.boot-source.initrd_path`; modules/features no home (kernel build property) |
| `images.*.from/fs/size/compression/block_size` | build `from/format/size/squashfs_comp` (block_size: mksquashfs default, no key) |
| `images.*.strip{docs,man,locales,caches,exclude}/keep` | build `strip: [paths]` + `keep: [paths]` |
| `images.*.tags/push/push_when/verify.cosign_key/platform/agent/sbom/reproducible` | no YAML home: `koto tag` local only, no push/cosign-at-pull, platform = host arch, agent always injected, SBOM/reproducible are build flags |
| `images.*.drive{device,io,num_queues,blk_size,discard,image_format,dmb,topology}` | run `firecracker.drives[]` Swagger fields (io.engine->io_engine, io.cache->cache_type, read_only->is_read_only) |
| `images.app.build{context,dockerfile,args,target,no_cache,builder,secrets,ssh,network,pull,cache_from/to,labels}` | build recipe: `from/packages/copy/args/labels`. No Dockerfile ever; build secrets/ssh/cache are CLI/host, not YAML |
| `images.*.user/workdir/env/expose` | build `user/workdir/env/exposed` |
| `databases.db/cache` | services `db`/`cache` + build images postgres:16 / redis:7; settings -> env/command; backup/init/extensions/tls/protect/maintenance/upgrade: no YAML home (app-level, cron + `koto snapshot`/volume backup) |
| `services.*.cpu/disk` | `cpus:`; disk -> volume size / drive |
| `services.web.scale/group/balance/rollout/selfheal/alerts/reload/hooks/health/after/allow/egress/configs/secrets/ssh/ulimits/logs.forward` | no YAML home (orchestrator/UI layer): replicas + restart + healthcheck in build image; depends_on replaces after; allow/egress -> `networking.firewall`; configs -> build `copy:`; secrets -> `env_file:` (never commit); logs -> `firecracker.logger` |
| `services.*.ports/networks{aliases,mac,queues,mtu}/volumes/tmpfs` | `ports:` (replicas>1 cannot publish: web uses firewall allow_in 443), `networks: [front, back]` + `firecracker.network-interfaces[]` guest_mac/mtu, `volumes: ["name:/path:ro"]`, `tmpfs: ["/tmp:size=64M"]` |
| `services.api.vm/cpu_config/balloon/memory_hotplug/io/metadata/vsock/enclave/drives/devices/metrics` | `firecracker:` hyphen block: machine-config, cpu-config, balloon, memory-hotplug (total_size->total_size_mib etc.), rate_limiter TokenBuckets (size/one_time_burst/refill_time), mmds-config (+data), vsock (cid->guest_cid), drives/pmem/device-passthrough. Enclave omitted: Nitro-only, spelling in docs/FIRECRACKER-YML.md |
| `services.api.snapshot{...load}` | no YAML home: imperative `koto snapshot create/restore` (Swagger ops, not boot config) |
| `services.api.sysctls/extra_hosts/uses/init/root.writable` | no home: guest init config; uses -> depends_on + env URLs; root writable -> tmpfs/volume |
| `jobs.migrate/nightly-report` | services with `restart: "no"` + `timeout:`; schedule/timezone/concurrency/retries: host cron/systemd timer calling `koto apply`/`koto run` |
| `volumes.*{type,fs,seed,max,autogrow,owner,mode,keep,encrypt,backup,io,restore_from,external,mount.options}` | `volumes: {size, format, seed, read_only}`; rest no home (host volume ops / backup tooling) |
| `networks.front/back{subnet,gateway,mtu,policy,internal,labels}` | `networks:` driver/subnet/gateway/mtu/isolate_localhost/labels + `networking.firewall` policy |
| `configs/secrets` sections | no YAML home: configs baked via build `copy:`; secrets via `env_file:`/host secret store, never in git |

Nothing silently dropped: every old section above is either in the
two files or listed here with reason/alternative.
