# v1.0.0-beta audit summary (2026-12-18)

Credit: Janarthanan (@coffeeinit, Black Lover Tech).

Line-by-line Firecracker 1.19.0 swagger audit: 28 paths, 45
operations, every definition property vs typed struct + CLI
show/set + persisted record + boot/live apply. Table:
docs/FIRECRACKER-API-COVERAGE.md.
Upstream docs/ tree (56 .md) audit: docs/FIRECRACKER-DOCS-AUDIT.md.
Node metrics/logs/detail expanded: host RAM/CPU/load/disk/net,
per-VM aggregate/process, jailer, bridge/tap, storage breakdown.

## Classification of gaps found

### Code gaps (fixed)
Machine-config patch persist/validate/rollback + full show;
enclave hotplug bool; hinting status ints; serial TokenBucket;
UnplugParams DELETE body; Error fault_message; non-swagger network
queues removed; drive socket + mount is_root; logger/metrics
persist/show/boot; balloon statistics PATCH; stopped shows swagger
shape; eth0 mtu/dmb, extra limiters; vsock_id; unset semantics;
hotplug requested; entropy burst/refill; checkpoint flags;
snapshot sync explicit false; logs tail 200 / events limit 100
defaults; test report per-test output cap.

### Test gaps (fixed)
Mock api.sock all 45 ops; typed wire-shape tests; config gaps
persist/show/merge/unset tests; bootFresh apply tests; checkpoint
flag tests; machine-config patch persist test; test-all KVM script
(CLI/DB/GitHub/Laravel/Flask/tensemi/swagger subset), output capped.

### Network/host gaps (not code; need owner KVM run)
Live proof: jailed boot, builder-VM packer, multi-NIC ping, DB
matrix, tensemi/Laravel/Flask curl, balloon live PUT, enclave/
passthrough/pmem hardware, jailed vhost-user socket staging.
Registry search SKIP when no registry running is expected.

## Release gate
Owner merges main, tags v1.0.0-beta after test-all green except
registry SKIP. No tag/merge/publish by agent.

## Final verification (bb83ea5 + fix)
Every claimed item in FIRECRACKER-DOCS-AUDIT/API-COVERAGE re-checked
against code/help/tests; binary built, node metrics run. One false
claim found and fixed: network-interface `--queues` was parsed but
silently unused (non-swagger) — flag/help/doc removed, now errors
as unknown flag. All other claims verified present.
