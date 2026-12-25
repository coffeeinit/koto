package cli

// help_text.go is the single home for ALL user-facing help/usage text:
// root help, per-command help (UsageByCmd), and every one-line usage
// string used on error paths (Usage* constants below).
//
// Edit help here only. Do not scatter "usage: koto ..." literals in
// other files; internal/cli/help_text_test.go enforces this.
// Format follows Docker CLI help: usage line, short description,
// options, examples where the v1 spec defines them.

// RootHelp is the text for koto help with no command.
const RootHelp = `koto — Docker-style commands for Firecracker v1.19.0 microVMs. One binary, one machine.
One firecracker.yml: official Firecracker config + build (ext4/squashfs)
+ networking.firewall. No guest agent: ssh/scp root@<vm-ip> yourself.

usage: koto <command> [flags]

Core
  build -f firecracker.yml .     Build image (trusted chroot steps only)
  run, create, ps, start, stop, restart, kill, pause, unpause, wait
  rm, rename, logs, inspect, stats, top, update
  image ls|inspect|tag|rm|prune|pull|save|load|export|import|convert
  volume create|ls|inspect|attach|detach|resize|clone|backup|restore|prune|rm
  network ls|inspect|prune|firewall
  snapshot create|ls|inspect|restore|export|import|prune|rm
  system df|prune|info
  version, doctor, help, completion bash|zsh|fish

Also
  init, convert, pull, images, tag, rmi, save, load, export, import, history
  attach, console attach|logs|inspect, health, debug (host-side)
  kernel ls|inspect|verify (read-only; shared /var/koto/vmlinux)
  metrics host|firecracker VM
  security check

Advanced (Firecracker wrappers)
  vm <verb>   machine-config|cpu-config|boot-source|drive|pmem|balloon|
              entropy|serial|logger|enclave|device-passthrough|mmds|
              network-interface|vsock|api|action|config|instance-info
  jailer status|inspect|verify|logs|cleanup|cgroups|limits|netns|config|start|stop
  firecracker version|info|start|stop|describe-snapshot|seccomp
  cpu-template list|show|init|validate|helper
  snapshot-editor edit-memory|rebase|info-vmstate
  build cache ls|prune, builder prune

Removed (clear error, never silent no-op): exec, cp, agent, port,
port-forward, compose, apply, checkpoint, container, events, diff,
commit, preset, profile, os, diagnose, node, host, install,
uninstall, upgrade, metrics prometheus|node, security profile,
kernel add|install|use|rm. Guest entry is your own ssh/scp to the
guest IP (default user root, change in image/sshd); no host ports
are published (no DNAT) — reachability is baked networking.firewall
allow_in, edit firecracker.yml + rebuild to change.

Environment: KOTO_HOME (state folder, default /var/lib/koto), KOTO_KERNEL (vmlinux)
Pull public images: koto pull [docker.io/|ghcr.io/|quay.io/]REPO[:TAG].
No koto registry: no push/login/search.
Exit codes: 0 ok, 1 failed, 2 usage/removed, 3 not found,
4 host problem, 5 build failed.

Run koto help <command> for details.
`

