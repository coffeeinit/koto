# Koto CLI outbound agent report

Source base is `coffeeinit/koto` main at commit `4b95fd2`.
Central contract docs drive the wire shape.
Agent dials out only.
No inbound port opens on the node.

## Commands

- `koto agent join --central <url> --token <join-token> [--name N] [--region R] [--label k=v]...`
- `koto agent run`
- `koto agent status`
- `koto agent leave`
- Guest verbs keep form `koto agent status VM`.

Join trades the one-time token at `POST /api/koto/v1/agent/join`.
Config rests at `$KOTO_HOME/agent.json`.
Config mode is `0600`.
Status prints no token value.
Leave removes config.

## Run loop

Heartbeat posts each 10 seconds.
Heartbeat holds capacity, labels, arch, KVM flag, and versions.
VM sync posts on change.
Full VM sync posts each 60 seconds.
Command long-poll waits 25 seconds.
Sync policy comes from Central responses.
Reconnect uses exponential backoff with a 30 second cap.
SIGTERM and SIGINT stop the loop clean.

## Command execution

Executor uses local VM operations.
Actions cover create, start, stop, restart, and delete.
Actions cover resize, snapshot, restore, logs, and console.
Actions cover pause, unpause, kill, inspect, and exec.
Node drain stops running and paused VMs.
Unknown actions return a clear failed result.
Console returns a console tail.
No console URL exists on the node.
Each result posts to the Central ack route.

## Files

- `internal/nodeagent/agent.go`
- `internal/nodeagent/agent_test.go`
- `agent_wire.go`
- `dispatch.go` agent route split
- `internal/cli/help_text.go` agent help
- `deploy/koto-agent.service`
- `README.md` agent section

## Checks

- `go vet ./...` passes.
- `go test ./...` passes for all packages.
- Mock Central tests cover join trade and config mode.
- Mock Central tests cover heartbeat shape and command ack.
- Tests cover backoff cap and cancel retry.
- Static build passes at 15 MB.
- Smoke covers status, help, and leave with no config.

## Gaps

- Scale, rollout, cordon, and project CLI verbs stay open.
- Direct node daemon API stays open.
- Live Central join test needs a running Central.
- Live VM command test needs a KVM host.

## Deepened actions and heartbeat

Executor actions also cover `vm.wait`, `vm.rename`, and `vm.attach`.
Executor actions also cover `vm.cp`, `vm.stats`, and `vm.top`.
Executor actions also cover `vm.commit` and `vm.debug`.
Executor actions also cover `image.build`, `image.save`, and `image.load`.
Executor actions also cover `compose.up` and `compose.down`.
Executor actions also cover `node.logs`.
Executor actions also cover `supervisor.status` and `supervisor.action`.
`vm.attach` returns a console tail plus session detail.
No interactive attach session exists over the command wire.
`vm.cp` caps content at 8 MiB in each direction.
`image.save` and `image.load` cap wire content at 16 MiB.
`image.save` accepts `output_path` for a node-side file.
`image.load` accepts `path` for a node-side file.
`compose.up` and `compose.down` accept inline `compose_yaml` content.
Inline compose content caps at 1 MiB.
Result bodies gain additive `data` and `content_base64` fields.
Heartbeat bodies gain additive `metrics`, `vm_metrics`, and `log_lines` fields.
Node metrics read `/proc` and degrade to zero values per source.
Node metrics hold load, CPU percent, memory, disk IO, and network totals.
Per-VM metrics hold state, allocation, and process RSS and CPU seconds.
Heartbeat log lines hold the last 20 node log lines.
Node log sources are the agent log file, the event log, and supervisor logs.
`node.logs` returns a capped tail on command.
