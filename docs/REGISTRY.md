# koto-registry: local OCI registry for koto images

`koto-registry` (sibling repo, pure Go, OCI Distribution v2) is the
default registry for koto push/search: **`localhost:5000`** when no
registry is configured (`KOTO_REGISTRY` env or `koto registry add`
override it; `koto registry ls` shows the effective default).
Plain HTTP is used for localhost/127.0.0.1 automatically.

## Run the registry

    cd koto-registry
    go run . -listen :5000 -data ./registry-data
    # or: go build -o koto-registry . && ./koto-registry -listen :5000 -data ./registry-data

Endpoints (per koto-registry README): `GET /v2/` probe,
`GET /v2/_catalog` (search), `GET /v2/<repo>/tags/list`,
blob HEAD/GET/DELETE + monolithic/chunked uploads under
`/v2/<repo>/blobs/uploads/`, manifest GET/HEAD/PUT/DELETE under
`/v2/<repo>/manifests/<ref>`, `POST /admin/gc`.

## Push a built image, pull it on a node

    koto build github.com/owner/repo        # or local dir / firecracker.yml
    koto push myapp:latest                  # -> localhost:5000/myapp:latest
    koto registry search myapp              # catalog search on default registry
    koto pull localhost:5000/myapp:latest   # on any node that can reach it
    koto run localhost:5000/myapp:latest

`koto push REPO:TAG` with no registry prefix uses the configured
registry, else `localhost:5000`. Pushed images are koto-native
(image.json + rootfs.squashfs/ext4 in one OCI layer), so pull
restores them byte-identical; standard OCI images from any registry
also pull and convert to squashfs/ext4. Client verified against the
registry API shapes above with a mock-registry round-trip test
(push → catalog search → pull).

## Auth / TLS roadmap

- Today: `koto registry login HOST` stores a token (stdin, never in
  argv/logs); basic-auth is sent when credentials exist; bearer
  challenge flow is handled on pull. Localhost is HTTP by design.
- Next: run koto-registry behind TLS (reverse proxy or native TLS
  flags) for non-localhost use, per-repo tokens/scopes, and
  `KOTO_INSECURE_REGISTRY=1` only as an explicit dev opt-in for
  plain-HTTP LAN registries. Do not expose an unauthenticated
  registry beyond localhost.
