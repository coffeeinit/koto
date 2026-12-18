# Databases on koto: where data lives

Two places data can live: **inside the VM** (image root / overlay) or
**outside the VM** (an ext4 volume mounted at the data directory).
Combined with the two image formats that is four modes:

| Mode | Image | Data dir | Survives restart | Survives `vm rm` + recreate |
|---|---|---|---|---|
| a) ext4-inside | `--format ext4` | inside rootfs | yes | **no** — each VM gets its own copy of the ext4 rootfs, deleted with the VM |
| b) squashfs-overlay | squashfs (default) | overlay upper (per-VM ext4 disk) | yes | **no** — overlay is per-VM, lost on removal |
| c) **squashfs + ext4 volume** | squashfs (default) | `-v NAME:/data/dir` | yes | **yes — recommended** |
| d) ext4 + ext4 volume | `--format ext4` | `-v NAME:/data/dir` | yes | yes (volume part) |

**Recommended pattern (c):** immutable squashfs image + a named ext4
volume for the data directory. The image stays shared/deduped and
read-only; only the volume holds state, and it survives VM removal,
image updates and re-pulls until you explicitly `koto volume rm`.

```bash
koto pull postgres:16-alpine                 # squashfs, read-only
koto volume create --size 10g --format ext4 pgdata
koto run -d --name pg --memory 512MiB \
  -e POSTGRES_PASSWORD=secret \
  -e PGDATA=/var/lib/postgresql/data/pgdata \
  -v pgdata:/var/lib/postgresql/data \
  -p 5432:5432 postgres:16-alpine
```

Same shape for the others:

- **MySQL/MariaDB:** `mariadb:11`, volume at `/var/lib/mysql`,
  `-e MARIADB_ROOT_PASSWORD=secret`.
- **SQLite:** any image with your app, volume at the directory holding
  the `.db` file (e.g. `-v appdata:/data`). SQLite on a volume is
  single-writer: attach it to one VM at a time (koto enforces this for
  ext4 volumes).

Notes:

- Inside-VM modes (a/b) are fine for throwaway/dev databases. Data is
  gone when the VM is removed — that is documented behaviour, not a bug.
- An ext4 image is never written in place: koto clones it per VM
  (reflink/sparse) on first start, so VMs cannot pollute the shared
  image or each other.
- `--writable-overlay VOLUME` is the middle ground: the whole squashfs
  overlay upper (every write anywhere) persists on an ext4 volume.
  Prefer a data-dir volume for databases — smaller, clearer backup unit.
- Back up the volume (`koto volume backup`), not the VM.

Verified by `scripts/koto-test-all.sh` (database section,
`KOTO_TEST_DB=0` to skip): PostgreSQL, MariaDB and SQLite each run all
four modes — write a row, restart, verify; `vm rm`, recreate, verify
present for volume modes and absent for inside-VM modes.