// UsageByCmd maps a command name to its usage text.
var UsageByCmd = map[string]string{
	"run": `usage: koto run [-d] [flags] IMAGE

IMAGE must exist locally; koto never auto-pulls or auto-builds. A missing
image is a plain error unless --pull missing|always or --build is passed.
Then boots a Firecracker v1.19.0 microVM; guest boots its own /sbin/init.
When -f firecracker.yml is referenced, unset VM/network/security
parameters are inherited from firecracker.yml; CLI flags always override.
No COMMAND, --env/--env-file, -u/--user, -w/--workdir, --entrypoint,
--tmpfs, --hostname, --stop-signal or --dns: no guest agent to apply
them (clear error) — bake into the image (firecracker.yml build:) or
pass data via MMDS (mmds-config data:), then rebuild. No -p: no host
port publishing/DNAT; reach the guest at its IP subject to baked
networking.firewall allow_in (edit firecracker.yml + rebuild).

  -d                          Run in the background
  --name NAME                 VM name (lowercase, unique)
  -f, --file PATH             Optional firecracker.yml recipe/config path
  --pull missing|always|never Image policy: pull from public registry only when explicitly set (default never)
  --build                     Build missing IMAGE from the recipe in the -f file (explicit only)
  --label K=V                 Host-only labels (repeatable; stored on the
                              VM record for ps/inspect/filter, never sent
                              to the guest)
  --cpus N                    vCPU count (default 1)
  --memory MiB                Memory (default 256)
  --smt                       Enable hyperthreading (SMT)
  --cpu-template T            None|C3|T2|T2S|T2CL|T2A|V1N1 (or custom name)
  --cpu-config FILE           Custom Firecracker /cpu-config JSON file
  --huge-pages MODE           None|Transparent|2M
  --pcie-hotplug-ports N      PCIe hotplug ports (0..31; omits pci=off)
  --track-dirty-pages         Enable dirty page tracking for diff snapshots
  --stop-timeout SEC          Wait before SIGKILL (default 10)
  -v SRC:DST[:ro]             Explicit volume preferred: SRC is a koto
                              volume name (persistent drive) or a host
                              folder. A host folder is NOT a live mount:
                              it is snapshot-packed into a drive at VM
                              start, so later host edits are invisible
                              and guest writes do not come back. Use a
                              named volume for shared/persistent data.
  --writable-overlay VOLUME   Persistent overlay upper on an explicit ext4
                              volume (squashfs root stays read-only; guest
                              writes land in that volume, not the image)
  --network NAME|none         Network (default "default", localhost isolated)
  --extra-network NAME        Secondary network, real guest NIC eth1+ (repeatable)
  --ip ADDR                   Static guest IP inside the network subnet
  The firewall allowlist is baked into the image (firecracker.yml
                              networking.firewall: mode deny|allowlist|allow-all
                              + allow_out/allow_in); runtime cannot change
                              it — edit firecracker.yml, rebuild.
                              Different agent types = different images
                              with different baked firewall allowlists.
  --allow-localhost           Opt out of host localhost (127.0.0.0/8) isolation
  --jailer                    Run Firecracker inside the jailer chroot (default for
                              new VMs when a usable jailer binary is present; explicit
                              --jailer fails if it is unavailable)
  --no-jailer                 Opt out of the default jailer isolation for this VM
                              (also: --jailer=false, or jailer: false in firecracker.yml)
  --jailer-uid / --jailer-gid Jailer UID/GID (default: unique per-VM from 100000; implies --jailer)
  --cgroup-cpu / --cgroup-mem Cgroup v2 CPU quota (us) and memory limit
  --seccomp MODE              advanced (default) | basic | off | FILE
  --seccomp-filter FILE       Custom Firecracker seccomp JSON or BPF filter
  --balloon MiB [--balloon-stats-interval S]  virtio-balloon (stats on, 1s default)
  --mem-hotplug MiB           Enable virtio-mem hotplug max size
  --entropy                   Enable virtio-rng entropy device
  --mmds                      Enable MMDS metadata service (V2)
  --kernel-arg ARG            Extra kernel boot argument (repeatable)
  --restart no|on-failure|always   Restart policy (default no)
  --rm                        Remove the VM when it exits

  --disk-size SIZE            Writable root/overlay size (ext4 copy or squashfs overlay)
  --net-rx-limit/--net-tx-limit BYTES/s  eth0 token-bucket limits
  --disk-iops N / --disk-bw BYTES/s      Root drive token-bucket limits
  --cpuset LIST / --cpu-shares N  cgroup v2 cpuset/weight (needs jailer/cgroup)
  --log-max-size SIZE / --log-keep N  Console log rotation at start
Planned (exit 2, v2): --spread --require
`,
	"create": "usage: koto create [flags] IMAGE\n\nSame flags as koto run (no COMMAND/-p/--env/--user/--workdir/--entrypoint/--tmpfs/--hostname/--stop-signal; bake into image or MMDS), without starting the VM.\nNew VMs require the jailer by default (creation fails closed when no usable\njailer binary is present); --no-jailer explicitly opts out.\nExisting VMs keep the jailer setting stored on their record.\n",
	"ps": `usage: koto ps [-a] [-q] [--filter K=V] [--format TEMPLATE] [--json]

  -a, --all     Include created and exited VMs
  --filter      name=web, state=running, image=..., label=K=V
  --selector k=v[,k2]  Label selector (k=v, k!=v, k, !k)
`,
	"start":   "usage: koto start NAME...\n",
	"stop":    "usage: koto stop [-t SECONDS] NAME...\n\nHost-side stop: waits (default 10s), then kills Firecracker. No guest agent/signal delivery.\n",
	"restart": "usage: koto restart [-t SECONDS] NAME...\n",
	"pause":   "usage: koto pause NAME...\n",
	"unpause": "usage: koto unpause NAME...\n",
	"kill":    "usage: koto kill [-s SIGNAL] NAME...\n",
	"wait":    "usage: koto wait NAME...\n\nBlocks until each VM exits, then prints its exit code.\n",
	"rm":      "usage: koto rm [-f] NAME...\n\nDeletes stopped VMs. -f forces (kills a running VM) and skips the prompt.\n",
	"rename":  "usage: koto rename OLD NEW\n",
	"logs": `usage: koto logs [-f] [-t] [--tail N] NAME

  -f, --follow      Keep streaming
  -t, --timestamps  Show timestamps
  --tail N          Last N lines (default all)

  --since TS / --grep TEXT / --source console|supervisor / --export FILE
`,
	"exec":    "usage: koto exec (removed): bare VM, ssh yourself with ssh root@<vm-ip> (default user root, change user/key in image/sshd; vm ip: koto ps / koto inspect NAME). See examples/ssh-alpine.\n",
	"cp":      "usage: koto cp (removed): bare VM, copy yourself with scp ./file root@<vm-ip>:/path (default user root, change user/key in image/sshd; vm ip: koto ps / koto inspect NAME).\n",
	"stats":   "usage: koto stats [--json] [NAME...]\n\nHost-side per VM: Firecracker metrics + cgroup cpu/memory/pids + TAP rx/tx + RSS. No guest agent.\n",
	"top":     "usage: koto top [--json] [NAME...]\n\nSame host-side stats as koto stats. No guest agent.\n",
	"inspect": "usage: koto inspect [--json|-o json] [-f FORMAT] NAME...\n\nFull view of a VM, image, volume or network. -f is a Go template,\ne.g. koto inspect -f '{{.State}} {{.IP}}' web\n",
	"events":  "usage: koto events (removed): use koto logs NAME, koto ps -a, or koto inspect NAME\n",
	"build": `usage: koto build [-f firecracker.yml] [--build-arg KEY=VALUE]... [-t NAME:TAG] [--format ext4|squashfs | --ext4 | --squashfs] [--label K=V] [--strip PATH] [CONTEXT | GITHUB_URL]

Builds a microVM image from one explicit firecracker.yml only
(official Firecracker config + build: ext4/squashfs +
networking.firewall). No packer/autobuild, no --plan, no
Dockerfile/Railpack/BuildKit: a repo without firecracker.yml is a
clear error, never an invented recipe.
Build steps (packages/run) execute in a trusted host chroot on the
host kernel with host network — NOT firewalled, NOT in a builder
microVM (no guest agent); trusted recipes only. Output is packed
directly to ext4/squashfs.
FIREWALL IS MANDATORY: no networking.firewall block = mode deny,
deny all in+out baked into the image. Use
networking: {firewall: {mode: allowlist, allow_out: [...]}} for
exactly what the VM may reach, or {mode: allow-all} to open
outbound (your responsibility). Networking is baked into the image
and immutable at runtime: change = edit firecracker.yml, rebuild.

Subcommands:
  cache ls [--json]    List build cache entries
  cache prune          Remove all build cache entries
`,
	"convert": `usage: koto convert [SRC | -f firecracker.yml | GITHUB_URL] [-t DEST:TAG] [--format ext4|squashfs | --ext4 | --squashfs] [--source-format auto|oci|docker]

Converts exclusive OCI images (oci-layout dir, oci-archive:, oci://) or Docker images
(docker save tar, docker-archive:, oci-archive:, oci-dir:) into native Koto microVM
squashfs or ext4 images with guest /sbin/init. When -f firecracker.yml (or cwd firecracker.yml / GITHUB_URL)
is used, reads image recipes, format, size, kernel, strip paths, and metadata from YAML.

  -f, --file PATH                  Read image recipe(s)/defaults from firecracker.yml
  -t, --tag DEST:TAG               Target Koto image reference
  --fs, --format squashfs|ext4     Target rootfs format (default squashfs or firecracker.yml)
  --size SIZE                      Target ext4 image size (e.g. 512M, 2G)
  --comp zstd|gzip|xz|lz4          Squashfs compression algorithm (default zstd)
  --source-format auto|oci|docker  Restrict/enforce OCI-only or Docker-only input
  --kernel NAME|PATH               Pair vmlinux kernel with converted image
  --strip PATH                     Exclude path/glob from converted rootfs (repeatable)
  --label K=V                      Add image label (repeatable)
`,
	"images": "usage: koto images [--json] [--digests] [-q] [--filter K=V] [--format TEMPLATE]\n",
	"image": `usage: koto image <verb> [args]

  build [-f firecracker.yml] [-t TAG] [--fs]    Build microVM image from firecracker.yml or GitHub URL
  ls|list [--json]                       Local images
  inspect IMAGE... [--json]              Config, size, sha256, labels
  config|size|digest|ref|layers IMAGE    Single-field views of an image
  cat IMAGE PATH, ls-files IMAGE         Read/list files in the rootfs
  verify IMAGE                           Check kernel, rootfs (squashfs/ext4) and digest
  tag SRC DST, rm IMAGE..., prune [-f]   Name/remove unused images
  pull [REGISTRY/]REPO[:TAG]             Pull from docker.io/ghcr.io/quay.io/...
  history IMAGE                          Steps and size per step
  diff IMAGE-A IMAGE-B                   Compare image sizes
  export IMAGE -o FILE [--format koto|oci], export-rootfs IMAGE -o FILE
  import FILE, save IMAGE [-o FILE], load FILE   Archive transfer
  convert [SRC|-f firecracker.yml] [-t TAG] [--fs]   Convert OCI/Docker image to microVM rootfs
  instances IMAGE                        VMs created from this image
  label|unlabel|annotate IMAGE KEY[=VALUE]
  promote IMAGE, deprecate IMAGE         Registry promotion state
  rebuild IMAGE                          Rebuild from its recorded recipe
  cache clear IMAGE                      Drop cached build layers for IMAGE
`,
	"tag": "usage: koto tag SRC DST\n",
	"rmi": "usage: koto rmi [-f] IMAGE...\n",
	"vm": `usage: koto vm <verb> [args]

Lifecycle:
  create|run [flags] IMAGE [...]   Same flags as koto create / koto run
  create [--jailer|--no-jailer] NAME   Empty VM record (jailer on by default
                                       when a usable jailer binary is present)
  ls|list, inspect, instance-info, config show|diff|export|apply|validate|full
  up|start, stop, restart, pause, unpause, kill, rm, rename, wait, wait-healthy
  reboot, shutdown, halt, health, health-check set
  update|resize NAME [--cpus N] [--memory MiB]
  clone SOURCE DEST, export NAME -o FILE, import FILE [--name N]
Guest access (host-side only; guest via ssh/scp root@<vm-ip> yourself):
  attach|console, debug, top, stats, metrics [export|flush],
  logs, ip
  label|unlabel|annotate, protect|unprotect, lock|unlock, restart-policy set
Firecracker config (VM must be stopped unless noted):
  machine-config show|set|patch, cpu-config show|set, boot-source show|set,
  boot-args set, rootfs inspect|set, kernel inspect|set, logger set,
  drive ls|inspect|attach|detach|update|resize|grow-fs|set-root|topology|
        path set|readonly set|cache set|io-engine set|rate-limit [set|rm]|
        blk-size set|num-queues set|discard set|image-format set|
        dmb-size set|partuuid set|topology set
  network add|ls|remove, network-interface add|ls|rm|mac set|
        rate-limit set|rate-limit rm, volume add|ls|remove
  vsock show|set|ls|rm|connect|listen|exec|inspect
  mmds show|set|get|inspect|enable|disable|config show|config set|version set
  balloon show|set|resize|stats|hinting status|start|stop|
        reporting enable|disable
  hotplug-memory show|set, entropy show|set, serial show|set,
  enclave show|set, pmem ls|add|inspect|rm|rate-limit set,
  device ls, device-passthrough ls|add|inspect|rm, jailer inspect
  snapshot create|ls|restore|rm, action VM <FlushMetrics|InstanceStart|
        SendCtrlAltDel>, api raw VM METHOD PATH [--allow-write] [-f FILE]
`,
	"snapshot": `usage: koto snapshot <verb>

  create NAME [--label L] [--diff] [--sync-files=true|false]
                         (sync_snapshot_files defaults true; --sync-files=false opts out)
  ls [NAME]
  inspect ID
  restore NAME --label L [--mem-backend File|Uffd|SharedMemfd] [--clock-realtime]
                         [--huge-pages Snapshot|None|Transparent|2M] [--track-dirty-pages]
                         [--drive-override ID=PATH] [--pmem-override ID=PATH]
                         [--network-override ID=DEV] [--vsock-override UDS]
  export|import|prune|rm
`,
	"apply":  "usage: koto apply (removed): use koto build -f firecracker.yml . then koto run -d -f firecracker.yml IMAGE\n",
	"diff":   "usage: koto diff (removed): no guest-file diff; ssh root@<vm-ip> yourself\n",
	"delete": "usage: koto delete (removed): use koto stop NAME and koto rm NAME\n",
	"get":    "usage: koto get (removed): use koto ps -a / image ls / volume ls / network ls / snapshot ls\n",
	"volume": `usage: koto volume <verb> [args]
  create [--size 1g] [--format ext4|squashfs|raw] NAME
  ls|inspect|attach|detach|resize|clone|snapshot|backup|restore|
  check|format|usage|prune|rm
  Explicit named volumes are the persistent/shared-data path
  (koto run -v VOLUME:/data IMAGE). Host folders via -v are
  snapshot-packed at start, not live mounts. No volume cp/mount:
  scp root@<vm-ip> yourself for guest files.
`,
	"network": `usage: koto network <ls|inspect|prune|firewall|audit> [args]
  ls|inspect|prune     Networks (default network created on first run)
  firewall|audit       Baked networking.firewall inspection/host override
  Guest reachability is baked from firecracker.yml networking.firewall;
  change = edit firecracker.yml, rebuild. No create/connect/port DNAT.
`,
	"kernel": `usage: koto kernel <ls|inspect|verify> [args]

  ls|list [--json]     Installed guest kernels (shared /var/koto/vmlinux)
  inspect NAME... [--json]
  verify NAME          Check the kernel file is present/valid
  Kernel CRUD removed: install.sh registers the shared kernel.
`,
	"jailer": `usage: koto jailer <verb>

New VMs require the jailer by default; when it is missing/unusable,
creation fails closed. --no-jailer (or jailer: false in firecracker.yml) opts out
per VM. Existing VMs keep the jailer setting stored on their record.

  status                         Check jailer binary and chroot directory
  verify                         Verify firecracker & jailer binaries
  config show|set VM [flags]     Configure chroot/uid/gid/cgroup/pid-ns per VM
  cgroups VM [--cpu-quota US] [--memory MiB] [--pids N]
  limits VM [--nofile N] [--fsize-mib MiB]
  netns VM [--path PATH | --clear]
  inspect|logs|cleanup|start|stop VM
`,
	"security": `usage: koto security check

  check   Audit KOTO_HOME, /dev/kvm, localhost isolation & seccomp
  Seccomp profile CRUD removed: --seccomp per VM / baked in image.
`,
	"cpu-template": `usage: koto cpu-template <verb> [args]

  list [--json]                  List Firecracker built-in templates (None, C3,
                                 T2, T2S, T2CL, T2A, V1N1). --json:
                                 [{name,description,builtin}]
  show [--json] NAME|FILE        Describe a built-in template or print a custom
                                 JSON. --json: {name,description,builtin} for
                                 built-ins, {name,builtin:false,config} for files.
  init [-o cpu-config.json]      Generate a custom Firecracker /cpu-config template JSON
  validate FILE                  Validate a custom /cpu-config JSON file
  helper [ARGS...]               Run cpu-template-helper from the Firecracker release
`,
	"compose": "usage: koto compose (removed): use koto build -f firecracker.yml . then koto run -d -f firecracker.yml IMAGE (one file, one VM)\n",
	"system": `usage: koto system <df|prune|info>
  df state sizes / prune unused / info host+VM summary
`,
	"info":      "usage: koto info [--json]\n",
	"status":    "usage: koto status [--json]\n\nAlias of koto system info, for UI/backend callers.\n",
	"diagnose":  "usage: koto diagnose (removed): use koto doctor [--json]\n",
	"doctor":    "usage: koto doctor [--json|-o json]\n\nChecks KVM, Firecracker, jailer, kernel, network and tools. Exit 4 on host problems.\nA missing/unusable jailer warns here, but new VM creation fails closed\n(jailer required by default; --no-jailer opts out explicitly).\n",
	"node":      "usage: koto node (removed): use koto system info, koto metrics host, or koto doctor\n",
	"version":   "usage: koto version [--json]\n",
	"container": "usage: koto container (removed): duplicate noun group; use VM verbs directly (koto run|ps|start|stop|logs|inspect)\n",
	"builder":   "usage: koto builder prune\n\nAlias of koto build cache prune. Builds: koto build.\n",
	"agent":     "usage: koto agent <verb> [args]\n\nNo guest/node agent is shipped (official Firecracker only, guest /sbin/init): clear error. Use SSH or koto console attach / koto logs.\n",
	"port":      "usage: koto port (removed): no host port publishing/DNAT; reach the guest at its IP (koto ps / koto inspect NAME) subject to baked networking.firewall allow_in in firecracker.yml (edit + rebuild to change), ssh root@<vm-ip> yourself\n",
	"init":      "usage: koto init [--simple|--full]\n\nWrites one starter firecracker.yml (build + official FullVmConfiguration + networking.firewall); --full adds balloon/logger/metrics.\n",

	"attach":     "usage: koto attach NAME\n\nAttach to a VM console (serial). Detach with Ctrl-] where supported.\n",
	"console":    "usage: koto console <attach|detach|logs|inspect> NAME\n",
	"checkpoint": "usage: koto checkpoint (removed): use koto snapshot create|ls|inspect|restore|rm\n",
	"firecracker": `usage: koto firecracker <verb> [args]

Firecracker 1.19.0 binary/process operations.

  version [--json] [VM]        Installed firecracker version; with VM, the
                               running VM's GET /version. --json: stable
                               {name,version,target_version,installed,binary}
                               (VM form prints the API JSON as-is).
  info [--json]                Same version report as version --json fields.
  start VM [flags]             Start VM's Firecracker process (flags stored
                               on the VM record; see docs/COMMANDS.md)
  stop VM                      Stop VM's Firecracker process
  describe-snapshot FILE       firecracker --describe-snapshot FILE
  seccomp inspect VM           Seccomp mode/filter staged for a VM
`,
	"metrics": `usage: koto metrics <host|firecracker> [VM] [--json] [--flush]

  host [--json]          Host report (RAM/CPU/disk/interfaces/per-VM)
  firecracker VM [--flush] [--json|--raw]
                         Latest Firecracker metrics record for VM
  prometheus|node removed: use metrics host|firecracker, stats, system info.
`,
	"preset":          "usage: koto preset (removed): put settings in firecracker.yml and rebuild\n",
	"profile":         "usage: koto profile (removed): put settings in firecracker.yml and rebuild\n",
	"os":              "usage: koto os (removed): use koto pull / koto import / koto image ls\n",
	"pull":            "usage: koto pull [--json] [--format squashfs|ext4] [--force] [REGISTRY/]REPO[:TAG]\n\nPull from a public OCI registry (docker.io default, ghcr.io/, quay.io/, ...).\nAnonymous by default; private: KOTO_PULL_TOKEN or KOTO_PULL_USERNAME/KOTO_PULL_PASSWORD.\nKoto has no registry of its own: no push/login/search.\n",
	"save":            "usage: koto save IMAGE [-o FILE] [--format koto|oci]\n\nTar of offline image files host-side only (rootfs.ext4/squashfs + image.json); no live guest, no in-place edit. --format oci writes OCI layout tar.\n",
	"history":         "usage: koto history IMAGE\n\nImage build steps and sizes (alias of koto image history).\n",
	"commit":          "usage: koto commit (removed): no guest-disk tar/commit; edit firecracker.yml, koto build a new image, or koto snapshot create\n",
	"export":          "usage: koto export IMAGE -o FILE [--format koto|oci]\n\nExport an image archive (alias of koto image export).\n",
	"import":          "usage: koto import FILE\n\nImport an image archive (alias of koto load; auto-detects koto/OCI/Docker tar).\n",
	"load":            "usage: koto load FILE\n\nLoad an image archive (docker load equivalent). Auto-detects koto save,\nstandard OCI layout and Docker save tars.\n",
	"completion":      "usage: koto completion bash|zsh|fish\n\nPrint shell completion script.\n",
	"host":            "usage: koto host (removed): use koto system info, koto metrics host, or koto doctor\n",
	"host capacity":   "usage: koto host capacity (removed): use koto system info or koto metrics host\n",
	"up":              "usage: koto up (removed): use koto build -f firecracker.yml . then koto run -d -f firecracker.yml IMAGE\n",
	"down":            "usage: koto down (removed): use koto stop NAME and koto rm NAME\n",
	"port-forward":    "usage: koto port-forward (removed): no host DNAT; reach guest at its IP subject to baked networking.firewall allow_in (edit + rebuild)\n",
	"update":          "usage: koto update NAME [--cpus N] [--memory MiB]\n\nUpdate VM resources (docker update equivalent).\n",
	"install":         "usage: koto install (removed): use ./install.sh (docs/INSTALL.md); koto doctor checks the host\n",
	"uninstall":       "usage: koto uninstall (removed): use ./install.sh --uninstall (docs/INSTALL.md)\n",
	"upgrade":         "usage: koto upgrade (removed): use ./install.sh (docs/INSTALL.md)\n",
	"debug":           "usage: koto debug NAME\n\nHost bundle state+stats+health+metrics+console/supervisor logs. Guest command: ssh root@<vm-ip> yourself, bare VM. No guest agent.\n",
	"health":          "usage: koto health NAME [--port N] [--http /path] [--timeout 30s]\n\nHost TCP/HTTP probe to guest IP (default port: baked allow_in, else 22). wait-healthy retries. No guest agent.\n",
	"snapshot-editor": "usage: koto snapshot-editor <edit-memory|rebase|info-vmstate> FILE\n\nRequires the Firecracker snapshot-editor companion tool (exit 4 when the companion binary is missing).\n",
	"supervisor": `usage: koto supervisor NAME [restore LABEL]

Internal: supervises one detached VM (spawned by koto run -d / start).
Not a user command; NAME is the VM, restore LABEL resumes a snapshot.
`,
}

