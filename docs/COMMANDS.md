# Koto v1 command matrix

Generated inventory of every leaf/alias command promised by
`docs/koto-cli-docker-v1-release.md`, checked against the actual CLI
(dispatch + group handlers + help). Drift guard: `commands_test.go`
fails if doc and registry (`internal/cli/commands.go`) disagree.
Run it: `make commands-check`.

Koto is a CLI for Firecracker microVMs, like Docker CLI for
containers. Firecracker is the VMM; koto calls its API directly
(api.sock + jailer). The one addition: networking mode allowlist
in firecracker.yml, baked into the image, enforced by host TAP/bridge/
nft/DNS. The Firecracker API column names the direct FC call(s)
each VM-touching command maps to; "host CLI only" = image/rootfs/
host setup convenience, no FC call. Reference audit:
docs/REFERENCES.md.

**Total: 385 commands.** blocked-no-kvm: 83, implemented+tested: 212, implemented-untested: 90, stub-notbuilt: 0.

Status meaning: `implemented+tested` = routed, validated, unit/mock
tests cover it; `implemented-untested` = routed and smoke-probed
(--help/no-args), no direct test found; `blocked-no-kvm` = routed
and validated, operation needs a running VM/Firecracker/KVM host to
prove (Appendix B / guest-agent / lifecycle); `stub-notbuilt` =
explicit clear error, not implemented. §31 non-goals (multi-node,
Kubernetes, live migration, etc.) are not commands and not built.

