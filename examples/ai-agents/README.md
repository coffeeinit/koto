# Per-agent images: one image per AI agent type

100 AI agents is **not** 100 replicas of one image. Each agent type
gets its own image with its own baked `allow_out`, because a Python
agent may reach PyPI and nothing else, a Rust agent crates.io and
nothing else, and so on. The policy travels with the image
(`image.json` + OCI labels + `PolicyDigest`): save/load, push/pull
or copy it to another host and the VM created there inherits exactly
that allowlist. Networking is immutable at runtime: change the list
in firecracker-build.yml and rebuild the image.

| Image | Base | allow_out (everything else denied) |
|---|---|---|
| python-pypi | distroless/python3 | pypi.org:443, files.pythonhosted.org:443 |
| rust-crates | distroless/cc | crates.io:443, index.crates.io:443, static.crates.io:443 |
| node-npm | distroless/nodejs22 | registry.npmjs.org:443 |
| go-proxy | distroless/static | proxy.golang.org:443, sum.golang.org:443 |
| java-maven | distroless/java21 | repo.maven.apache.org:443, repo1.maven.org:443 |
| ruby-gems | distroless/cc | rubygems.org:443, index.rubygems.org:443 |
| dotnet-nuget | distroless/cc | api.nuget.org:443 |
| ai-openai | distroless/static | api.openai.com:443 |
| ai-anthropic | distroless/static | api.anthropic.com:443 |
| git-github | distroless/static | github.com:443, api.github.com:443, codeload.github.com:443, objects.githubusercontent.com:443 |

All agents: `profile: ai-agent`, deny-default inbound+outbound, no
published ports, TTL 30m, jailer + seccomp advanced, nonroot
distroless rootfs (squashfs, read-only). A python-pypi agent cannot
reach crates.io or registry.npmjs.org; a rust-crates agent cannot
reach pypi.org. DNS answers only allowlisted names (host-side
filter); direct DNS, cloud metadata (169.254.169.254), LAN and host
localhost are denied for every agent.

## Build

Public bases are declared `from: oci://distroless/...` = explicit
pull on first build. One block, any cwd in repo:

```bash
ROOT="$(git rev-parse --show-toplevel)"; cd "$ROOT"
CGO_ENABLED=0 go build -o koto ./cmd/koto
# all agent images from the combined file
"$ROOT/koto" build -f examples/ai-agents/firecracker-build.yml examples/ai-agents
# one agent type
"$ROOT/koto" build -f examples/ai-agents/python-pypi/firecracker-build.yml -t python-pypi:latest examples/ai-agents/python-pypi
"$ROOT/koto" images            # NETWORKING column shows allowlist
"$ROOT/koto" image inspect python-pypi:latest
```

## Run a mix (100 agents = per-type counts, replicas only within a type)

```bash
"$ROOT/koto" create --name py-001 --profile ai-agent python-pypi:latest
"$ROOT/koto" run -d --name rust --replicas 30 --profile ai-agent rust-crates:latest
"$ROOT/koto" run -d --name node --replicas 30 --profile ai-agent node-npm:latest
"$ROOT/koto" run -d --name py   --replicas 40 --profile ai-agent python-pypi:latest
"$ROOT/koto" ps -a --selector koto.replica.group=py
"$ROOT/koto" host capacity
```

Copy your agent binary/script into the image (`copy:` in the
per-agent firecracker-build.yml) before building for real use; the examples ship
a placeholder command so the policy shape builds as-is.
