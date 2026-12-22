# app-db example

```bash
# put your static app binary at examples/app-db/app first
koto build -f examples/app-db/firecracker-build.yml examples/app-db
koto apply -f examples/app-db/firecracker.yml
koto ps -a
curl http://127.0.0.1:8080/
# db is not reachable from the host or LAN: no published port,
# networking.firewall allow_in only from the app VM (172.30.0.12).
koto delete -f examples/app-db/firecracker.yml --force
```

Notes: `depends_on` in apply is start order only — the app must
retry-connect to Postgres/Redis. Backup today is cold:
stop db, `koto volume backup pgdata`. Password is plaintext env
(secrets wiring is on the roadmap in docs/SCALE.md).