// One-line usage strings for every command/subcommand error path.
// Edit help text here only; call sites reference these constants.
const (
	UsageAgent                       = "usage: koto agent %s VM"
	UsageAgent4622                   = "usage: koto agent <install|status|restart|logs> VM"
	UsageAgentNode                   = "usage: koto agent <join|run|status|leave> [flags]\n       koto agent <install|status|restart|logs> VM (guest agent)\n\n  join    --central <url> --token <join-token> [--name N] [--region R] [--label k=v]...\n  run     outbound loop to Central; no inbound port\n  status  show node agent config (no token value)\n  leave   remove node agent config\n"
	UsageApply                       = "usage: koto apply (removed): koto build -f firecracker.yml . && koto run -d -f firecracker.yml IMAGE"
	UsageAttach                      = "usage: koto attach NAME"
	UsageBuildCache                  = "usage: koto build cache <ls|prune>"
	UsageCheckpoint                  = "usage: koto checkpoint (removed): use koto snapshot"
	UsageCheckpointC11D              = "usage: koto checkpoint (removed): use koto snapshot create|ls|restore"
	UsageCompletion                  = "usage: koto completion bash|zsh|fish"
	UsageComposeExec                 = "koto compose (removed): ssh root@<vm-ip> yourself (bare VM)"
	UsageConsole                     = "usage: koto console <attach|detach|logs|inspect> NAME"
	UsageConsoleDetach               = "usage: koto console detach NAME"
	UsageConsoleInspect              = "usage: koto console inspect NAME"
	UsageConvert                     = "usage: koto convert [SRC | -f firecracker.yml | GITHUB_URL] [-t DEST:TAG] [--format ext4|squashfs | --ext4 | --squashfs] [--source-format auto|oci|docker]"
	UsageConvert5190                 = "usage: koto convert [SRC | -f firecracker.yml | GITHUB_URL] [-t DEST:TAG] [--format ext4|squashfs | --ext4 | --squashfs] [--source-format auto|oci|docker]\n"
	UsageConvert58A7                 = "usage: koto convert [SRC | -f firecracker.yml] [-t DEST:TAG] [--format ext4|squashfs | --ext4 | --squashfs] [--source-format auto|oci|docker]"
	UsageCp                          = "usage: koto cp (removed): scp ./file root@<vm-ip>:/path yourself (bare VM)"
	UsageCpuTemplate                 = "usage: koto cpu-template <list|show|init|validate|helper>"
	UsageCpuTemplateInit             = "usage: koto cpu-template init [-o FILE]"
	UsageCpuTemplateShow             = "usage: koto cpu-template show <NAME|FILE>"
	UsageCpuTemplateValidate         = "usage: koto cpu-template validate FILE"
	UsageDelete                      = "usage: koto delete (removed): koto stop NAME && koto rm NAME"
	UsageDiff                        = "usage: koto diff (removed): ssh root@<vm-ip> yourself"
	UsageDiff51Bf                    = "usage: koto diff (removed): ssh root@<vm-ip> yourself"
	UsageEvents                      = "usage: koto events (removed): koto logs NAME"
	UsageExec                        = "usage: koto exec (removed): ssh root@<vm-ip> yourself (bare VM)"
	UsageFirecrackerDescribeSnapshot = "usage: koto firecracker describe-snapshot FILE"
	UsageFirecrackerSeccompInspect   = "usage: koto firecracker seccomp inspect VM"
	UsageFirecrackerStart            = `usage: koto firecracker start VM [flags]

Starts VM's Firecracker process. Flags are stored on the VM record and reused
by later starts and restart-policy restarts; pass a flag again to change it,
or an empty value (--log-path=, --boot-timer=false, --http-api-max-payload-size=0)
to clear it.

  --api-sock PATH                 API socket (absolute; default <vm dir>/api.sock,
                                  symlinked there so koto commands keep working)
  --boot-timer                    log guest boot time to the serial console
  --config-file FILE              Firecracker JSON config; Firecracker configures
                                  and starts the VM from it instead of Koto's API calls
  --http-api-max-payload-size N   max API PUT/PATCH payload, bytes (size syntax ok)
  --level LEVEL                   logger level Error|Warning|Info|Debug|Trace|Off
                                  (requires --log-path)
  --log-path FILE                 Firecracker log file
  --metrics-path FILE             Firecracker metrics file
  --mmds-size-limit N             MMDS data-store limit, bytes (size syntax ok)
  --no-api                        no API server (requires --config-file; API-backed
                                  koto commands will not work for this VM)
  --enable-pci                    enable PCI transport (PCIe hotplug/passthrough)
  --metadata FILE                 MMDS seed JSON file
  --no-seccomp                    disable Firecracker seccomp filtering
  --seccomp-filter FILE           custom seccomp filter (compiled .bpf)`
	UsageFirecrackerStop                = "usage: koto firecracker stop VM"
	UsageGet                            = "usage: koto get (removed): koto ps -a"
	UsageImage                          = "usage: koto image %s IMAGE KEY=VALUE"
	UsageImage2F27                      = "usage: koto image %s IMAGE [KEY=VALUE]"
	UsageImage72F4                      = "usage: koto image %s IMAGE"
	UsageImage8825                      = "usage: koto image %s IMAGE PATH"
	UsageImageCacheClear                = "usage: koto image cache clear IMAGE"
	UsageImageDiff                      = "usage: koto image diff IMAGE-A IMAGE-B"
	UsageImageExport                    = "usage: koto image export IMAGE -o FILE [--format koto|oci]"
	UsageImageExportRootfs              = "usage: koto image export-rootfs IMAGE -o FILE"
	UsageImageHistory                   = "usage: koto image history IMAGE"
	UsageImageImport                    = "usage: koto image import FILE"
	UsageImageInspect                   = "usage: koto image inspect IMAGE..."
	UsageImageInstances                 = "usage: koto image instances IMAGE"
	UsageImagePrune                     = "usage: koto image prune [-f]\n"
	UsageImageRebuild                   = "usage: koto image rebuild IMAGE"
	UsageImageUnlabel                   = "usage: koto image unlabel IMAGE KEY"
	UsageImageVerify                    = "usage: koto image verify IMAGE"
	UsageInit                           = "usage: koto init [--simple|--full]"
	UsageInstall                        = "usage: koto install (removed): use ./install.sh"
	UsageUninstall                      = "usage: koto uninstall [--prefix DIR] [--purge] [--force]"
	UsageUpgrade                        = "usage: koto upgrade (removed): use ./install.sh"
	UsageInspect                        = "usage: koto inspect [-f FORMAT] NAME..."
	UsageJailer                         = "usage: koto jailer %s VM"
	UsageJailerC79C                     = "usage: koto jailer <status|inspect|verify|logs|cleanup|cgroups|limits|netns|config|start|stop>"
	UsageJailerCgroups                  = "usage: koto jailer cgroups VM [--cpu-quota US] [--memory MiB] [--pids N]"
	UsageJailerCgroups022E              = "usage: koto jailer cgroups VM [flags]"
	UsageJailerCleanup                  = "usage: koto jailer cleanup VM"
	UsageJailerConfig                   = "usage: koto jailer config <show|set> VM [flags]"
	UsageJailerConfigSet                = "usage: koto jailer config set VM [--enable|--disable] [--uid UID] [--gid GID] [--chroot-base DIR] [--netns PATH] [--new-pid-ns] [--cgroup-cpu-quota US] [--cgroup-memory MiB] [--cgroup-pids N] [--nofile N] [--fsize-mib MiB] [--parent-cgroup PATH] [--cpuset CPUS] [--cpuset-mems NODES]"
	UsageJailerConfigShow               = "usage: koto jailer config show VM"
	UsageJailerInspect                  = "usage: koto jailer inspect VM"
	UsageJailerLimits                   = "usage: koto jailer limits VM [--nofile N] [--fsize-mib MiB]"
	UsageJailerLimits59D1               = "usage: koto jailer limits VM [flags]"
	UsageJailerLogs                     = "usage: koto jailer logs VM"
	UsageJailerNetns                    = "usage: koto jailer netns VM [--path /var/run/netns/NAME | --clear]"
	UsageJailerNetns67B1                = "usage: koto jailer netns VM [--path PATH | --clear]"
	UsageKernelAdd                      = "usage: koto (removed): see koto help"
	UsageKernelInspect                  = "usage: koto kernel inspect NAME..."
	UsageKernelInstall                  = "usage: koto (removed): see koto help"
	UsageKernelInstallFdc3              = "usage: koto (removed): see koto help"
	UsageKernelLs                       = "usage: koto kernel ls\n"
	UsageKernelRemove                   = "usage: koto (removed): see koto help"
	UsageKernelRemove9289               = "usage: koto (removed): see koto help"
	UsageKernelRm                       = "usage: koto (removed): see koto help"
	UsageKernelUse                      = "usage: koto (removed): see koto help"
	UsageKernelVerify                   = "usage: koto kernel verify NAME"
	UsageKill                           = "usage: koto kill [-s SIGNAL] NAME..."
	UsageLoad                           = "usage: koto load FILE"
	UsageLogs                           = "usage: koto logs [-f] [-t] [--tail N] NAME"
	UsageExecSSH                        = "usage: koto exec (removed): ssh root@<vm-ip> yourself (bare VM)"
	UsageCpSSH                          = "usage: koto cp (removed): scp ./file root@<vm-ip>:/path yourself (bare VM)"
	UsageStatsHost                      = "usage: koto stats [--json] [NAME...]"
	UsageHealthHost                     = "usage: koto health NAME [--port N] [--http /path] [--timeout 30s]"
	UsageDebugHost                      = "usage: koto debug NAME"
	UsageMetrics                        = "usage: koto metrics <host|firecracker> [VM] [--json] [--flush]"
	UsageMetricsHost                    = "usage: koto metrics host [--json] [-o json]"
	UsageNodeMetrics                    = "usage: koto node (removed): koto metrics host"
	UsageNodeLogs                       = "usage: koto node (removed): koto logs NAME"
	UsageMetricsFirecracker             = "usage: koto metrics firecracker VM [--flush] [--json|--raw]  (all Firecracker metrics fields; --json numeric, --raw one-line record)"
	UsageMetricsNode                    = "usage: koto metrics node (removed): koto metrics host"
	UsageNetwork                        = "usage: koto network "
	UsageNetwork2272                    = "usage: koto network %s"
	UsageNetwork528B                    = "usage: koto network %s create NAME (interface name max 15 characters)"
	UsageNetwork7Af6                    = "usage: koto network %s NETWORK VM"
	UsageNetwork7F58                    = "usage: koto network %s <create|ls|rm>"
	UsageNetwork89Cf                    = "usage: koto network <verb>"
	UsageNetworkCreate                  = "usage: koto network create [--subnet CIDR] NAME"
	UsageNetworkCreate6A04              = "usage: koto network create [--subnet CIDR] [--driver nat|isolated|bridged] [--outbound nat|none|restricted] [--inbound deny|allow] [--allow-localhost] NAME\n"
	UsageNetworkDns                     = "usage: koto network dns [NETWORK]"
	UsageNetworkFirewall                = "usage: koto network firewall <ls|add|rm> NETWORK [RULE]"
	UsageNetworkAudit                   = "usage: koto network audit [--json] [--vm NAME] [--limit N]\n"
	UsageNetworkFirewallAdd             = "usage: koto network firewall add NETWORK '<RULE>'"
	UsageNetworkFirewallLs              = "usage: koto network firewall ls NETWORK"
	UsageNetworkFirewallRm              = "usage: koto network firewall rm NETWORK RULE-ID"
	UsageNetworkFirewallAllow           = "usage: koto network firewall allow add|remove|list VM [ENTRY] [--in] [--json]"
	UsageNetworkFirewallMode            = "usage: koto network firewall mode VM deny|allowlist|allow-all [--allow-all] [--json]"
	UsageNetworkFirewallReset           = "usage: koto network firewall reset VM [--json]"
	UsageNetworkGroup                   = "usage: koto network group %s NAME VM"
	UsageNetworkGroupAb0F               = "usage: koto network group <create|ls|inspect|attach|detach|rm>"
	UsageNetworkGroupCreate             = "usage: koto network group create NAME [--vms VM,...]"
	UsageNetworkGroupInspect            = "usage: koto network group inspect NAME"
	UsageNetworkGroupLs                 = "usage: koto network group ls"
	UsageNetworkGroupRm                 = "usage: koto network group rm NAME"
	UsageNetworkInspect                 = "usage: koto network inspect NAME"
	UsageNetworkIp                      = "usage: koto network ip <ls|alloc|release>"
	UsageNetworkLs                      = "usage: koto network ls\n"
	UsageNetworkPolicy                  = "usage: koto network policy %s POLICY NETWORK"
	UsageNetworkPolicy044C              = "usage: koto network policy <ls|create|update|rm|rule|attach|detach>"
	UsageNetworkPolicyCreate            = "usage: koto network policy create NAME"
	UsageNetworkPolicyLs                = "usage: koto network policy ls"
	UsageNetworkPolicyRm                = "usage: koto network policy rm NAME"
	UsageNetworkPolicyRule              = "usage: koto network policy rule %s POLICY [RULE]"
	UsageNetworkPolicyRule78Ab          = "usage: koto network policy rule <ls|add|rm> POLICY [RULE]"
	UsageNetworkPolicyRuleAdd           = "usage: koto network policy rule add POLICY '<RULE>'"
	UsageNetworkPolicyRuleLs            = "usage: koto network policy rule ls POLICY"
	UsageNetworkPolicyRuleRm            = "usage: koto network policy rule rm POLICY RULE-ID"
	UsageNetworkPolicyUpdate            = "usage: koto network policy update NAME --default allow|deny"
	UsageNetworkRm                      = "usage: koto network rm NAME..."
	UsageNetworkRmE5Eb                  = "usage: koto network rm [-f] NAME...\n"
	UsageNetworkRoute                   = "usage: koto network route %s CIDR [via GATEWAY] [dev DEVICE]"
	UsageNetworkRouteC3Fc               = "usage: koto network route <ls|add|rm> [CIDR] [via GATEWAY] [dev DEVICE]"
	UsageNetworkRouteCa10               = "usage: koto network route <ls|add|rm>"
	UsageNetworkUpdate                  = "usage: koto network update NAME [--subnet CIDR]"
	UsageOs                             = "usage: koto os (removed): koto pull / koto import / koto image ls"
	UsageOsPull                         = "usage: koto (removed): see koto help"
	UsagePull                           = "usage: koto pull [--json] [--format squashfs|ext4] [--force] [REGISTRY/]REPO[:TAG]\n"
	UsageOsImport                       = "usage: koto (removed): see koto help"
	UsageOsLs                           = "usage: koto (removed): see koto help"
	UsagePortLs                         = "usage: koto port (removed): no host DNAT; guest IP + baked allow_in"
	UsagePortForward                    = "usage: koto port-forward (removed): no host DNAT; guest IP + baked allow_in"
	UsagePortInspect                    = "usage: koto port (removed): no host DNAT; guest IP + baked allow_in"
	UsagePortPublish                    = "usage: koto port (removed): no host DNAT; guest IP + baked allow_in"
	UsagePortRm                         = "usage: koto port (removed): no host DNAT; guest IP + baked allow_in"
	UsagePortUpdate                     = "usage: koto port (removed): no host DNAT; guest IP + baked allow_in"
	UsagePreset                         = "usage: koto preset (removed): firecracker.yml + rebuild"
	UsagePresetCreate                   = "usage: koto (removed): see koto help"
	UsagePresetRm                       = "usage: koto (removed): see koto help"
	UsageProfileCreate                  = "usage: koto (removed): see koto help"
	UsageProfileCreate80B3              = "usage: koto (removed): see koto help"
	UsageProfileInspect                 = "usage: koto (removed): see koto help"
	UsageProfileLs                      = "usage: koto (removed): see koto help"
	UsageProfileUse                     = "usage: koto (removed): see koto help"
	UsageRename                         = "usage: koto rename OLD NEW"
	UsageRestart                        = "usage: koto restart NAME..."
	UsageRm                             = "usage: koto rm [-f] NAME..."
	UsageRmi                            = "usage: koto rmi [-f] IMAGE..."
	UsageRoot                           = "usage: koto %s NAME..."
	UsageRoot8855                       = "usage: koto %s [flags] IMAGE [COMMAND...]"
	UsageSave                           = "usage: koto save IMAGE [-o FILE] [--format koto|oci]"
	UsageSecurity                       = "usage: koto security check"
	UsageSecurityProfile                = "usage: koto (removed): see koto help"
	UsageSecurityProfileCompile         = "usage: koto (removed): see koto help"
	UsageSecurityProfile55E1            = "usage: koto (removed): see koto help"
	UsageSecurityProfileExport          = "usage: koto (removed): see koto help"
	UsageSecurityProfileShow            = "usage: koto (removed): see koto help"
	UsageSecurityProfileValidate        = "usage: koto (removed): see koto help"
	UsageSnapshotCreate                 = "usage: koto snapshot create NAME [--label L] [--diff] [--sync-files=true|false] (default true)"
	UsageSnapshotCreate79Be             = "usage: koto snapshot create NAME [--label L] [--diff] [--sync-files=true|false] (default true; --sync-files=false opts out)\n"
	UsageSnapshotExport                 = "usage: koto snapshot export ID"
	UsageSnapshotImport                 = "usage: koto snapshot import FILE"
	UsageSnapshotInspect                = "usage: koto snapshot inspect ID"
	UsageSnapshotLs                     = "usage: koto snapshot ls [NAME]\n"
	UsageSnapshotRestore                = "usage: koto snapshot restore <NAME --label L|VM/LABEL>"
	UsageSnapshotRestore3492            = "usage: koto snapshot restore NAME --label L [--mem-backend File|Uffd|SharedMemfd] [--clock-realtime] [--huge-pages Snapshot|None|Transparent|2M] [--track-dirty-pages] [--drive-override ID=PATH] [--pmem-override ID=PATH] [--network-override ID=DEV] [--vsock-override UDS]\n"
	UsageSnapshotPrune                  = "usage: koto snapshot prune [-f] [VM]"
	UsageSnapshotRm                     = "usage: koto snapshot rm NAME --label L [-f]\n"
	UsageSnapshotRm5E9D                 = "usage: koto snapshot rm NAME --label L"
	UsageStart                          = "usage: koto start NAME..."
	UsageStats                          = "usage: koto stats NAME..."
	UsageStop                           = "usage: koto stop [-t SECONDS] NAME..."
	UsageSystem                         = "usage: koto system <df|prune|info>"
	UsageSystemDf                       = "usage: koto system df\n"
	UsageSystemLogs                     = "usage: koto (removed): see koto help"
	UsageSystemLogsExport               = "usage: koto (removed): see koto help"
	UsageSystemPrune                    = "usage: koto system prune [-f]\n"
	UsageSystemStart                    = "usage: koto (removed): see koto help"
	UsageTag                            = "usage: koto tag SRC DST"
	UsageTokenRm                        = "usage: koto token rm REGISTRY"
	UsageTop                            = "usage: koto top NAME..."
	UsageVm                             = "usage: koto vm %s NAME KEY=VALUE"
	UsageVm488D                         = "usage: koto vm %s NAME"
	UsageVm4Bc2                         = "usage: koto vm %s NAME [KEY=VALUE]"
	UsageVmAction                       = "usage: koto vm action VM <FlushMetrics|InstanceStart|SendCtrlAltDel>"
	UsageVmApiRaw                       = "usage: koto vm api raw VM METHOD PATH [--allow-write] [-f FILE]"
	UsageVmHibernate                    = "usage: koto vm hibernate NAME..."
	UsageVmWake                         = "usage: koto vm wake NAME..."
	UsageVmBalloon                      = "usage: koto vm balloon <show|set|resize|statistics|hinting|reporting> VM"
	UsageVmBalloonResize                = "usage: koto vm balloon resize VM <MiB|--target MiB>"
	UsageVmBalloonHinting               = "usage: koto vm balloon hinting <status|start|stop> VM [--acknowledge-on-stop]"
	UsageVmBalloonHintingF61D           = "usage: koto vm balloon hinting <status|start|stop> VM"
	UsageVmBalloonHintingStart          = "usage: koto vm balloon hinting start VM [--acknowledge-on-stop]"
	UsageVmBalloonReporting             = "usage: koto vm balloon reporting <enable|disable> VM"
	UsageVmBalloonStatistics            = "usage: koto vm balloon statistics VM [--interval S]"
	UsageVmBalloonSet                   = "usage: koto vm balloon set VM [--target MiB] [--deflate-on-oom[=false]] [--stats-polling S] [--free-page-reporting[=false]] [--free-page-hinting[=false]]"
	UsageVmBalloonSet8471               = "usage: koto vm balloon set VM --target MiB"
	UsageVmBootArgsSet                  = "usage: koto vm boot-args set NAME ARGS"
	UsageVmBootSource                   = "usage: koto vm boot-source <show|set> VM"
	UsageVmBootSourceSet                = "usage: koto vm boot-source set VM [--kernel PATH] [--args ARGS] [--initrd PATH]"
	UsageVmClone                        = "usage: koto vm clone SOURCE DEST"
	UsageVmCommit                       = "usage: koto vm commit NAME IMAGE"
	UsageVmConfig                       = "usage: koto vm config <show|diff|export|apply|validate> VM"
	UsageVmConfigApply                  = "usage: koto vm config apply VM -f FILE"
	UsageVmConfigExport                 = "usage: koto vm config export VM -o FILE"
	UsageVmCpuConfig                    = "usage: koto vm cpu-config <show|set> VM [-f FILE | TEMPLATE]"
	UsageVmCpuConfig5368                = "usage: koto vm cpu-config <show|set> VM"
	UsageVmCpuConfigSet                 = "usage: koto vm cpu-config set VM [-f FILE | TEMPLATE]"
	UsageVmDebug                        = "usage: koto vm debug NAME"
	UsageVmDeviceLs                     = "usage: koto vm device ls NAME"
	UsageVmDevicePassthrough            = "usage: koto vm device-passthrough <ls|add|inspect|rm> VM"
	UsageVmDevicePassthroughAdd         = "usage: koto vm device-passthrough add VM --id ID --sbdf BDF [--host-device PATH]"
	UsageVmDevicePassthroughAdd4757     = "usage: koto vm device-passthrough add VM --id ID --sbdf BDF"
	UsageVmDevicePassthroughInspect     = "usage: koto vm device-passthrough inspect VM ID"
	UsageVmDevicePassthroughRm          = "usage: koto vm device-passthrough rm VM ID [--force]"
	UsageVmDiff                         = "usage: koto vm diff NAME"
	UsageVmDisk                         = "usage: koto vm disk <resize|grow-fs> NAME DRIVE-ID"
	UsageVmDiskResize                   = "usage: koto vm disk resize NAME DRIVE-ID --size SIZE"
	UsageVmDrive                        = "usage: koto vm drive %s [set] VM DRIVE-ID VALUE"
	UsageVmDriveAttach                  = "usage: koto vm drive attach VM --id ID <--path FILE|--socket PATH> [--mount /PATH] [--root] [--read-only] [--io-engine Sync|Async] [--cache Unsafe|Writeback] [--num-queues N] [--blk-size N] [--discard] [--image-format Raw|Vmdk] [--dmb-size-mib N]"
	UsageVmDriveAttach85Fb              = "usage: koto vm drive attach VM --id ID <--path FILE|--socket PATH> [flags]"
	UsageVmDriveAttachA0C0              = "usage: koto vm drive attach VM <DRIVE-ID PATH|--id ID <--path FILE|--socket PATH>> [flags]"
	UsageVmDriveCbba                    = "usage: koto vm drive <ls|inspect|attach|detach|update|rate-limit|rate-limit-rm>"
	UsageVmDriveDetach                  = "usage: koto vm drive detach VM DRIVE-ID [--force]"
	UsageVmDriveInspect                 = "usage: koto vm drive inspect VM DRIVE-ID"
	UsageVmDriveLs                      = "usage: koto vm drive ls NAME"
	UsageVmDrivePathSet                 = "usage: koto vm drive path set VM DRIVE-ID PATH"
	UsageVmDriveRateLimitRm             = "usage: koto vm drive rate-limit-rm VM DRIVE-ID"
	UsageVmDriveRateLimitSet            = "usage: koto vm drive rate-limit set VM DRIVE-ID [--bw-size BYTES] [--bw-refill MS] [--one-time-burst BYTES] [--ops-size N] [--ops-refill MS]  (--bw-bytes is an alias of --bw-size; refill defaults to 1000ms)"
	UsageVmDriveSetRoot                 = "usage: koto vm drive set-root VM DRIVE-ID"
	UsageVmDriveTopology                = "usage: koto vm drive topology [set] VM DRIVE-ID"
	UsageVmDriveUpdate                  = "usage: koto vm drive update VM DRIVE-ID <--path FILE|--socket PATH>"
	UsageVmEnclave                      = "usage: koto vm enclave <show|set> VM [--enabled] [-f FILE]"
	UsageVmEnclave1413                  = "usage: koto vm enclave <show|set> VM"
	UsageVmEnclaveSet                   = "usage: koto vm enclave set VM [--enabled] [--cpu-ids 0,1] [--debug-mode] [--direct-mode] [--cpu-overcommit] [--cpu-accounting] [--hotplug-mode M] [-f FILE]"
	UsageVmEntropy                      = "usage: koto vm entropy <show|set> VM"
	UsageVmEntropySet                   = "usage: koto vm entropy set VM [--bw-bytes SIZE] [--bw-burst SIZE] [--bw-refill MS] [--ops-per-sec N] [--ops-burst N] [--ops-refill MS] [--disable]"
	UsageVmEnv                          = "usage: koto vm env %s NAME"
	UsageVmEnv3Dd9                      = "usage: koto vm env <ls|set|unset> NAME"
	UsageVmEnvSet                       = "usage: koto vm env set NAME KEY=VALUE"
	UsageVmEnvUnset                     = "usage: koto vm env unset NAME KEY"
	UsageVmExport                       = "usage: koto vm export NAME -o FILE"
	UsageVmExport9A61                   = "usage: koto vm export NAME -o FILE\n"
	UsageVmHealth                       = "usage: koto vm health NAME"
	UsageVmHealthCheckSet               = "usage: koto vm health-check set NAME COMMAND"
	UsageVmHotplugMemory                = "usage: koto vm hotplug-memory <show|set|resize> VM"
	UsageVmHotplugMemoryResize          = "usage: koto vm hotplug-memory resize VM --requested-size MiB"
	UsageVmHotplugMemorySet             = "usage: koto vm hotplug-memory set VM [--total-size MiB] [--slot-size MiB] [--block-size MiB] [--requested-size MiB]"
	UsageVmHotplugMemorySet6Cbc         = "usage: koto vm hotplug-memory set VM --total-size MiB"
	UsageVmImport                       = "usage: koto vm import FILE [--name NEW]"
	UsageVmImport603D                   = "usage: koto vm import FILE [--name NEW]\n"
	UsageVmInstanceInfo                 = "usage: koto vm instance-info NAME"
	UsageVmKernel                       = "usage: koto vm kernel <set|inspect> NAME [KERNEL]"
	UsageVmKernelSet                    = "usage: koto vm kernel set NAME KERNEL"
	UsageVmLoggerShow                   = "usage: koto vm logger show VM"
	UsageVmLoggerSet                    = "usage: koto vm logger set VM [--level LEVEL] [--log-path PATH] [--show-level[=false]] [--show-log-origin[=false]] [--module NAME]"
	UsageVmLoggerSet0647                = "usage: koto vm logger set VM [LEVEL] [--level LEVEL] [--log-path PATH] [--show-level] [--show-log-origin] [--module NAME]"
	UsageVmLoggerSet30D1                = "usage: koto vm logger <show|set> VM [--level LEVEL] [--log-path PATH] [--show-level] [--show-log-origin] [--module NAME]"
	UsageVmMachineConfig                = "usage: koto vm machine-config %s VM"
	UsageVmMachineConfig8A46            = "usage: koto vm machine-config <show|set|patch>"
	UsageVmMachineConfigPatch           = "usage: koto vm machine-config patch VM -f FILE"
	UsageVmMachineConfigSet             = "usage: koto vm machine-config set VM [--vcpus N] [--memory MiB] [--smt[=false]] [--cpu-template T] [--huge-pages H] [--track-dirty-pages[=false]] [--pcie-hotplug-ports N] [--mem-backend SharedMemfd:/path|--mem-backend=]"
	UsageVmMachineConfigSetBb82         = "usage: koto vm machine-config set VM [flags]"
	UsageVmMetrics                      = "usage: koto vm metrics <NAME [--json|--raw] [--interval SECONDS] [--watch] [-o FILE]|set VM [flags]|show VM|flush NAME>  (all Firecracker metrics fields grouped; --json numeric, --raw one-line record)"
	UsageVmMetrics72F9                  = "usage: koto vm metrics NAME"
	UsageVmMetricsSet                   = "usage: koto vm metrics set VM [--metrics-path PATH] [--emit-id] [--property K=V] [--clear-properties]"
	UsageVmMetricsShow                  = "usage: koto vm metrics show VM"
	UsageVmMetricsFlush                 = "usage: koto vm metrics flush NAME"
	UsageVmMmds                         = "usage: koto vm mmds "
	UsageVmMmds55C6                     = "usage: koto vm mmds %s VM -f FILE"
	UsageVmMmdsConfig                   = "usage: koto vm mmds config <show|set> VM [flags]"
	UsageVmMmdsConfigAa33               = "usage: koto vm mmds config <show|set> VM"
	UsageVmMmdsConfigSet                = "usage: koto vm mmds config set VM [--version V1|V2] [--ipv4 ADDR] [--imds-compat[=false]] [--disable-host-get[=false]] [--iface ID]"
	UsageVmMmdsConfigSet5046            = "usage: koto vm mmds config set VM [flags]"
	UsageVmMmdsDce9                     = "usage: koto vm mmds <show|inspect|enable|disable|version|set|patch|get|config>"
	UsageVmMmdsDdd5                     = "usage: koto vm mmds %s VM"
	UsageVmMmdsVersionSet               = "usage: koto vm mmds version set VM <V1|V2>"
	UsageVmNetwork                      = "usage: koto vm network <ls|add|remove>"
	UsageVmNetworkAdd                   = "usage: koto vm network add NAME NETWORK"
	UsageVmNetworkInterface             = "usage: koto vm network-interface %s VM"
	UsageVmNetworkInterfaceAdd          = "usage: koto vm network-interface add VM --id ID [--host-dev TAP] [--mac MAC] [--mtu N] [--dmb-size-mib N] [--rx-bw BYTES] [--tx-bw BYTES]"
	UsageVmNetworkInterfaceD0F8         = "usage: koto vm network-interface <ls|add|set|rm|mac|rate-limit>"
	UsageVmNetworkInterfaceRateLimit    = "usage: koto vm network-interface rate-limit <set|rm> VM IFACE-ID"
	UsageVmNetworkInterfaceRateLimitRm  = "usage: koto vm network-interface rate-limit rm VM IFACE-ID"
	UsageVmNetworkInterfaceRateLimitSet = "usage: koto vm network-interface rate-limit set VM IFACE-ID [--rx-bw BYTES] [--rx-refill MS] [--rx-burst BYTES] [--rx-ops N] [--rx-ops-refill MS] [--tx-bw BYTES] [--tx-refill MS] [--tx-burst BYTES] [--tx-ops N] [--tx-ops-refill MS]  (at least one direction; the other is left unchanged)"
	UsageVmNetworkInterfaceSet          = "usage: koto vm network-interface set VM IFACE-ID [--mtu N] [--dmb-size-mib N] [--mac MAC] [--host-dev TAP] [--rx-bw BYTES] [--tx-bw BYTES]"
	UsageVmNetworkInterfaceMacSet       = "usage: koto vm network-interface mac set VM IFACE-ID MAC"
	UsageVmNetworkInterfaceRm           = "usage: koto vm network-interface rm VM [IFACE-ID] [--force]"
	UsageVmNetworkLs                    = "usage: koto vm network ls NAME"
	UsageVmNetworkRemove                = "usage: koto vm network remove NAME NETWORK"
	UsageVmPmem                         = "usage: koto vm pmem %s VM"
	UsageVmPmem5D6E                     = "usage: koto vm pmem <ls|add|inspect|rm|rate-limit> VM"
	UsageVmPmemAdd                      = "usage: koto vm pmem add VM --id ID --path FILE [--read-only] [--root]"
	UsageVmPmemAdd93Eb                  = "usage: koto vm pmem add VM --id ID --path FILE"
	UsageVmPmemInspect                  = "usage: koto vm pmem inspect VM ID"
	UsageVmPmemRateLimitSet             = "usage: koto vm pmem rate-limit set VM ID [--bw-size BYTES] [--bw-refill MS] [--one-time-burst BYTES] [--ops-size N] [--ops-refill MS]"
	UsageVmPmemRateLimitRm              = "usage: koto vm pmem rate-limit rm VM ID"
	UsageVmPmemRm                       = "usage: koto vm pmem rm VM ID [--force]"
	UsageVmPresetApply                  = "usage: koto (removed): see koto help"
	UsageVmResize                       = "usage: koto vm resize NAME --cpus N --memory MiB"
	UsageVmRestartPolicySet             = "usage: koto vm restart-policy set NAME POLICY"
	UsageVmRootfs                       = "usage: koto vm rootfs <set|inspect> NAME [IMAGE]"
	UsageVmRootfsInspect                = "usage: koto vm rootfs inspect NAME"
	UsageVmRootfsSet                    = "usage: koto vm rootfs set NAME IMAGE"
	UsageVmSerial                       = "usage: koto vm serial <show|set> VM"
	UsageVmSerialSet                    = "usage: koto vm serial set VM [--out-path PATH] [--bw-bytes SIZE] [--bw-burst SIZE] [--bw-refill MS]"
	UsageVmUnlabel                      = "usage: koto vm unlabel NAME KEY"
	UsageVmVolume                       = "usage: koto vm volume <ls|add|remove>"
	UsageVmVolumeAdd                    = "usage: koto vm volume add NAME VOLUME --mount PATH"
	UsageVmVolumeLs                     = "usage: koto vm volume ls NAME"
	UsageVmVolumeRemove                 = "usage: koto vm volume remove NAME VOLUME"
	UsageVmVsock                        = "usage: koto vm vsock %s VM"
	UsageVmVsockAb59                    = "usage: koto vm vsock <ls|inspect|show|set|rm|connect|listen|exec>"
	UsageVmVsockConnect                 = "usage: koto vm vsock connect VM PORT"
	UsageVmVsockListen                  = "usage: koto vm vsock listen VM PORT"
	UsageVmVsockRm                      = "usage: koto vm vsock rm VM"
	UsageVmVsockSet                     = "usage: koto vm vsock set VM [--vsock-id ID] [--uds-path PATH] [--cid N] [--dmb-size-mib MiB]"
	UsageVmVsockSet6A74                 = "usage: koto vm vsock set VM [--vsock-id ID] [--uds-path PATH] [--cid N] [--dmb-size-mib MiB]"
	UsageVolume                         = "usage: koto volume %s NAME"
	UsageVolumeAttach                   = "usage: koto volume attach NAME VM --mount /PATH [--read-only]"
	UsageVolumeAttach74F3               = "usage: koto volume attach NAME VM --mount /PATH [--read-only]\n"
	UsageVolumeBackup                   = "usage: koto volume backup NAME [-o FILE]"
	UsageVolumeCheck                    = "usage: koto volume check NAME"
	UsageVolumeCheckC087                = "usage: koto volume check NAME\n"
	UsageVolumeClone                    = "usage: koto volume clone SOURCE DEST"
	UsageVolumeClone998F                = "usage: koto volume clone SOURCE DEST\n"
	UsageVolumeCp                       = "usage: koto volume cp (removed): no host in-place edit of guest disk; scp root@<vm-ip> yourself, offline volume backup/restore/clone whole file"
	UsageVolumeCreate                   = "usage: koto volume create [--size 1g] [--format ext4|squashfs|raw] [--seed DIR] NAME"
	UsageVolumeCreateC932               = "usage: koto volume create [--size 1g] [--format ext4|squashfs|raw] [--seed DIR] [--label LABEL] [--mkfs-opts OPTS] [--read-only] NAME\n"
	UsageVolumeDetach                   = "usage: koto volume detach NAME VM"
	UsageVolumeDetach2Bd9               = "usage: koto volume detach NAME VM\n"
	UsageVolumeFormat                   = "usage: koto volume format NAME [--force]"
	UsageVolumeFormat4113               = "usage: koto volume format NAME [--force]\n"
	UsageVolumeInspect                  = "usage: koto volume inspect NAME..."
	UsageVolumeLs                       = "usage: koto volume ls\n"
	UsageVolumePrune                    = "usage: koto volume prune [-f]"
	UsageVolumeResize                   = "usage: koto volume resize NAME --size SIZE"
	UsageVolumeResize1A99               = "usage: koto volume resize NAME --size SIZE\n"
	UsageVolumeRestore                  = "usage: koto volume restore NAME -f BACKUP.gz [--force]"
	UsageVolumeRm                       = "usage: koto volume rm NAME..."
	UsageVolumeRmE490                   = "usage: koto volume rm [-f] NAME...\n"
	UsageVolumeSnapshot                 = "usage: koto volume snapshot <create|ls> NAME"
	UsageVolumeUsage                    = "usage: koto volume usage NAME"
	UsageWait                           = "usage: koto wait NAME..."
)

// PlannedGroupUsage / UnknownGroupCommand are the format templates for
// noun groups whose verbs are specified but not built yet.
const (
	PlannedGroupUsage   = "usage: koto %s <%s>\n\nAll %s commands are %s. They exit 2 with a clear message until built.\n"
	UnknownGroupCommand = "unknown %s command %q. usage: koto %s <%s>"
)
