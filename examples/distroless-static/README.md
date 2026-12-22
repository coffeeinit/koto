# distroless-static example

Self-contained: app source in `app-src/`, build the static binary first, then the image, then run.

```bash
# from repo root, build koto once:
CGO_ENABLED=0 go build -o koto ./cmd/koto
cd examples/distroless-static
CGO_ENABLED=0 go build -o app ./app-src
../../koto build -f firecracker-build.yml -t distroless-static:latest .
../../koto run -f firecracker.yml
```
