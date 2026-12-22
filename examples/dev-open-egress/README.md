# dev-open-egress

`networking.firewall: {mode: allow-all}` = user explicitly opens all
outbound, user responsibility, dev only. See also
`examples/networking-allow-all/`. Base declared `from: oci://alpine:3.20`
= explicit pull on first build.

```bash
ROOT="$(git rev-parse --show-toplevel)"; cd "$ROOT"
CGO_ENABLED=0 go build -o koto ./cmd/koto
"$ROOT/koto" build -f examples/dev-open-egress/firecracker-build.yml examples/dev-open-egress
"$ROOT/koto" run -f examples/dev-open-egress/firecracker.yml
```
