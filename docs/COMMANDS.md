# Koto commands

Generated inventory, verified 2026-12-22 against the built binary:
every command below answers `koto <command> --help` with exit 0 and creates no state.
Registry source: `internal/cli/commands.go` (`cli.V1Commands`); drift guard: `make commands-check`.
Full reference: [koto-cli-docker-v1-release.md](koto-cli-docker-v1-release.md). No-auto rules: [NO-AUTO-AUDIT.md](NO-AUTO-AUDIT.md).

Total: **376 commands** — 201 implemented+tested, 90 implemented-untested, 85 blocked-no-KVM (live boot needs a KVM host).

## agent (4)

| Command | Status |
|---|---|
| `koto agent install` | blocked-no-kvm |
| `koto agent logs` | implemented+tested |
| `koto agent restart` | blocked-no-kvm |
| `koto agent status` | implemented+tested |

## apply (1)

| Command | Status |
|---|---|
| `koto apply` | implemented+tested |

## attach (1)

| Command | Status |
|---|---|
| `koto attach` | blocked-no-kvm |

## build (3)

| Command | Status |
|---|---|
| `koto build` | implemented+tested |
| `koto build cache ls` | implemented-untested |
| `koto build cache prune` | implemented-untested |

## checkpoint (3)

| Command | Status |
|---|---|
| `koto checkpoint create` | blocked-no-kvm |
| `koto checkpoint ls` | implemented+tested |
| `koto checkpoint restore` | blocked-no-kvm |

## completion (3)

| Command | Status |
|---|---|
| `koto completion bash` | implemented+tested |
| `koto completion fish` | implemented-untested |
| `koto completion zsh` | implemented-untested |

## compose (12)

| Command | Status |
|---|---|
| `koto compose build` | implemented+tested |
| `koto compose config` | implemented+tested |
| `koto compose down` | implemented+tested |
| `koto compose exec` | blocked-no-kvm |
| `koto compose logs` | implemented+tested |
| `koto compose ps` | implemented+tested |
| `koto compose restart` | blocked-no-kvm |
| `koto compose rm` | implemented+tested |
| `koto compose start` | blocked-no-kvm |
| `koto compose stop` | blocked-no-kvm |
| `koto compose top` | implemented+tested |
| `koto compose up` | blocked-no-kvm |

## console (4)

| Command | Status |
|---|---|
| `koto console attach` | blocked-no-kvm |
| `koto console detach` | implemented+tested |
| `koto console inspect` | implemented+tested |
| `koto console logs` | implemented+tested |

## cp (1)

| Command | Status |
|---|---|
| `koto cp` | removed: bare VM, scp root@<vm-ip> yourself |

## cpu-template (3)

| Command | Status |
|---|---|
| `koto cpu-template helper` | implemented-untested |
| `koto cpu-template list` | implemented+tested |
| `koto cpu-template validate` | implemented+tested |

## create (1)

| Command | Status |
|---|---|
| `koto create` | implemented+tested |

## debug (1)

| Command | Status |
|---|---|
| `koto debug` | blocked-no-kvm |

## delete (1)

| Command | Status |
|---|---|
| `koto delete` | implemented+tested |

## diff (1)

| Command | Status |
|---|---|
| `koto diff` | implemented+tested |

## diagnose (1)

| Command | Status |
|---|---|
| `koto diagnose` | implemented+tested |

## doctor (1)

| Command | Status |
|---|---|
| `koto doctor` | implemented+tested |

## exec (1)

| Command | Status |
|---|---|
| `koto exec` | removed: bare VM, ssh root@<vm-ip> yourself |

## firecracker (6)

| Command | Status |
|---|---|
| `koto firecracker describe-snapshot` | implemented-untested |
| `koto firecracker info` | implemented+tested |
| `koto firecracker seccomp inspect` | implemented+tested |
| `koto firecracker start` | blocked-no-kvm |
| `koto firecracker stop` | blocked-no-kvm |
| `koto firecracker version` | implemented+tested |

## get (1)

| Command | Status |
|---|---|
| `koto get vm` | implemented+tested |

## help (1)

| Command | Status |
|---|---|
| `koto help` | implemented+tested |

## host (1)

| Command | Status |
|---|---|
| `koto host top` | blocked-no-kvm |

## image (32)

