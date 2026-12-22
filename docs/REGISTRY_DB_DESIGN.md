# OCI Registry & Custom DB Engine Architecture (`koto-registry`)

How Docker Registry v2 (`OCI Distribution Specification`) works internally, and how `koto-registry` separates HTTP protocol handling from a pluggable database `StorageEngine`.

---

## 1. How Docker / OCI Registries Work Under the Hood

Every container/microVM registry stores **three distinct entity layers**—never mutable file trees:

1. **Blobs (Immutable Content-Addressable Byte Streams)**
   - Identified strictly by cryptographic digest (`sha256:<64 hex>`).
   - Layers (`.tar.gz` / `.squashfs`) and image config JSON blobs are stored once globally and deduplicated across tags and repositories.
   - Uploaded atomically using the resumable protocol:
     - `POST /v2/<repo>/blobs/uploads/` -> `202 Accepted` (`Docker-Upload-UUID`, `Location`)
     - `PATCH /v2/<repo>/blobs/uploads/<uuid>` -> appends chunk, verifies `Content-Range`
     - `PUT /v2/<repo>/blobs/uploads/<uuid>?digest=sha256:...` -> hashes full stream, verifies digest match, commits CAS blob (`201 Created`)

2. **Manifests (Immutable Dependency Graphs)**
   - JSON document (`application/vnd.oci.image.manifest.v1+json` or `index.v1+json`) listing `config.digest` and ordered `layers[].digest`.
   - Stored by its own content hash (`sha256(manifestPayload)`).
   - Pushing a manifest extracts its referenced blob digests so the DB engine knows which blobs are reachable.

3. **Tags (Mutable Pointers inside a Repository)**
   - A tag (`latest`, `3.20`, `v1`) is simply a small database row mapping `(repository, tag) -> manifest_digest`.
   - Tag updates (`koto push ...:latest`) swap a single digest pointer inside an ACID transaction without rewriting layers.

---

## 2. Database Schema Blueprint for a Custom DB Engine

Whether you back `koto-registry` with your own B-tree/LSM KV engine, PostgreSQL, or SQLite, implement `engine.StorageEngine` (`koto-registry/engine/engine.go`) around these 6 tables/buckets:

| Table / Keyspace | Primary Key | Value / Columns | Role |
| :--- | :--- | :--- | :--- |
| `repositories` | `name` | `created_at, updated_at` | Catalog listing (`GET /v2/_catalog`) |
| `blobs` | `digest` | `size, media_type, storage_key, created_at` | CAS deduplicated layer & config index |
| `manifests` | `(repo, digest)` | `media_type, payload, subject, created_at` | Immutable OCI manifest store |
| `manifest_refs` | `(repo, manifest_digest, child_digest)` | `kind (config \| layer \| child_manifest)` | Foreign-key reachability graph for GC |
| `tags` | `(repo, tag)` | `digest, updated_at` | Atomic tag -> manifest pointer swap |
| `upload_sessions` | `uuid` | `repo, offset, temp_key, created_at` | Resumable chunked blob uploads |

### Why Separate Metadata DB + Blob Object Store?
- **Small transactional state** (`repositories`, `tags`, `manifests`, `manifest_refs`, `blobs` metadata, `upload_sessions`) benefits from ACID transactions, WAL recovery, and fast key lookups in your custom DB engine.
- **Large binary payloads** (gigabytes of SquashFS / tarball layers) stream cleanly directly to disk, S3, or large-value SSTables/extents keyed by `sha256:<hex>` without bloating your metadata B-tree/WAL pages.

---

## 3. Built-in `WALEngine` Reference Implementation

`koto-registry/engine/waldb.go` ships a zero-dependency embedded engine to prove the contract end-to-end:

1. **Write-Ahead Log (`wal.log`)**: Every mutation (`put_blob`, `put_manifest`, `set_tag`, `del_tag`, `del_manifest`, `del_blob`, `put_upload`, `del_upload`) appends a fsynced JSON log record before mutating memory.
2. **Atomic Index Compaction (`index.json`)**: Flushes snapshots via temp-file + `os.Rename` and replays trailing WAL entries on startup.
3. **Mark-and-Sweep Garbage Collection (`POST /admin/gc`)**: Walks all live `tags` -> manifests (including nested OCI indexes) -> marks reachable `manifest_refs` -> deletes unreferenced `blobs`.

---

## 4. Running `koto-registry` with `koto`

```bash
# Terminal 1: start the local registry backed by WALEngine
cd koto-registry
go run . -listen :5000 -data ./registry-data

# Terminal 2: register it in Koto, search catalog, build from firecracker.yml, push/pull images
koto registry add local http://127.0.0.1:5000
koto build -f firecracker.yml -t 127.0.0.1:5000/sandboxes/py-sandbox:latest .
koto push 127.0.0.1:5000/sandboxes/py-sandbox:latest
koto registry search py-sandbox
koto run 127.0.0.1:5000/sandboxes/py-sandbox:latest

# Reclaim untagged orphan blobs
curl -X POST http://127.0.0.1:5000/admin/gc
```
