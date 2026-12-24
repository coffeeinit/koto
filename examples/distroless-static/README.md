# distroless-static example

Self-contained: app source in `app-src/`. Public base is declared
`from: oci://...` in the build YAML = explicit pull on first build
(koto never auto-pulls an undeclared base). One block, any cwd in repo:

```bash
ROOT="$(git rev-parse --show-toplevel)"; cd "$ROOT"
CGO_ENABLED=0 go build -o koto ./cmd/koto
cd "$ROOT/examples/distroless-static"
CGO_ENABLED=0 go build -o app ./app-src
"$ROOT/koto" build -f firecracker-build.yml -t distroless-static:latest .
"$ROOT/koto" run -f firecracker.yml
```