| Command | Status |
|---|---|
| `koto image annotate` | implemented-untested |
| `koto image cache clear` | implemented-untested |
| `koto image cat` | implemented-untested |
| `koto image config` | implemented+tested |
| `koto image convert` | implemented+tested |
| `koto image deprecate` | implemented-untested |
| `koto image diff` | implemented+tested |
| `koto image digest` | implemented+tested |
| `koto image export` | implemented+tested |
| `koto image export-rootfs` | implemented-untested |
| `koto image history` | implemented-untested |
| `koto image import` | implemented-untested |
| `koto image inspect` | implemented+tested |
| `koto image instances` | implemented-untested |
| `koto image label` | implemented-untested |
| `koto image layers` | implemented+tested |
| `koto image load` | implemented+tested |
| `koto image ls` | implemented+tested |
| `koto image ls-files` | implemented-untested |
| `koto image mount` | removed: offline image file only, guest files via ssh |
| `koto image promote` | implemented-untested |
| `koto image prune` | implemented-untested |
| `koto image pull` | implemented+tested |
| `koto image rebuild` | implemented-untested |
| `koto image ref` | implemented-untested |
| `koto image rm` | implemented+tested |
| `koto image save` | implemented+tested |
| `koto image size` | implemented+tested |
| `koto image tag` | implemented+tested |
| `koto image unlabel` | implemented-untested |
| `koto image unmount` | implemented-untested |
| `koto image verify` | implemented+tested |

## images (1)

| Command | Status |
|---|---|
| `koto images` | implemented+tested |

## init (1)

| Command | Status |
|---|---|
| `koto init` | implemented+tested |

## inspect (1)

| Command | Status |
|---|---|
| `koto inspect` | implemented+tested |

## install (1)

| Command | Status |
|---|---|
| `koto install` | implemented+tested |

## jailer (11)

| Command | Status |
|---|---|
| `koto jailer cgroups` | implemented-untested |
| `koto jailer cleanup` | implemented-untested |
| `koto jailer config set` | implemented+tested |
| `koto jailer inspect` | implemented+tested |
| `koto jailer limits` | implemented+tested |
| `koto jailer logs` | implemented+tested |
| `koto jailer netns` | implemented-untested |
| `koto jailer start` | blocked-no-kvm |
| `koto jailer status` | implemented+tested |
| `koto jailer stop` | blocked-no-kvm |
| `koto jailer verify` | implemented+tested |

## kernel (4)

| Command | Status |
|---|---|
| `koto kernel add` | implemented+tested |
| `koto kernel inspect` | implemented+tested |
| `koto kernel ls` | implemented+tested |
| `koto kernel rm` | implemented+tested |

## kill (1)

| Command | Status |
|---|---|
| `koto kill` | blocked-no-kvm |

## load (1)

| Command | Status |
|---|---|
| `koto load` | implemented+tested |

## logs (1)

| Command | Status |
|---|---|
| `koto logs` | implemented+tested |

## metrics (3)

| Command | Status |
|---|---|
| `koto metrics firecracker` | implemented+tested |
| `koto metrics host` | implemented+tested |
| `koto metrics node` | implemented+tested |

## network (42)

| Command | Status |
|---|---|
| `koto network bridge create` | implemented-untested |
| `koto network bridge ls` | implemented-untested |
| `koto network bridge rm` | implemented-untested |
| `koto network connect` | implemented-untested |
| `koto network create` | implemented+tested |
| `koto network disconnect` | implemented-untested |
| `koto network dns` | implemented-untested |
| `koto network firewall add` | implemented-untested |
| `koto network firewall ls` | implemented-untested |
| `koto network firewall rm` | implemented-untested |
| `koto network group attach` | implemented+tested |
| `koto network group create` | implemented+tested |
| `koto network group detach` | implemented+tested |
| `koto network group inspect` | implemented+tested |
| `koto network group ls` | implemented+tested |
| `koto network group rm` | implemented+tested |
| `koto network inspect` | implemented+tested |
| `koto network ip alloc` | implemented-untested |
| `koto network ip ls` | implemented-untested |
| `koto network ip release` | implemented-untested |
| `koto network ls` | implemented+tested |
| `koto network nat disable` | implemented+tested |
| `koto network nat enable` | implemented+tested |
| `koto network policy attach` | implemented-untested |
| `koto network policy create` | implemented-untested |
| `koto network policy detach` | implemented-untested |
| `koto network policy ls` | implemented-untested |
| `koto network policy rm` | implemented-untested |
| `koto network policy rule add` | implemented-untested |
| `koto network policy rule ls` | implemented-untested |
| `koto network policy rule rm` | implemented-untested |
| `koto network policy update` | implemented-untested |
| `koto network prune` | implemented-untested |
| `koto network rate-limit set` | implemented+tested |
| `koto network rm` | implemented+tested |
| `koto network route add` | implemented-untested |
| `koto network route ls` | implemented-untested |
| `koto network route rm` | implemented-untested |
| `koto network tap create` | implemented+tested |
| `koto network tap ls` | implemented+tested |
| `koto network tap rm` | implemented+tested |
| `koto network update` | implemented+tested |