| Command | Status | Firecracker API |
|---|---|---|
| `koto agent install` | blocked-no-kvm | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto agent logs` | implemented+tested | host CLI only (node-agent log file) |
| `koto agent restart` | blocked-no-kvm | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto agent status` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto apply` | implemented+tested | PUT /machine-config + /boot-source + /drives/{id} + /network-interfaces/{id} + /vsock, PUT /actions InstanceStart (jailer exec) |
| `koto attach` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto build` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto build cache ls` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto build cache prune` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto checkpoint create` | blocked-no-kvm | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto checkpoint ls` | implemented+tested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto checkpoint restore` | blocked-no-kvm | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto completion bash` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto completion fish` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto completion zsh` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto compose build` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto compose config` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto compose down` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto compose exec` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto compose logs` | implemented+tested | PUT /logger (host log files) |
| `koto compose ps` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto compose pull` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto compose restart` | blocked-no-kvm | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto compose rm` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto compose start` | blocked-no-kvm | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto compose stop` | blocked-no-kvm | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto compose top` | implemented+tested | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto compose up` | blocked-no-kvm | PUT /machine-config + /boot-source + /drives/{id} + /network-interfaces/{id} + /vsock, PUT /actions InstanceStart (jailer exec) |
| `koto console attach` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto console detach` | implemented+tested | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto console inspect` | implemented+tested | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto console logs` | implemented+tested | PUT /logger (host log files) |
| `koto cp` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto cpu-template helper` | implemented-untested | PUT/GET /machine-config, PUT /cpu-config |
| `koto cpu-template list` | implemented+tested | PUT/GET /machine-config, PUT /cpu-config |
| `koto cpu-template validate` | implemented+tested | PUT/GET /machine-config, PUT /cpu-config |
| `koto create` | implemented+tested | PUT /machine-config + /boot-source + /drives/{id} + /network-interfaces/{id} + /vsock, PUT /actions InstanceStart (jailer exec) |
| `koto debug` | blocked-no-kvm | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto delete` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto diff` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto doctor` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto exec` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto firecracker describe-snapshot` | implemented-untested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto firecracker info` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto firecracker seccomp inspect` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto firecracker start` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto firecracker stop` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto firecracker version` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto get vm` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto help` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto host top` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto image annotate` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image cache clear` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image cat` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image config` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image convert` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image deprecate` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image diff` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image digest` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image export` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image export-rootfs` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image history` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image import` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image inspect` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto image instances` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image label` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image layers` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image load` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image ls` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image ls-files` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image mount` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image promote` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image prune` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image pull` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image push` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image rebuild` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image ref` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image rm` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image save` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image size` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image tag` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image unlabel` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image unmount` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto image verify` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto images` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto init` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto inspect` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto install` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto jailer cgroups` | implemented-untested | jailer exec (chroot/uid/cgroup/seccomp), then api.sock |
| `koto jailer cleanup` | implemented-untested | jailer exec (chroot/uid/cgroup/seccomp), then api.sock |
| `koto jailer config set` | implemented+tested | jailer exec (chroot/uid/cgroup/seccomp), then api.sock |
| `koto jailer inspect` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto jailer limits` | implemented+tested | jailer exec (chroot/uid/cgroup/seccomp), then api.sock |
| `koto jailer logs` | implemented+tested | PUT /logger (host log files) |
| `koto jailer netns` | implemented-untested | jailer exec (chroot/uid/cgroup/seccomp), then api.sock |
| `koto jailer start` | blocked-no-kvm | jailer exec (chroot/uid/cgroup/seccomp), then api.sock |
| `koto jailer status` | implemented+tested | jailer exec (chroot/uid/cgroup/seccomp), then api.sock |
| `koto jailer stop` | blocked-no-kvm | jailer exec (chroot/uid/cgroup/seccomp), then api.sock |
| `koto jailer verify` | implemented+tested | jailer exec (chroot/uid/cgroup/seccomp), then api.sock |
| `koto kernel add` | implemented+tested | PUT /boot-source |
| `koto kernel inspect` | implemented+tested | PUT /boot-source |
| `koto kernel ls` | implemented+tested | PUT /boot-source |
| `koto kernel rm` | implemented+tested | PUT /boot-source |
| `koto kill` | blocked-no-kvm | PUT /actions SendCtrlAltDel / host process stop |
| `koto load` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto login` | implemented+tested | PUT /logger (host log files) |
| `koto logout` | implemented+tested | PUT /logger (host log files) |
| `koto logs` | implemented+tested | PUT /logger (host log files) |
| `koto metrics firecracker` | implemented+tested | PUT /metrics (host metrics file) |
| `koto metrics host` | implemented+tested | PUT /metrics (host metrics file) |
| `koto metrics node` | implemented+tested | PUT /metrics (host metrics file) |
| `koto network bridge create` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network bridge ls` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network bridge rm` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network connect` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network create` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network disconnect` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network dns` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network firewall add` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network firewall ls` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network firewall rm` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network group attach` | implemented+tested | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto network group create` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network group detach` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network group inspect` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto network group ls` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network group rm` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network inspect` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto network ip alloc` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network ip ls` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network ip release` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network ls` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network nat disable` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network nat enable` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network policy attach` | implemented-untested | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto network policy create` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network policy detach` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network policy ls` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network policy rm` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network policy rule add` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network policy rule ls` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network policy rule rm` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network policy update` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network prune` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network rate-limit set` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network rm` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network route add` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network route ls` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network route rm` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network tap create` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network tap ls` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network tap rm` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto network update` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto pause` | blocked-no-kvm | PATCH /vm {state:Paused} |
| `koto port` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto port inspect` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto port ls` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto port publish` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto port rm` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto port update` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto port-forward` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto preset create` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto preset inspect` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto preset ls` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto preset rm` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto ps` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto pull` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto push` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto registry add` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto registry inspect` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto registry login` | implemented+tested | PUT /logger (host log files) |
| `koto registry logout` | implemented+tested | PUT /logger (host log files) |
| `koto registry ls` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto registry rm` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto registry search` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto rename` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto rm` | implemented+tested | PUT /actions SendCtrlAltDel / host process stop |
| `koto rmi` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto run` | blocked-no-kvm | PUT /machine-config + /boot-source + /drives/{id} + /network-interfaces/{id} + /vsock, PUT /actions InstanceStart (jailer exec) |
| `koto save` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto snapshot create` | blocked-no-kvm | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto snapshot export` | implemented+tested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto snapshot import` | implemented-untested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto snapshot inspect` | implemented+tested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto snapshot ls` | implemented+tested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto snapshot prune` | implemented-untested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto snapshot restore` | blocked-no-kvm | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto snapshot-editor edit-memory` | implemented-untested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto snapshot-editor info-vmstate` | implemented-untested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto snapshot-editor rebase` | implemented-untested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto start` | blocked-no-kvm | PUT /actions InstanceStart (or PATCH /vm Resumed) |
| `koto stats` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto stop` | blocked-no-kvm | PUT /actions SendCtrlAltDel / host process stop |
| `koto system df` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto system info` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto system logs` | implemented+tested | PUT /logger (host log files) |
| `koto system logs export` | implemented+tested | PUT /logger (host log files) |
| `koto system prune` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto system restart` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto system start` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto system status` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto system stop` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto tag` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto top` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto uninstall` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto unpause` | blocked-no-kvm | PATCH /vm {state:Paused} |
| `koto update` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto upgrade` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto version` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto vm action` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto vm annotate` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm api raw` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm attach` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto vm balloon hinting start` | blocked-no-kvm | PUT/PATCH /balloon, GET /balloon/statistics |
| `koto vm balloon hinting status` | blocked-no-kvm | PUT/PATCH /balloon, GET /balloon/statistics |
| `koto vm balloon hinting stop` | blocked-no-kvm | PUT/PATCH /balloon, GET /balloon/statistics |
| `koto vm balloon reporting disable` | blocked-no-kvm | PUT/PATCH /balloon, GET /balloon/statistics |
| `koto vm balloon reporting enable` | blocked-no-kvm | PUT/PATCH /balloon, GET /balloon/statistics |
| `koto vm balloon set` | blocked-no-kvm | PUT/PATCH /balloon, GET /balloon/statistics |
| `koto vm balloon show` | blocked-no-kvm | PUT/PATCH /balloon, GET /balloon/statistics |
| `koto vm balloon stats` | blocked-no-kvm | PUT/PATCH /balloon, GET /balloon/statistics |
| `koto vm boot-args set` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm boot-source set` | implemented+tested | PUT /boot-source |
| `koto vm boot-source show` | implemented+tested | PUT /boot-source |
| `koto vm clone` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm commit` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm config` | blocked-no-kvm | GET /vm/config, GET /machine-config (live) + host record |
| `koto vm config apply` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto vm config diff` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto vm config export` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto vm config show` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto vm config validate` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto vm console` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto vm cp` | implemented+tested | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto vm cpu-config set` | blocked-no-kvm | PUT/GET /machine-config, PUT /cpu-config |
| `koto vm cpu-config show` | implemented-untested | PUT/GET /machine-config, PUT /cpu-config |
| `koto vm create` | implemented+tested | PUT /machine-config + /boot-source + /drives/{id} + /network-interfaces/{id} + /vsock, PUT /actions InstanceStart (jailer exec) |
| `koto vm debug` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto vm device-passthrough add` | blocked-no-kvm | PUT /device-passthrough/{id}, PUT /enclave |
| `koto vm device-passthrough inspect` | implemented+tested | PUT /device-passthrough/{id}, PUT /enclave |
| `koto vm device-passthrough ls` | implemented+tested | PUT /device-passthrough/{id}, PUT /enclave |
| `koto vm device-passthrough rm` | blocked-no-kvm | PUT /device-passthrough/{id}, PUT /enclave |
| `koto vm diff` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm drive attach` | blocked-no-kvm | PUT/PATCH /drives/{id} |
| `koto vm drive blk-size set` | implemented-untested | PUT/PATCH /drives/{id} |
| `koto vm drive cache set` | implemented-untested | PUT/PATCH /drives/{id} |
| `koto vm drive detach` | blocked-no-kvm | PUT/PATCH /drives/{id} |
| `koto vm drive discard set` | implemented-untested | PUT/PATCH /drives/{id} |
| `koto vm drive dmb-size set` | implemented-untested | PUT/PATCH /drives/{id} |
| `koto vm drive grow-fs` | blocked-no-kvm | PUT/PATCH /drives/{id} |
| `koto vm drive image-format set` | implemented-untested | PUT/PATCH /drives/{id} |
| `koto vm drive inspect` | implemented+tested | PUT/PATCH /drives/{id} |
| `koto vm drive io-engine set` | implemented-untested | PUT/PATCH /drives/{id} |
| `koto vm drive ls` | implemented+tested | PUT/PATCH /drives/{id} |
| `koto vm drive num-queues set` | implemented-untested | PUT/PATCH /drives/{id} |
| `koto vm drive partuuid set` | implemented-untested | PUT/PATCH /drives/{id} |
| `koto vm drive path set` | implemented+tested | PUT/PATCH /drives/{id} |
| `koto vm drive rate-limit` | implemented+tested | PUT/PATCH /drives/{id} |
| `koto vm drive rate-limit rm` | implemented+tested | PUT/PATCH /drives/{id} |
| `koto vm drive rate-limit set` | implemented+tested | PUT/PATCH /drives/{id} |
| `koto vm drive readonly set` | implemented-untested | PUT/PATCH /drives/{id} |
| `koto vm drive resize` | implemented+tested | PUT/PATCH /drives/{id} |
| `koto vm drive set-root` | implemented-untested | PUT/PATCH /drives/{id} |
| `koto vm drive topology` | blocked-no-kvm | PUT/PATCH /drives/{id} |
| `koto vm drive topology set` | blocked-no-kvm | PUT/PATCH /drives/{id} |
| `koto vm drive update` | implemented+tested | PUT/PATCH /drives/{id} |
| `koto vm enclave set` | blocked-no-kvm | PUT /device-passthrough/{id}, PUT /enclave |
| `koto vm enclave show` | implemented+tested | PUT /device-passthrough/{id}, PUT /enclave |
| `koto vm entropy set` | blocked-no-kvm | PUT /entropy |
| `koto vm entropy show` | implemented+tested | PUT /entropy |
| `koto vm env ls` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm env set` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm env unset` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm events` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm exec` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto vm export` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm halt` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto vm health` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto vm health-check set` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto vm hotplug-memory set` | blocked-no-kvm | PUT/PATCH /hotplug/memory |
| `koto vm hotplug-memory show` | blocked-no-kvm | PUT/PATCH /hotplug/memory |
| `koto vm inspect` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto vm instance-info` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto vm ip` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm jailer inspect` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto vm kernel inspect` | implemented+tested | PUT /boot-source |
| `koto vm kernel set` | implemented+tested | PUT /boot-source |
| `koto vm kill` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto vm label` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm lock` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm logger set` | implemented+tested | PUT /logger (host log files) |
| `koto vm logs` | implemented+tested | PUT /logger (host log files) |
| `koto vm ls` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm machine-config patch` | implemented+tested | PUT/GET /machine-config, PUT /cpu-config |
| `koto vm machine-config set` | implemented+tested | PUT/GET /machine-config, PUT /cpu-config |
| `koto vm machine-config show` | implemented+tested | PUT/GET /machine-config, PUT /cpu-config |
| `koto vm metrics` | implemented+tested | PUT /metrics (host metrics file) |
| `koto vm metrics export` | implemented+tested | PUT /metrics (host metrics file) |
| `koto vm metrics flush` | blocked-no-kvm | PUT /metrics (host metrics file) |
| `koto vm mmds config set` | implemented+tested | PUT/PATCH /mmds, PUT /mmds/config |
| `koto vm mmds config show` | implemented+tested | PUT/PATCH /mmds, PUT /mmds/config |
| `koto vm mmds disable` | implemented+tested | PUT/PATCH /mmds, PUT /mmds/config |
| `koto vm mmds enable` | implemented+tested | PUT/PATCH /mmds, PUT /mmds/config |
| `koto vm mmds get` | implemented+tested | PUT/PATCH /mmds, PUT /mmds/config |
| `koto vm mmds inspect` | implemented+tested | PUT/PATCH /mmds, PUT /mmds/config |
| `koto vm mmds set` | implemented+tested | PUT/PATCH /mmds, PUT /mmds/config |
| `koto vm mmds show` | implemented+tested | PUT/PATCH /mmds, PUT /mmds/config |
| `koto vm mmds version set` | implemented+tested | PUT/PATCH /mmds, PUT /mmds/config |
| `koto vm network add` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm network ls` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm network remove` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm network-interface add` | implemented+tested | PUT/PATCH /network-interfaces/{id} (host TAP/nft for allowlist) |
| `koto vm network-interface ls` | implemented+tested | PUT/PATCH /network-interfaces/{id} (host TAP/nft for allowlist) |
| `koto vm network-interface mac set` | implemented+tested | PUT/PATCH /network-interfaces/{id} (host TAP/nft for allowlist) |
| `koto vm network-interface rate-limit rm` | implemented+tested | PUT/PATCH /network-interfaces/{id} (host TAP/nft for allowlist) |
| `koto vm network-interface rate-limit set` | implemented+tested | PUT/PATCH /network-interfaces/{id} (host TAP/nft for allowlist) |
| `koto vm network-interface rm` | implemented+tested | PUT/PATCH /network-interfaces/{id} (host TAP/nft for allowlist) |
| `koto vm pause` | blocked-no-kvm | PATCH /vm {state:Paused} |
| `koto vm pmem add` | blocked-no-kvm | PUT /pmem/{id} |
| `koto vm pmem inspect` | implemented+tested | PUT /pmem/{id} |
| `koto vm pmem ls` | implemented+tested | PUT /pmem/{id} |
| `koto vm pmem rate-limit set` | implemented+tested | PUT /pmem/{id} |
| `koto vm pmem rm` | blocked-no-kvm | PUT /pmem/{id} |
| `koto vm ports` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm preset apply` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm protect` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm reboot` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto vm rename` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm resize` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm restart` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto vm restart-policy set` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm rm` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm rootfs inspect` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto vm rootfs set` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm run` | blocked-no-kvm | PUT /machine-config + /boot-source + /drives/{id} + /network-interfaces/{id} + /vsock, PUT /actions InstanceStart (jailer exec) |
| `koto vm serial set` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto vm serial show` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm shutdown` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto vm snapshot create` | blocked-no-kvm | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto vm snapshot ls` | implemented+tested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto vm snapshot restore` | blocked-no-kvm | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto vm snapshot rm` | implemented+tested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto vm start` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto vm stats` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto vm stop` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto vm top` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto vm unlabel` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm unlock` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm unpause` | blocked-no-kvm | PATCH /vm {state:Paused} |
| `koto vm unprotect` | implemented-untested | host CLI / guest vsock; no direct FC API |
| `koto vm up` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto vm update` | implemented+tested | host CLI / guest vsock; no direct FC API |
| `koto vm volume add` | implemented+tested | PUT/PATCH /drives/{id} |
| `koto vm volume ls` | implemented+tested | PUT/PATCH /drives/{id} |
| `koto vm volume remove` | implemented+tested | PUT/PATCH /drives/{id} |
| `koto vm vsock connect` | blocked-no-kvm | PUT /vsock; guest agent over vsock UDS |
| `koto vm vsock exec` | blocked-no-kvm | PUT /vsock; guest agent over vsock UDS |
| `koto vm vsock inspect` | implemented+tested | PUT /vsock; guest agent over vsock UDS |
| `koto vm vsock listen` | blocked-no-kvm | PUT /vsock; guest agent over vsock UDS |
| `koto vm vsock ls` | implemented+tested | PUT /vsock; guest agent over vsock UDS |
| `koto vm vsock rm` | implemented+tested | PUT /vsock; guest agent over vsock UDS |
| `koto vm vsock set` | implemented+tested | PUT /vsock; guest agent over vsock UDS |
| `koto vm vsock show` | implemented+tested | PUT /vsock; guest agent over vsock UDS |
| `koto vm wait` | blocked-no-kvm | host CLI / guest vsock; no direct FC API |
| `koto vm wait-healthy` | blocked-no-kvm | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto volume attach` | implemented+tested | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto volume backup` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto volume check` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto volume clone` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto volume cp` | implemented+tested | guest agent over vsock (PUT /vsock at boot); no FC API |
| `koto volume create` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto volume detach` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto volume format` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto volume inspect` | implemented+tested | GET /vm/config, GET /machine-config (live) + host record |
| `koto volume ls` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto volume mount` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto volume prune` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto volume resize` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto volume restore` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto volume rm` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto volume snapshot create` | implemented+tested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto volume snapshot ls` | implemented+tested | PATCH /vm (Paused) + PUT /snapshot/create; PUT /snapshot/load + PATCH /vm (Resumed) |
| `koto volume unmount` | implemented-untested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto volume usage` | implemented+tested | host CLI only (image/rootfs/host network setup); no FC API until run |
| `koto wait` | blocked-no-kvm | host CLI only (image/rootfs/host network setup); no FC API until run |
