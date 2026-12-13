# Future CLI notes

These notes are not part of the v1 command contract. Keep historical names and
later-version behavior here so the v1 release reference describes only the
commands intended for the v1 release.

## Deferred top-level commands

These are not accepted as top-level commands in the v1 CLI. Their v1-scoped
counterparts remain available where listed in `koto-cli-docker-v1-release.md`
(for example, `koto image convert` and `koto vm commit`).

```text
koto convert
koto deploy
koto replica *
koto rollout *
koto service *
koto route *
koto secret *
koto config *
koto job *
koto cron *
koto ssh
koto tunnel
koto ui
koto guest *
koto node *
koto context *
koto project *
koto os *
koto profile *
koto security *
koto token *
koto commit
koto vm migrate *
```

`koto vm migrate` needs a multi-host transfer and coordination design; it is
not part of the single-host v1 release.

## Alias and duplicate rules (version 2)

| Rule | Result |
|---|---|
| `koto logs`, `koto top`, `koto stats`, and `koto doctor` each appear once | Section 20 and 2 hold the canonical or alias form. Duplicates removed. |
| `koto scale` (generic) | Calls the resource's own scale command. |
| `koto vm env *` | Writes metadata. Does not use the guest agent. |
| `koto vm shutdown` | Uses the guest agent when present. Falls back to `koto vm reboot` or `halt` behaviour when no agent exists. |

## Historical command-name mapping

| Old name (v2) | New name (v3) |
|---|---|
| `koto machine inspect / info / metadata` | `koto vm instance-info / koto vm mmds show` |
| `koto machine cpu, memory, cpu set, memory set` | `koto vm machine-config show / set` |
| `koto machine smt, dirty-pages, huge-pages set` | `koto vm machine-config set (flags)` |
| `koto machine patch` | `koto vm machine-config patch` |
| `koto machine boot, boot set` | `koto vm boot-source show / set` |
| `koto machine cpu-template set, cpu-config` | `koto vm cpu-config show / set` |
| `koto machine memory-hotplug` | `koto vm hotplug-memory *` |
| `koto machine balloon, balloon set, balloon hinting, reporting` | `koto vm balloon show / set / hinting / reporting` |
| `koto machine entropy inspect / set` | `koto vm entropy show / set` |
| `koto machine serial inspect / set` | `koto vm serial show / set` |
| `koto machine logger set` | `koto vm logger set` |
| `koto machine config show / diff / export / apply / validate` | `koto vm config show / diff / export / apply / validate` |
| `koto machine vm-config show` | `koto vm config show` |
| `koto machine api raw` | `koto vm api raw` |
| `koto machine mmds config show / set` | `koto vm mmds config show / set` |
| `koto machine action` | `koto vm action` |
| `koto machine snapshot-type set` | `koto snapshot create (flag --type)` |
| `koto machine version` | `koto firecracker version` |
| `koto drive *` | `koto vm drive *` |
| `koto network iface *` | `koto vm network-interface *` |
| `koto vsock *` | `koto vm vsock *` |
| `koto mmds *` | `koto vm mmds *` |
| `koto vm log-level set` | `koto vm logger set` |
| `koto vm memory-hotplug *` | `koto vm hotplug-memory *` |
| `koto vm balloon stats` | `koto vm balloon statistics` |
| `koto vm vsock inspect` | `koto vm vsock show` |
| `koto vm entropy inspect` | `koto vm entropy show` |
| `koto vm device ls` | Removed; not a Firecracker object. |