## pause (1)

| Command | Status |
|---|---|
| `koto pause` | blocked-no-kvm |

## port (6)

| Command | Status |
|---|---|
| `koto port` | implemented+tested |
| `koto port inspect` | implemented+tested |
| `koto port ls` | implemented+tested |
| `koto port publish` | implemented+tested |
| `koto port rm` | implemented+tested |
| `koto port update` | implemented+tested |

## port-forward (1)

| Command | Status |
|---|---|
| `koto port-forward` | implemented+tested |

## preset (4)

| Command | Status |
|---|---|
| `koto preset create` | implemented+tested |
| `koto preset inspect` | implemented+tested |
| `koto preset ls` | implemented+tested |
| `koto preset rm` | implemented+tested |

## ps (1)

| Command | Status |
|---|---|
| `koto ps` | implemented+tested |

## pull (1)

| Command | Status |
|---|---|
| `koto pull` | implemented+tested |

## rename (1)

| Command | Status |
|---|---|
| `koto rename` | implemented+tested |

## rm (1)

| Command | Status |
|---|---|
| `koto rm` | implemented+tested |

## rmi (1)

| Command | Status |
|---|---|
| `koto rmi` | implemented+tested |

## run (1)

| Command | Status |
|---|---|
| `koto run` | blocked-no-kvm |

## save (1)

| Command | Status |
|---|---|
| `koto save` | implemented+tested |

## snapshot (7)

| Command | Status |
|---|---|
| `koto snapshot create` | blocked-no-kvm |
| `koto snapshot export` | implemented+tested |
| `koto snapshot import` | implemented-untested |
| `koto snapshot inspect` | implemented+tested |
| `koto snapshot ls` | implemented+tested |
| `koto snapshot prune` | implemented-untested |
| `koto snapshot restore` | blocked-no-kvm |

## snapshot-editor (3)

| Command | Status |
|---|---|
| `koto snapshot-editor edit-memory` | implemented-untested |
| `koto snapshot-editor info-vmstate` | implemented-untested |
| `koto snapshot-editor rebase` | implemented-untested |

## start (1)

| Command | Status |
|---|---|
| `koto start` | blocked-no-kvm |

## stats (1)

| Command | Status |
|---|---|
| `koto stats` | blocked-no-kvm |

## stop (1)

| Command | Status |
|---|---|
| `koto stop` | blocked-no-kvm |

## system (9)

| Command | Status |
|---|---|
| `koto system df` | implemented-untested |
| `koto system info` | implemented+tested |
| `koto system logs` | implemented+tested |
| `koto system logs export` | implemented+tested |
| `koto system prune` | implemented-untested |
| `koto system restart` | implemented+tested |
| `koto system start` | implemented+tested |
| `koto system status` | implemented+tested |
| `koto system stop` | implemented+tested |

## tag (1)

| Command | Status |
|---|---|
| `koto tag` | implemented+tested |

## top (1)

| Command | Status |
|---|---|
| `koto top` | blocked-no-kvm |

## uninstall (1)

| Command | Status |
|---|---|
| `koto uninstall` | implemented+tested |

## unpause (1)

| Command | Status |
|---|---|
| `koto unpause` | blocked-no-kvm |

## update (1)

| Command | Status |
|---|---|
| `koto update` | implemented+tested |

## upgrade (1)

| Command | Status |
|---|---|
| `koto upgrade` | implemented+tested |

## version (1)

| Command | Status |
|---|---|
| `koto version` | implemented+tested |

## vm (158)

