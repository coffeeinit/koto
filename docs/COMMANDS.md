# Koto v1 command matrix

Generated inventory of every leaf/alias command promised by
`docs/koto-cli-docker-v1-release.md`, checked against the actual CLI
(dispatch + group handlers + help). Drift guard: `commands_test.go`
fails if doc and registry (`internal/cli/commands.go`) disagree.
Run it: `make commands-check`.

Koto is a CLI layer over Firecracker + host Linux networking, not a
new VMM/firewall: Firecracker provides microVM/jailer/seccomp/vsock/
snapshot, Linux provides TAP/bridge/nft/DNS, koto translates domain
`allow_out`/`allow_in` into host DNS + per-VM nft IP rules.

**Total: 385 commands.** blocked-no-kvm: 82, implemented+tested: 211, implemented-untested: 90, stub-notbuilt: 2.

Status meaning: `implemented+tested` = routed, validated, unit/mock
tests cover it; `implemented-untested` = routed and smoke-probed
(--help/no-args), no direct test found; `blocked-no-kvm` = routed
and validated, operation needs a running VM/Firecracker/KVM host to
prove (Appendix B / guest-agent / lifecycle); `stub-notbuilt` =
explicit clear error, not implemented. §31 non-goals (multi-node,
Kubernetes, live migration, etc.) are not commands and not built.

