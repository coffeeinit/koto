# package-update

No baked `allow_out` = no access, including `apk update`/`apt update`.
This example bakes only the Alpine CDN. Base declared
`from: oci://alpine:3.20` = explicit pull on first build.

```bash
ROOT="$(git rev-parse --show-toplevel)"; cd "$ROOT"
CGO_ENABLED=0 go build -o koto ./cmd/koto
"$ROOT/koto" build -f examples/package-update/firecracker-build.yml examples/package-update
"$ROOT/koto" run -f examples/package-update/firecracker.yml
```