| Command | Status |
|---|---|
| `koto vm action` | blocked-no-kvm |
| `koto vm annotate` | implemented-untested |
| `koto vm api raw` | implemented+tested |
| `koto vm attach` | blocked-no-kvm |
| `koto vm balloon hinting start` | blocked-no-kvm |
| `koto vm balloon hinting status` | blocked-no-kvm |
| `koto vm balloon hinting stop` | blocked-no-kvm |
| `koto vm balloon reporting disable` | blocked-no-kvm |
| `koto vm balloon reporting enable` | blocked-no-kvm |
| `koto vm balloon set` | blocked-no-kvm |
| `koto vm balloon show` | blocked-no-kvm |
| `koto vm balloon stats` | blocked-no-kvm |
| `koto vm boot-args set` | implemented-untested |
| `koto vm boot-source set` | implemented+tested |
| `koto vm boot-source show` | implemented+tested |
| `koto vm clone` | implemented-untested |
| `koto vm commit` | implemented-untested |
| `koto vm config` | blocked-no-kvm |
| `koto vm config apply` | implemented+tested |
| `koto vm config diff` | implemented+tested |
| `koto vm config export` | implemented+tested |
| `koto vm config show` | implemented+tested |
| `koto vm config validate` | implemented+tested |
| `koto vm console` | blocked-no-kvm |
| `koto vm cp` | implemented+tested |
| `koto vm cpu-config set` | blocked-no-kvm |
| `koto vm cpu-config show` | implemented-untested |
| `koto vm create` | implemented+tested |
| `koto vm debug` | blocked-no-kvm |
| `koto vm device-passthrough add` | blocked-no-kvm |
| `koto vm device-passthrough inspect` | implemented+tested |
| `koto vm device-passthrough ls` | implemented+tested |
| `koto vm device-passthrough rm` | blocked-no-kvm |
| `koto vm diff` | implemented+tested |
| `koto vm drive attach` | blocked-no-kvm |
| `koto vm drive blk-size set` | implemented-untested |
| `koto vm drive cache set` | implemented-untested |
| `koto vm drive detach` | blocked-no-kvm |
| `koto vm drive discard set` | implemented-untested |
| `koto vm drive dmb-size set` | implemented-untested |
| `koto vm drive grow-fs` | blocked-no-kvm |
| `koto vm drive image-format set` | implemented-untested |
| `koto vm drive inspect` | implemented+tested |
| `koto vm drive io-engine set` | implemented-untested |
| `koto vm drive ls` | implemented+tested |
| `koto vm drive num-queues set` | implemented-untested |
| `koto vm drive partuuid set` | implemented-untested |
| `koto vm drive path set` | implemented+tested |
| `koto vm drive rate-limit` | implemented+tested |
| `koto vm drive rate-limit rm` | implemented+tested |
| `koto vm drive rate-limit set` | implemented+tested |
| `koto vm drive readonly set` | implemented-untested |
| `koto vm drive resize` | implemented+tested |
| `koto vm drive set-root` | implemented-untested |
| `koto vm drive topology` | blocked-no-kvm |
| `koto vm drive topology set` | blocked-no-kvm |
| `koto vm drive update` | implemented+tested |
| `koto vm enclave set` | blocked-no-kvm |
| `koto vm enclave show` | implemented+tested |
| `koto vm entropy set` | blocked-no-kvm |
| `koto vm entropy show` | implemented+tested |
| `koto vm env ls` | implemented+tested |
| `koto vm env set` | implemented+tested |
| `koto vm env unset` | implemented-untested |
| `koto vm events` | implemented+tested |
| `koto vm exec` | blocked-no-kvm |
| `koto vm export` | implemented+tested |
| `koto vm halt` | blocked-no-kvm |
| `koto vm health` | blocked-no-kvm |
| `koto vm health-check set` | blocked-no-kvm |
| `koto vm hotplug-memory set` | blocked-no-kvm |
| `koto vm hotplug-memory show` | blocked-no-kvm |
| `koto vm inspect` | implemented+tested |
| `koto vm instance-info` | blocked-no-kvm |
| `koto vm ip` | implemented-untested |
| `koto vm jailer inspect` | implemented+tested |
| `koto vm kernel inspect` | implemented+tested |
| `koto vm kernel set` | implemented+tested |
| `koto vm kill` | blocked-no-kvm |
| `koto vm label` | implemented-untested |
| `koto vm lock` | implemented-untested |
| `koto vm logger set` | implemented+tested |
| `koto vm logs` | implemented+tested |
| `koto vm ls` | implemented+tested |
| `koto vm machine-config patch` | implemented+tested |
| `koto vm machine-config set` | implemented+tested |
| `koto vm machine-config show` | implemented+tested |
| `koto vm metrics` | implemented+tested |
| `koto vm metrics export` | implemented+tested |
| `koto vm metrics flush` | blocked-no-kvm |
| `koto vm mmds config set` | implemented+tested |
| `koto vm mmds config show` | implemented+tested |
| `koto vm mmds disable` | implemented+tested |
| `koto vm mmds enable` | implemented+tested |
| `koto vm mmds get` | implemented+tested |
| `koto vm mmds inspect` | implemented+tested |
| `koto vm mmds set` | implemented+tested |
| `koto vm mmds show` | implemented+tested |
| `koto vm mmds version set` | implemented+tested |
| `koto vm network add` | implemented+tested |
| `koto vm network ls` | implemented+tested |
| `koto vm network remove` | implemented+tested |
| `koto vm network-interface add` | implemented+tested |
| `koto vm network-interface ls` | implemented+tested |
| `koto vm network-interface mac set` | implemented+tested |
| `koto vm network-interface rate-limit rm` | implemented+tested |
| `koto vm network-interface rate-limit set` | implemented+tested |
| `koto vm network-interface rm` | implemented+tested |
| `koto vm hibernate` | blocked-no-kvm |
| `koto vm pause` | blocked-no-kvm |
| `koto vm pmem add` | blocked-no-kvm |
| `koto vm pmem inspect` | implemented+tested |
| `koto vm pmem ls` | implemented+tested |
| `koto vm pmem rate-limit set` | implemented+tested |
| `koto vm pmem rm` | blocked-no-kvm |
| `koto vm ports` | implemented-untested |
| `koto vm preset apply` | implemented+tested |
| `koto vm protect` | implemented-untested |
| `koto vm reboot` | blocked-no-kvm |
| `koto vm rename` | implemented+tested |
| `koto vm resize` | implemented+tested |
| `koto vm restart` | blocked-no-kvm |
| `koto vm restart-policy set` | implemented-untested |
| `koto vm rm` | implemented+tested |
| `koto vm rootfs inspect` | implemented+tested |
| `koto vm rootfs set` | implemented+tested |
| `koto vm run` | blocked-no-kvm |
| `koto vm serial set` | blocked-no-kvm |
| `koto vm serial show` | implemented-untested |
| `koto vm shutdown` | blocked-no-kvm |
| `koto vm snapshot create` | blocked-no-kvm |
| `koto vm snapshot ls` | implemented+tested |
| `koto vm snapshot restore` | blocked-no-kvm |
| `koto vm snapshot rm` | implemented+tested |
| `koto vm start` | blocked-no-kvm |
| `koto vm stats` | blocked-no-kvm |
| `koto vm stop` | blocked-no-kvm |
| `koto vm top` | blocked-no-kvm |
| `koto vm unlabel` | implemented-untested |
| `koto vm unlock` | implemented-untested |
| `koto vm unpause` | blocked-no-kvm |
| `koto vm unprotect` | implemented-untested |
| `koto vm up` | blocked-no-kvm |
| `koto vm update` | implemented+tested |
| `koto vm volume add` | implemented+tested |
| `koto vm volume ls` | implemented+tested |
| `koto vm volume remove` | implemented+tested |
| `koto vm vsock connect` | blocked-no-kvm |
| `koto vm vsock exec` | blocked-no-kvm |
| `koto vm vsock inspect` | implemented+tested |
| `koto vm vsock listen` | blocked-no-kvm |
| `koto vm vsock ls` | implemented+tested |
| `koto vm vsock rm` | implemented+tested |
| `koto vm vsock set` | implemented+tested |
| `koto vm vsock show` | implemented+tested |
| `koto vm wait` | blocked-no-kvm |
| `koto vm wake` | blocked-no-kvm |
| `koto vm wait-healthy` | blocked-no-kvm |

## volume (19)

| Command | Status |
|---|---|
| `koto volume attach` | implemented+tested |
| `koto volume backup` | implemented-untested |
| `koto volume check` | implemented+tested |
| `koto volume clone` | implemented-untested |
| `koto volume cp` | removed: no host in-place guest edit, scp yourself / volume backup-restore-clone whole file |
| `koto volume create` | implemented+tested |
| `koto volume detach` | implemented+tested |
| `koto volume format` | implemented-untested |
| `koto volume inspect` | implemented+tested |
| `koto volume ls` | implemented+tested |
| `koto volume mount` | removed: offline volume file only, guest files via ssh |
| `koto volume prune` | implemented-untested |
| `koto volume resize` | implemented+tested |
| `koto volume restore` | implemented+tested |
| `koto volume rm` | implemented+tested |
| `koto volume snapshot create` | implemented+tested |
| `koto volume snapshot ls` | implemented+tested |
| `koto volume unmount` | implemented-untested |
| `koto volume usage` | implemented+tested |

## wait (1)

| Command | Status |
|---|---|
| `koto wait` | blocked-no-kvm |
