# app-db example

Public bases declared `from: oci://...` = explicit pull on first build.

```bash
ROOT="$(git rev-parse --show-toplevel)"; cd "$ROOT"
CGO_ENABLED=0 go build -o koto ./cmd/koto
# put your static app binary at examples/app-db/app first
"$ROOT/koto" build -f examples/app-db/firecracker-build.yml examples/app-db
"$ROOT/koto" apply -f examples/app-db/firecracker.yml
"$ROOT/koto" ps -a
curl http://127.0.0.1:8080/
# db is not reachable from the host or LAN: no published port,
# networking.firewall allow_in only from the app VM (172.30.0.12).
"$ROOT/koto" delete -f examples/app-db/firecracker.yml --force
```

Notes: `depends_on` in apply is start order only — the app must
retry-connect to Postgres/Redis. Backup today is cold:
stop db, `koto volume backup pgdata`. Password is plaintext env
(secrets wiring is on the roadmap in docs/SCALE.md).