| Command | Status |
|---|---|
| `koto agent install` | blocked-no-kvm |
| `koto agent logs` | implemented+tested |
| `koto agent restart` | blocked-no-kvm |
| `koto agent status` | implemented+tested |
| `koto apply` | implemented+tested |
| `koto attach` | blocked-no-kvm |
| `koto build` | implemented+tested |
| `koto build cache ls` | implemented-untested |
| `koto build cache prune` | implemented-untested |
| `koto checkpoint create` | blocked-no-kvm |
| `koto checkpoint ls` | implemented+tested |
| `koto checkpoint restore` | blocked-no-kvm |
| `koto completion bash` | implemented+tested |
| `koto completion fish` | implemented-untested |
| `koto completion zsh` | implemented-untested |
| `koto compose build` | implemented+tested |
| `koto compose config` | implemented+tested |
| `koto compose down` | implemented+tested |
| `koto compose exec` | blocked-no-kvm |
| `koto compose logs` | implemented+tested |
| `koto compose ps` | implemented+tested |
| `koto compose pull` | implemented+tested |
| `koto compose restart` | blocked-no-kvm |
| `koto compose rm` | implemented+tested |
| `koto compose start` | blocked-no-kvm |
| `koto compose stop` | blocked-no-kvm |
| `koto compose top` | implemented+tested |
| `koto compose up` | blocked-no-kvm |
| `koto console attach` | blocked-no-kvm |
| `koto console detach` | implemented+tested |
| `koto console inspect` | implemented+tested |
| `koto console logs` | implemented+tested |
| `koto cp` | blocked-no-kvm |
| `koto cpu-template helper` | implemented-untested |
| `koto cpu-template list` | implemented+tested |
| `koto cpu-template validate` | implemented+tested |
| `koto create` | implemented+tested |
| `koto debug` | blocked-no-kvm |
| `koto delete` | implemented+tested |
| `koto diff` | implemented+tested |
| `koto doctor` | implemented+tested |
| `koto exec` | blocked-no-kvm |
| `koto firecracker describe-snapshot` | implemented-untested |
| `koto firecracker info` | implemented+tested |
| `koto firecracker seccomp inspect` | implemented+tested |
| `koto firecracker start` | blocked-no-kvm |
| `koto firecracker stop` | blocked-no-kvm |
| `koto firecracker version` | implemented+tested |
| `koto get vm` | implemented+tested |
| `koto help` | implemented+tested |
| `koto host top` | blocked-no-kvm |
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
| `koto image mount` | implemented-untested |
| `koto image promote` | implemented-untested |
| `koto image prune` | implemented-untested |
| `koto image pull` | implemented+tested |
| `koto image push` | implemented+tested |
| `koto image rebuild` | implemented-untested |
| `koto image ref` | implemented-untested |
| `koto image rm` | implemented+tested |
| `koto image save` | implemented+tested |
| `koto image size` | implemented+tested |
| `koto image tag` | implemented+tested |
| `koto image unlabel` | implemented-untested |
| `koto image unmount` | implemented-untested |
| `koto image verify` | implemented+tested |
| `koto images` | implemented+tested |
| `koto init` | implemented+tested |
| `koto inspect` | implemented+tested |
| `koto install` | implemented+tested |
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
| `koto kernel add` | implemented+tested |
| `koto kernel inspect` | implemented+tested |
| `koto kernel ls` | implemented+tested |
| `koto kernel rm` | implemented+tested |
| `koto kill` | blocked-no-kvm |
| `koto load` | implemented+tested |
| `koto login` | implemented+tested |
| `koto logout` | implemented+tested |
| `koto logs` | implemented+tested |
| `koto metrics firecracker` | implemented+tested |
| `koto metrics host` | implemented+tested |
| `koto metrics node` | implemented+tested |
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
| `koto pause` | blocked-no-kvm |
| `koto port` | implemented+tested |
| `koto port inspect` | implemented+tested |
| `koto port ls` | implemented+tested |
| `koto port publish` | implemented+tested |
| `koto port rm` | implemented+tested |
| `koto port update` | implemented+tested |
| `koto port-forward` | implemented+tested |
| `koto preset create` | implemented+tested |
| `koto preset inspect` | implemented+tested |
| `koto preset ls` | implemented+tested |
| `koto preset rm` | implemented+tested |
| `koto ps` | implemented+tested |
| `koto pull` | implemented+tested |
| `koto push` | implemented+tested |
| `koto registry add` | implemented+tested |
| `koto registry inspect` | implemented+tested |
| `koto registry login` | implemented+tested |
| `koto registry logout` | implemented+tested |
| `koto registry ls` | implemented+tested |
| `koto registry rm` | implemented+tested |
| `koto registry search` | implemented+tested |
| `koto rename` | implemented+tested |
| `koto rm` | implemented+tested |
| `koto rmi` | implemented+tested |
| `koto run` | blocked-no-kvm |
| `koto save` | implemented+tested |
| `koto snapshot create` | blocked-no-kvm |
| `koto snapshot export` | implemented+tested |
| `koto snapshot import` | implemented-untested |
| `koto snapshot inspect` | implemented+tested |
| `koto snapshot ls` | implemented+tested |
| `koto snapshot prune` | implemented-untested |
| `koto snapshot restore` | blocked-no-kvm |
| `koto snapshot-editor edit-memory` | implemented-untested |
| `koto snapshot-editor info-vmstate` | implemented-untested |
| `koto snapshot-editor rebase` | implemented-untested |
| `koto start` | blocked-no-kvm |
| `koto stats` | blocked-no-kvm |
| `koto stop` | blocked-no-kvm |
| `koto system df` | implemented-untested |
| `koto system info` | implemented+tested |
| `koto system logs` | implemented+tested |
| `koto system logs export` | implemented+tested |
| `koto system prune` | implemented-untested |
| `koto system restart` | implemented+tested |
| `koto system start` | implemented+tested |
| `koto system status` | implemented+tested |
| `koto system stop` | implemented+tested |
| `koto tag` | implemented+tested |
| `koto top` | blocked-no-kvm |
| `koto uninstall` | implemented+tested |
| `koto unpause` | blocked-no-kvm |
| `koto update` | implemented+tested |
| `koto upgrade` | stub-notbuilt |
| `koto version` | implemented+tested |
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
| `koto vm vsock listen` | stub-notbuilt |
| `koto vm vsock ls` | implemented+tested |
| `koto vm vsock rm` | implemented+tested |
| `koto vm vsock set` | implemented+tested |
| `koto vm vsock show` | implemented+tested |
| `koto vm wait` | blocked-no-kvm |
| `koto vm wait-healthy` | blocked-no-kvm |
| `koto volume attach` | implemented+tested |
| `koto volume backup` | implemented-untested |
| `koto volume check` | implemented+tested |
| `koto volume clone` | implemented-untested |
| `koto volume cp` | implemented+tested |
| `koto volume create` | implemented+tested |
| `koto volume detach` | implemented+tested |
| `koto volume format` | implemented-untested |
| `koto volume inspect` | implemented+tested |
| `koto volume ls` | implemented+tested |
| `koto volume mount` | implemented-untested |
| `koto volume prune` | implemented-untested |
| `koto volume resize` | implemented+tested |
| `koto volume restore` | implemented+tested |
| `koto volume rm` | implemented+tested |
| `koto volume snapshot create` | implemented+tested |
| `koto volume snapshot ls` | implemented+tested |
| `koto volume unmount` | implemented-untested |
| `koto volume usage` | implemented+tested |
| `koto wait` | blocked-no-kvm |
