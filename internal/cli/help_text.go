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

usage: koto <command> [flags]        (grammar: koto <noun> <verb>, plus Docker shortcuts)

Host & Declarative
  init, install, uninstall, upgrade, version, doctor, node, login, logout
  info [--json], status [--json] (alias of system status/info), events
  apply, diff, delete, get
  completion bash|zsh|fish
  system info|status|start|stop|restart|logs|prune|df
  host top|capacity
  os pull|ls
  profile create|ls|use|inspect
  preset ls|create|inspect|rm

Images and builds
  build, build cache ls|prune, convert
  image ls|inspect|verify|tag|rm|history|diff|export|import|save|load|
        prune|mount|unmount|pull|push|convert
  registry ls|add|inspect|login|logout|rm|search
  save|load|push|pull|tag|rmi|search|history|commit|export|import
  manifest inspect|create
  kernel ls|add|inspect|rm

Virtual machines
  run, create, ps, start, stop, restart, pause, unpause, kill, rm
  vm create|run|up|ls|inspect|config|start|stop|restart|pause|unpause|
     kill|rm|rename|update|resize|clone|commit|diff|export|wait|events|
     logs|stats|metrics|health|top|exec|cp|attach|console|debug
  vm rootfs|network|volume|drive|machine-config|cpu-config|hotplug-memory|
     boot-source|mmds|balloon|entropy|serial|logger|enclave|pmem|
     device-passthrough|api|vsock

Storage and networking
  volume create|ls|inspect|attach|detach|resize|clone|snapshot|backup|
         restore|check|format|mount|unmount|usage|cp|prune|rm
  network create|ls|inspect|connect|disconnect|update|policy|dns|route|
          prune|rm|group|tap|bridge|ip|nat|firewall
  port publish|ls|inspect|update|rm

Snapshots, access and observability
  snapshot create|ls|inspect|restore|export|import|prune|rm
  checkpoint create|restore|ls
  agent join|run|status|leave (node) · agent install|status|restart|logs VM (guest)
  console attach|detach|logs|inspect
  metrics host|node|firecracker|prometheus
  jailer status|inspect|verify|logs|cleanup|cgroups|limits|netns|config|
         start|stop
  security check | security profile list|show|validate|export|compile
  cpu-template list|show|init|validate|helper
  compose up|down|ps|logs|config|build|pull|restart|stop|start|exec|rm|top

Environment: KOTO_HOME (state folder, default /var/lib/koto), KOTO_KERNEL (vmlinux),
KOTO_TOKEN (registry token), KOTO_REGISTRY (default registry host).
Exit codes: 0 ok, 1 failed, 2 usage/not implemented, 3 not found,
4 host problem, 5 build failed.

Run koto help <command> for details.
`

// UsageByCmd maps a command name to its usage text.
var UsageByCmd = map[string]string{
	"run": `usage: koto run [-d] [flags] IMAGE [COMMAND...]

Checks if IMAGE exists locally; if missing, automatically builds it from firecracker-build.yml
(if declared) or pulls it via Koto's pure-Go OCI v2 client, then boots a Firecracker
v1.19.0 microVM. When -f firecracker.yml (or cwd firecracker.yml) is referenced, unset VM/
network/security parameters are inherited from firecracker.yml; CLI flags always override.

  -d                          Run in the background
  --name NAME                 VM name (lowercase, unique)
  --hostname HOST             Guest hostname
  -f, --file PATH             Optional firecracker.yml recipe/config path
                              (koto.yml legacy alias, deprecated)
  --pull missing|always|never Image resolution policy (default missing)
  --label K=V                 Labels (repeatable)
  --cpus N                    vCPU count (default 1, or the current profile)
  --memory MiB                Memory (default 256, or the current profile)
  --smt                       Enable hyperthreading (SMT)
  --cpu-template T            None|C3|T2|T2S|T2CL|T2A|V1N1 (or custom name)
  --cpu-config FILE           Custom Firecracker /cpu-config JSON file
  --huge-pages MODE           None|Transparent|2M
  --pcie-hotplug-ports N      PCIe hotplug ports (0..31; omits pci=off)
  --track-dirty-pages         Enable dirty page tracking for diff snapshots
  -u, --user USER             Guest workload user (name or uid:gid)
  -w, --workdir DIR           Guest working directory
  --entrypoint CMD            Override image ENTRYPOINT
  --stop-signal SIG           Graceful stop signal (default SIGTERM)
  --stop-timeout SEC          Wait before SIGKILL (default 10)
  -e K=V                      Environment (repeatable)
  --env-file FILE             Read environment from a file
  -p [HOST_IP:]HOST:GUEST     Publish a port (default: NO ports forwarded)
  -v SRC:DST[:ro]             Volume name or host folder (repeatable)
  --tmpfs PATH[:size=64m,mode=1777]   Memory-backed folder (repeatable)
  --writable-overlay VOLUME   Persistent overlay upper on ext4 volume (squashfs root)
  --network NAME|none         Network (default "default", localhost isolated)
  --extra-network NAME        Secondary network, real guest NIC eth1+ (repeatable)
  --ip ADDR                   Static guest IP inside the network subnet
  --dns IP                    Custom guest DNS resolver (repeatable)
  The firewall allowlist is baked into the image (firecracker-build.yml
                              networking.firewall: mode deny|allowlist|allow-all
                              + allow_out/allow_in); runtime cannot change
                              it — edit firecracker-build.yml, rebuild.
  --replicas N                Create N same-policy VMs NAME-001..NNN (needs
                              --name; no -p). Different agent types = different
                              images with different baked firewall allowlists.
  --force-capacity            Override host capacity admission (max VMs/RAM)
  --profile ai-agent          Deny-default firewall, jailer+seccomp, TTL, no -p
  --ttl DURATION              Kill VM after e.g. 30m, 2h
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
  --liveness/--readiness/--startup CMD   Health probes (guest exec)
  --autostart                 Restart policy always unless --restart given
  --secret FILE / --config FILE  Mounted read-only at /run/secrets, /run/configs
  --cpuset LIST / --cpu-shares N  cgroup v2 cpuset/weight (needs jailer/cgroup)
  --log-max-size SIZE / --log-keep N  Console log rotation at start
Planned (exit 2, v2): --spread --require
`,
	"create": "usage: koto create [flags] IMAGE [COMMAND...]\n\nSame flags as koto run (checks local image, else builds from firecracker-build.yml or pulls), without starting the VM.\nNew VMs use the jailer by default when a usable jailer binary is present\n(warned fallback to unjailed Firecracker when it is not); --no-jailer opts out.\nExisting VMs keep the jailer setting stored on their record.\n",
	"ps": `usage: koto ps [-a] [-q] [--filter K=V] [--format TEMPLATE] [--json]

  -a, --all     Include created and exited VMs
  --filter      name=web, state=running, image=..., label=K=V
  --selector k=v[,k2]  Label selector (k=v, k!=v, k, !k)
`,
	"start":   "usage: koto start NAME...\n",
	"stop":    "usage: koto stop [-t SECONDS] NAME...\n\nSends the image's stop signal, waits (default 10s), then kills.\n",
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
	"exec": `usage: koto exec [-w DIR] [-e K=V] NAME COMMAND...

Runs a command in the guest over vsock (no sshd needed).
`,
	"cp": `usage: koto cp SRC DST

Copy files in or out of a VM. The guest side is NAME:/path.
  koto cp ./index.html web:/usr/share/nginx/html/
  koto cp web:/etc/nginx/nginx.conf ./
`,
	"stats":   "usage: koto stats [--json] NAME...\n\nOne-shot CPU, memory, disk and network sample per VM.\n",
	"top":     "usage: koto top NAME...\n\nProcesses running in the guest.\n",
	"inspect": "usage: koto inspect [--json|-o json] [-f FORMAT] NAME...\n\nFull view of a VM, image, volume or network. -f is a Go template,\ne.g. koto inspect -f '{{.State}} {{.IP}}' web\n",
	"events":  "usage: koto events [-f] [--json] [--filter type=T]\n",
	"build": `usage: koto build [-f firecracker-build.yml] [--build-arg KEY=VALUE]... [-t NAME:TAG] [--builder auto|koto|packer] [--plan packer-plan.json] [--format ext4|squashfs | --ext4 | --squashfs] [--label K=V] [--strip PATH] [CONTEXT | GITHUB_URL]

Builds microVM images. Detection order: firecracker-build.yml (native, deterministic;
koto.yml legacy alias, deprecated) ->
packer (own builder: JS/React, PHP/composer, Python; install/build steps run
in a throwaway builder microVM on KVM hosts, labelled chroot fallback
without KVM or with KOTO_BUILDER_VM=0, never on host, output direct
ext4/squashfs).
No Railpack, no BuildKit, no Dockerfile builds.
FIREWALL IS MANDATORY: no networking.firewall block in firecracker-build.yml =
mode deny, deny all in+out baked into the image (apt/apk/pip/npm/DNS
will fail). Use networking: {firewall: {mode: allowlist,
allow_out: [...]}} (the firewall allowlist) for exactly what the VM
may reach, or networking: {firewall: {mode: allow-all}} to open
outbound (your responsibility, dev only). Networking is baked into
the image and immutable at runtime: change = edit firecracker-build.yml, rebuild. Build steps
(packages/run) execute in a host chroot with host network — NOT
firewalled; trusted recipes only. Baked policy governs the running VM.
--plan accepts packer plan
JSON (Railpack BuildPlan compatible). CONTEXT may be a local directory or a
GitHub/Git URL, so repos without firecracker-build.yml still build zero-config.

Subcommands:
  cache ls [--json]    List build cache entries (--json:
                       [{name,path,size_bytes}], [] when none)
  cache prune          Remove all build cache entries
`,
	"convert": `usage: koto convert [SRC | -f firecracker-build.yml | GITHUB_URL] [-t DEST:TAG] [--format ext4|squashfs | --ext4 | --squashfs] [--source-format auto|oci|docker]

Converts exclusive OCI images (oci-layout dir, oci-archive:, oci://) or Docker images
(docker save tar, docker-archive:, docker://, registry refs) into native Koto microVM
squashfs or ext4 images with /koto-init. When -f firecracker-build.yml (or cwd firecracker-build.yml / GITHUB_URL)
is used, reads image recipes, format, size, kernel, strip paths, and metadata from YAML.

  -f, --file PATH                  Read image recipe(s)/defaults from firecracker-build.yml
  -t, --tag DEST:TAG               Target Koto image reference
  --fs, --format squashfs|ext4     Target rootfs format (default squashfs or firecracker-build.yml)
  --size SIZE                      Target ext4 image size (e.g. 512M, 2G)
  --comp zstd|gzip|xz|lz4          Squashfs compression algorithm (default zstd)
  --source-format auto|oci|docker  Restrict/enforce OCI-only or Docker-only input
  --kernel NAME|PATH               Pair vmlinux kernel with converted image
  --strip PATH                     Exclude path/glob from converted rootfs (repeatable)
  --label K=V                      Add image label (repeatable)
`,
	"images": "usage: koto images [--json] [--digests] [-q] [--filter K=V] [--format TEMPLATE]\n",
	"image": `usage: koto image <verb> [args]

  build [-f firecracker-build.yml] [-t TAG] [--fs]    Build microVM image from firecracker-build.yml or GitHub URL
  ls|list [--json]                       Local images
  inspect IMAGE... [--json]              Config, size, sha256, labels
  config|size|digest|ref|layers IMAGE    Single-field views of an image
  cat IMAGE PATH, ls-files IMAGE         Read/list files in the rootfs
  verify IMAGE                           Check kernel, rootfs (squashfs/ext4) and digest
  tag SRC DST, rm IMAGE..., prune [-f]   Name/remove unused images
  pull REF, push REF                     OCI registry transfer
  history IMAGE                          Steps and size per step
  diff IMAGE-A IMAGE-B                   Compare image sizes
  export IMAGE -o FILE [--format koto|oci], export-rootfs IMAGE -o FILE
  import FILE, save IMAGE [-o FILE], load FILE   Archive transfer
  mount IMAGE, unmount IMAGE             Mount rootfs read-only for inspection
  convert [SRC|-f firecracker-build.yml] [-t TAG] [--fs]   Convert OCI/Docker image to microVM rootfs
  instances IMAGE                        VMs created from this image
  label|unlabel|annotate IMAGE KEY[=VALUE]
  promote IMAGE, deprecate IMAGE         Registry promotion state
  rebuild IMAGE                          Rebuild from its recorded recipe
  cache clear IMAGE                      Drop cached build layers for IMAGE
`,
	"tag":  "usage: koto tag SRC DST\n",
	"rmi":  "usage: koto rmi [-f] IMAGE...\n",
	"push": "usage: koto push [--oci] [REGISTRY/]REPO:TAG\n\nPushes a local microVM image via Koto's pure-Go OCI Distribution v2 client.\nDefault is koto-native (exact rootfs round-trip); --oci pushes a standard\nOCI image Docker/GHCR can pull and run.\n",
	"pull": "usage: koto pull [--force] [--format ext4|squashfs | --ext4 | --squashfs] [REGISTRY/]REPO[:TAG]\n\nPulls an OCI image step-by-step ([1/4]..[4/4]) via Koto's pure-Go OCI v2 client.\nAlready-current images are skipped after a manifest-digest check\n(\"already up to date (cached)\"); --force re-pulls/repacks anyway.\nUnqualified refs (e.g. alpine:3.20) default to docker.io/library.\nDefault format squashfs (read-only; writable /tmp /run /var/log /var/tmp).\nUse --format ext4 for a writable root filesystem.\n",
	"vm": `usage: koto vm <verb> [args]

Lifecycle:
  create|run [flags] IMAGE [...]   Same flags as koto create / koto run
  create [--jailer|--no-jailer] NAME   Empty VM record (jailer on by default
                                       when a usable jailer binary is present)
  ls|list, inspect, instance-info, config show|diff|export|apply|validate|full
  up|start, stop, restart, pause, unpause, kill, rm, rename, wait, wait-healthy
  reboot, shutdown, halt, health, health-check set
  update|resize NAME [--cpus N] [--memory MiB]
  clone SOURCE DEST, commit NAME IMAGE, diff NAME, export NAME -o FILE,
  import FILE [--name N], preset apply VM PRESET
Guest access:
  exec, cp, attach|console, debug, top, stats, metrics [export|flush],
  logs, events, ip, ports, env ls|set|unset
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

  create NAME [--label L] [--diff] [--sync-files]
  ls [NAME]
  inspect ID
  restore NAME --label L [--mem-backend File|Uffd|SharedMemfd] [--clock-realtime]
                         [--huge-pages Snapshot|None|Transparent|2M] [--track-dirty-pages]
                         [--drive-override ID=PATH] [--pmem-override ID=PATH]
                         [--network-override ID=DEV] [--vsock-override UDS]
  export|import|prune|rm
`,
	"apply":  "usage: koto apply [-f firecracker.yml] [--dry-run]\n\nReconciles networks, volumes, kernels, images, and services declared in firecracker.yml (koto: 1; koto.yml is a deprecated legacy alias).\n",
	"diff":   "usage: koto diff [-f firecracker.yml]\n\nShows planned changes for firecracker.yml or compose file.\n",
	"delete": "usage: koto delete [-f firecracker.yml] [--force]\n\nRemoves VMs declared in firecracker.yml.\n",
	"get":    "usage: koto get <vm|image|volume|network|kernel|snapshot> [NAME]\n",
	"volume": `usage: koto volume <verb> [args]

  create [--size 1g] [--format ext4|squashfs|raw] [--seed DIR] [--label L] [--read-only] NAME
  ls|list [--json]                       Volumes, formats, and which VM uses each
  inspect NAME... [--json]               Size, free space, format, attached VM
  attach NAME VM --mount /PATH [--read-only]
  detach NAME VM
  resize NAME --size SIZE                Grow an ext4 volume (never shrinks)
  clone SOURCE DEST
  check NAME                             Read-only fsck
  format NAME [--force]                  New filesystem; destroys data
  backup NAME [-o FILE] / restore NAME -f BACKUP.gz
  snapshot create|ls NAME
  mount NAME, unmount NAME               Mount on the host for inspection
  usage NAME                             Space used by the volume
  cp SRC DST                             Copy files in/out (NAME:/path form)
  prune [-f]                             Remove unused volumes
  rm NAME...
`,
	"network": `usage: koto network <verb> [args]

  create [--subnet CIDR] [--driver nat|isolated|bridged] [--mtu N] [--dns IP]
         [--outbound nat|none|restricted] [--outbound-allow CIDR[:PORT]]
         [--outbound-deny CIDR[:PORT]] [--inbound deny|allow]
         [--inbound-allow CIDR[:PORT]] [--allow-localhost] NAME
  ls [--json] / inspect NAME [--json] / rm [-f] NAME...
  connect NETWORK VM / disconnect NETWORK VM
  update NAME [--subnet CIDR]
  prune [-f]                             Remove unused networks
  dns [NETWORK]                          DNS filter state for a network
  route ls|add|rm [CIDR] [via GATEWAY] [dev DEVICE]
  ip ls|alloc|release                    Guest IP allocations
  nat enable|disable NETWORK
  firewall ls|add|rm NETWORK [RULE]
  policy ls|create|update|rm|attach|detach, policy rule ls|add|rm POLICY [RULE]
  group create|ls|inspect|attach|detach|rm
  tap create|ls|rm, bridge create|ls|rm  Host tap/bridge devices
  rate-limit set NETWORK ...             Token-bucket limits
Note: per-VM egress is NOT set here; it is baked into the image via
firecracker.yml networking.firewall: {mode: deny|allowlist|allow-all, allow_out, allow_in}
(the firewall allowlist, baked into the image).
`,
	"kernel": `usage: koto kernel <verb> [args]

  ls|list [--json]                       Installed guest kernels
  add PATH                               Install a vmlinux file (name from file)
  install NAME --file PATH [--version V] Install a vmlinux under NAME
  inspect NAME... [--json]
  verify NAME                            Check the kernel file is present/valid
  use NAME                               Make it the default kernel
  rm|remove NAME [-f]
`,
	"jailer": `usage: koto jailer <verb>

New VMs run through the jailer by default when a usable jailer binary is
present; when it is missing/unusable, creation warns and falls back to
unjailed Firecracker. --no-jailer (or jailer: false in firecracker.yml) opts out
per VM. Existing VMs keep the jailer setting stored on their record.

  status                         Check jailer binary and chroot directory
  verify                         Verify firecracker & jailer binaries
  config show|set VM [flags]     Configure chroot/uid/gid/cgroup/pid-ns per VM
  cgroups VM [--cpu-quota US] [--memory MiB] [--pids N]
  limits VM [--nofile N] [--fsize-mib MiB]
  netns VM [--path PATH | --clear]
  inspect|logs|cleanup|start|stop VM
`,
	"security": `usage: koto security <verb>

  check                          Audit KOTO_HOME, /dev/kvm, localhost isolation & seccomp
  profile list|show|validate|export   Manage Firecracker seccomp filter profiles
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
	"compose": `usage: koto compose [-f FILE] [-p PROJECT] <up|down|ps|logs|config|build|pull|restart|stop|start|exec|rm|top> [flags] [SERVICE...]

Multi-service file (block-style YAML). Default file: compose.yaml,
compose.yml, koto-compose.yml or firecracker.yml in the current
directory (koto.yml legacy alias, deprecated).

Docker-style flags:
  up [-d|--detach] [SERVICE...]     start services (always detached)
  down [-v|--volumes]               stop+remove VMs; -v also removes named volumes
  ps [-a|--all]                     running only; -a also shows exited
  logs [-f|--follow] [--tail N|all] [-t|--timestamps] [SERVICE...]
  rm [-f|--force] [SERVICE...]      -f stops running VMs first
Note: -f FILE goes before the verb (koto compose -f compose.yml logs -f).
`,
	"system": `usage: koto system <verb> [args]

  info [--json]          Host/system summary (same as koto info)
  status [--json]        Same report (same as koto status)
  start                  Start VMs with an enabled restart policy
  stop [NAME...]         Stop all VMs (or the named ones)
  restart [NAME...]      Restart all VMs (or the named ones)
  logs [export -o FILE]  Show host event logs, or export them
  prune [-f]             Clean exited VMs, unused images and temporary data
  df [--json]            Show disk usage by type
`,
	"info":   "usage: koto info [--json]\n",
	"status": "usage: koto status [--json]\n\nAlias of koto system status (same report as koto info), for UI/backend callers.\n",
	"doctor": "usage: koto doctor [--json|-o json]\n\nChecks KVM, Firecracker, jailer, kernel, network and tools. Exit 4 on host problems.\nA missing/unusable jailer is a warning, not a failure: new VMs then fall back\nto unjailed Firecracker with a warning (--no-jailer opts out explicitly).\n",
	"node": `usage: koto node [detail|ls|metrics|logs] [--json] [-o json] [--tail N]

Local node detail (v1 single host), expanded: hostname, role, OS/kernel,
KVM, Firecracker and jailer presence/version, host RAM (total/free/
available/used/buffers/cached/swap with percents), CPU count/load/uptime
and /proc/stat CPU times with percents, processes, state-filesystem disk
(total/free/available/used/inodes with percents), every network interface
(rx/tx bytes/packets/errors/drops plus totals), per-VM state counts,
allocated vCPU/memory, supervisor/Firecracker pid/RSS/CPU seconds, jailer,
guest IP, published ports and metrics/log sizes with totals, bridge
kotobr0 and tap counters, ip_forward/route_localnet, and the state-dir
storage breakdown by subdir. Human output is grouped with all fields;
--json is the same report with numeric values (no subset). Cluster
registration is v1.1; role is standalone.

  detail|ls          Full node detail (default)
  metrics [--json]   Same full report as metrics (see also: koto metrics host|node)
  logs [--tail N]    Last N console-log lines per VM, prefixed [vm] (default 50, capped at 1000 per VM)
`,
	"version":  "usage: koto version [--json]\n",
	"agent":    "usage: koto agent <join|run|status|leave> [flags]\n       koto agent <install|status|restart|logs> VM\n\nNode agent dials Central outbound; no inbound port. join --central <url> --token <join-token> [--name N] [--region R] [--label k=v]. The guest agent is /koto-init (PID 1) over vsock.\n",
	"registry": "usage: koto registry <ls|add|inspect|login|logout|rm|search>\n",
	"port": `usage: koto port <verb> [args]

No host ports are published unless you ask.

  publish VM [HOST_IP:]HOST:GUEST[/tcp|udp]
  ls [--json] [VM]       Published ports (bare koto port / koto port VM = ls).
                         --json: [{vm,host_ip,host_port,guest_port,protocol,
                         id,mapping}], [] when none.
  inspect [--json] ID    One port by HOST, HOST/PROTO or HOST_IP:HOST/PROTO;
                         --json prints the same object shape as ls entries.
  update ID HOST:GUEST[/PROTO]
  rm ID
`,
	"init": "usage: koto init [--simple|--full|--compose]\n\nWrites the starter pair firecracker-build.yml (image build) + firecracker.yml (run VM); --full for koto: 1 services.\n",

	"attach":     "usage: koto attach NAME\n\nAttach to a VM console (serial). Detach with Ctrl-] where supported.\n",
	"console":    "usage: koto console <attach|detach|logs|inspect> NAME\n",
	"checkpoint": "usage: koto checkpoint <create|restore|ls> [VM|ID]\n\nVM checkpoints (Firecracker snapshots). See also: koto snapshot.\n",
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
	"metrics": `usage: koto metrics <host|node|firecracker|prometheus> [NAME|VM] [--json] [-o json] [--flush]

  host [--json]          Full rich node/host report: RAM, CPU/load/uptime/times,
                         processes, disk/inodes, interfaces, per-VM allocation and
                         Firecracker RSS/CPU, jailer, bridge/taps, sysctls, storage
                         breakdown. Human grouped, or --json numeric (no subset).
  node [NAME] [--json]   Same full report for the local node. NAME is optional
                         (the old required-NAME form still works) and is echoed
                         as requested_node next to the local hostname.
  firecracker VM [--flush] [--json|--raw]
                         Latest Firecracker metrics record from the VM metrics
                         file ($KOTO_HOME/vms/VM/metrics.json); --flush asks
                         Firecracker to write a fresh record first.
  prometheus             Prometheus text exposition (koto_vm_* gauges) for
                         scraping by a local Prometheus/node exporter.
`,
	"preset":          "usage: koto preset <ls|create|inspect|rm> [NAME] [flags]\n\nReusable VM configuration presets. create flags: --cpus N --memory MiB --kernel NAME|PATH --rootfs IMAGE --rootfs-format squashfs|ext4 --boot-args ARGS --network NAME|none --drive ID=PATH[:ro] (repeatable) [--force]. Apply with: koto vm preset apply VM PRESET (VM must be stopped).\n",
	"profile":         "usage: koto profile <create|ls|use|inspect> [NAME]\n\nNamed default profiles for run/create.\n",
	"os":              "usage: koto os <pull|ls>\n\nGuest OS base image helpers.\n",
	"save":            "usage: koto save IMAGE [-o FILE] [--format koto|oci]\n\nSave a local image to a tar archive (docker save equivalent).\n--format oci writes a standard OCI layout tar.\n",
	"manifest":        "usage: koto manifest <inspect REF|create REF MANIFEST...>\n\nInspect a registry manifest/index, or push an OCI index (multi-arch list).\n",
	"search":          "usage: koto search TERM [--json]\n\nSearch the default registry (alias of koto registry search).\n",
	"history":         "usage: koto history IMAGE\n\nImage build steps and sizes (alias of koto image history).\n",
	"commit":          "usage: koto commit VM [IMAGE:TAG]\n\nCommit a VM rootfs as a new image (alias of koto vm commit).\n",
	"export":          "usage: koto export IMAGE -o FILE [--format koto|oci]\n\nExport an image archive (alias of koto image export).\n",
	"import":          "usage: koto import FILE\n\nImport an image archive (alias of koto load; auto-detects koto/OCI/Docker tar).\n",
	"load":            "usage: koto load FILE\n\nLoad an image archive (docker load equivalent). Auto-detects koto save,\nstandard OCI layout and Docker save tars.\n",
	"login":           "usage: koto login [REGISTRY]\n\nLog in to an OCI registry. Token via stdin or KOTO_TOKEN.\n",
	"logout":          "usage: koto logout [REGISTRY]\n",
	"completion":      "usage: koto completion bash|zsh|fish\n\nPrint shell completion script.\n",
	"host":            "usage: koto host [top|capacity [--json]]\n\nHost overview (koto info), host process top, or capacity/headroom.\n",
	"host capacity":   "usage: koto host capacity [--json]\n",
	"up":              "usage: koto up [-f FILE] [-p PROJECT] [-d|--detach]\n\nAlias of koto compose up.\n",
	"down":            "usage: koto down [-f FILE] [-p PROJECT] [-v|--volumes]\n\nAlias of koto compose down.\n",
	"port-forward":    "usage: koto port-forward VM HOST:GUEST[/tcp|udp]\n\nAlias of koto port publish. No ports are published unless you ask.\n",
	"update":          "usage: koto update NAME [--cpus N] [--memory MiB]\n\nUpdate VM resources (docker update equivalent).\n",
	"install":         "usage: koto install [--prefix DIR] [--from PATH] [--init-from PATH] [--skip-doctor]\n\nInstalls this koto binary (and a sibling koto-init when present) into --prefix (default /usr/local/bin), creates the state directories, then runs the koto doctor host checks. Firecracker and a guest kernel are not downloaded; doctor lists what is missing (docs/INSTALL.md).\n",
	"uninstall":       "usage: koto uninstall [--prefix DIR] [--purge] [--force]\n\nRemoves koto and koto-init from --prefix (default /usr/local/bin). State is preserved unless --purge deletes $KOTO_HOME. Refuses while VMs are running unless --force.\n",
	"upgrade":         "usage: koto upgrade [--check] [--from PATH] [--prefix DIR] [--force] [--skip-doctor]\n\n--check reports the running/installed versions. --from installs a newer local koto binary after a version check (downgrades need --force). Remote download is not built in this beta: no signed release channel is configured, so plain koto upgrade exits 2.\n",
	"debug":           "usage: koto debug NAME [COMMAND...]\n\nToolbox shell in a running VM via the guest agent, without changing its image.\n",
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
	UsageApply                       = "usage: koto apply [-f FILE] [--dry-run]"
	UsageAttach                      = "usage: koto attach NAME"
	UsageBuildCache                  = "usage: koto build cache <ls|prune>"
	UsageCheckpoint                  = "usage: koto checkpoint %s VM|ID"
	UsageCheckpointC11D              = "usage: koto checkpoint <create|restore|ls> [VM|ID] [snapshot flags]"
	UsageCompletion                  = "usage: koto completion bash|zsh|fish"
	UsageComposeExec                 = "usage: koto compose exec SERVICE COMMAND..."
	UsageConsole                     = "usage: koto console <attach|detach|logs|inspect> NAME"
	UsageConsoleDetach               = "usage: koto console detach NAME"
	UsageConsoleInspect              = "usage: koto console inspect NAME"
	UsageConvert                     = "usage: koto convert [SRC | -f firecracker-build.yml | GITHUB_URL] [-t DEST:TAG] [--format ext4|squashfs | --ext4 | --squashfs] [--source-format auto|oci|docker]"
	UsageConvert5190                 = "usage: koto convert [SRC | -f firecracker-build.yml | GITHUB_URL] [-t DEST:TAG] [--format ext4|squashfs | --ext4 | --squashfs] [--source-format auto|oci|docker]\n"
	UsageConvert58A7                 = "usage: koto convert [SRC | -f firecracker.yml] [-t DEST:TAG] [--format ext4|squashfs | --ext4 | --squashfs] [--source-format auto|oci|docker]"
	UsageCp                          = "usage: koto cp SRC DST (guest side is NAME:/path)"
	UsageCpuTemplate                 = "usage: koto cpu-template <list|show|init|validate|helper>"
	UsageCpuTemplateInit             = "usage: koto cpu-template init [-o FILE]"
	UsageCpuTemplateShow             = "usage: koto cpu-template show <NAME|FILE>"
	UsageCpuTemplateValidate         = "usage: koto cpu-template validate FILE"
	UsageDelete                      = "usage: koto delete [-f FILE] [--force]"
	UsageDiff                        = "usage: koto diff -f FILE"
	UsageDiff51Bf                    = "usage: koto diff [-f FILE]"
	UsageEvents                      = "usage: koto events [NAME]"
	UsageExec                        = "usage: koto exec [-w DIR] [-e K=V] NAME COMMAND..."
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
	UsageGet                            = "usage: koto get <vm|image|volume|network|kernel|snapshot> [NAME]"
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
	UsageInit                           = "usage: koto init [--simple|--full|--compose]"
	UsageInstall                        = "usage: koto install [--prefix DIR] [--from PATH] [--init-from PATH] [--skip-doctor]"
	UsageUninstall                      = "usage: koto uninstall [--prefix DIR] [--purge] [--force]"
	UsageUpgrade                        = "usage: koto upgrade [--check] [--from PATH] [--prefix DIR] [--force] [--skip-doctor]"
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
	UsageKernelAdd                      = "usage: koto kernel add PATH"
	UsageKernelInspect                  = "usage: koto kernel inspect NAME..."
	UsageKernelInstall                  = "usage: koto kernel install NAME --file PATH [--version V]"
	UsageKernelInstallFdc3              = "usage: koto kernel install NAME --file PATH [--version V]\n"
	UsageKernelLs                       = "usage: koto kernel ls\n"
	UsageKernelRemove                   = "usage: koto kernel remove NAME [-f]\n"
	UsageKernelRemove9289               = "usage: koto kernel remove NAME"
	UsageKernelRm                       = "usage: koto kernel rm NAME"
	UsageKernelUse                      = "usage: koto kernel use NAME"
	UsageKernelVerify                   = "usage: koto kernel verify NAME"
	UsageKill                           = "usage: koto kill [-s SIGNAL] NAME..."
	UsageLoad                           = "usage: koto load FILE"
	UsageManifest                       = "usage: koto manifest <inspect REF|create REF MANIFEST...>"
	UsageLogin                          = "usage: koto login [REGISTRY]"
	UsageLogs                           = "usage: koto logs [-f] [-t] [--tail N] NAME"
	UsageMetrics                        = "usage: koto metrics <host|node|firecracker|prometheus> [NAME|VM] [--json] [--flush]"
	UsageMetricsHost                    = "usage: koto metrics host [--json] [-o json]"
	UsageNodeMetrics                    = "usage: koto node metrics [--json] [-o json]"
	UsageNodeLogs                       = "usage: koto node logs [--tail N]"
	UsageMetricsFirecracker             = "usage: koto metrics firecracker VM [--flush] [--json|--raw]  (all Firecracker metrics fields; --json numeric, --raw one-line record)"
	UsageMetricsNode                    = "usage: koto metrics node [NAME] [--json] [-o json]"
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
	UsageOs                             = "usage: koto os <pull|ls>"
	UsageOsLs                           = "usage: koto os ls\n"
	UsageOsPull                         = "usage: koto os pull IMAGE (e.g. alpine:3.20)\n"
	UsageOsPull6488                     = "usage: koto os pull IMAGE"
	UsagePortLs                         = "usage: koto port [ls] [VM]"
	UsagePortForward                    = "usage: koto port-forward VM HOST:GUEST"
	UsagePortInspect                    = "usage: koto port inspect ID (HOST or HOST/PROTO)"
	UsagePortPublish                    = "usage: koto port publish VM HOST:GUEST"
	UsagePortRm                         = "usage: koto port rm ID"
	UsagePortUpdate                     = "usage: koto port update ID HOST:GUEST[/PROTO]"
	UsagePreset                         = "usage: koto preset <ls|create|inspect|rm>"
	UsagePresetCreate                   = "usage: koto preset create NAME [--cpus N] [--memory MiB] [--kernel NAME|PATH] [--rootfs IMAGE] [--rootfs-format squashfs|ext4] [--boot-args ARGS] [--network NAME|none] [--drive ID=PATH[:ro]] [--force]"
	UsagePresetRm                       = "usage: koto preset rm NAME"
	UsageProfileCreate                  = "usage: koto profile create NAME --cpus N --memory MiB"
	UsageProfileCreate80B3              = "usage: koto profile create NAME --cpus N --memory MiB\n"
	UsageProfileInspect                 = "usage: koto profile inspect NAME..."
	UsageProfileLs                      = "usage: koto profile ls\n"
	UsageProfileUse                     = "usage: koto profile use NAME"
	UsagePull                           = "usage: koto pull [REGISTRY/]REPO[:TAG]"
	UsagePullD412                       = "usage: koto pull [--force] [REGISTRY/]REPO[:TAG]\n\nFetches OCI layers, verifies SHA256 digests, installs /koto-init, and packs microVM rootfs. Already-current images skip after a manifest check; --force re-pulls.\n"
	UsagePush                           = "usage: koto push REGISTRY/REPO:TAG"
	UsagePush774A                       = "usage: koto push [--oci] REGISTRY/REPO:TAG\n\nPushes a local Koto microVM image via OCI Distribution v2 HTTP API.\nDefault koto-native (image.json + rootfs); --oci standard OCI image.\n"
	UsageRegistry                       = "usage: koto registry %s NAME"
	UsageRegistry3905                   = "usage: koto registry <ls|add|inspect|login|logout|rm|search>"
	UsageRegistryAdd                    = "usage: koto registry add NAME URL"
	UsageRegistryInspect                = "usage: koto registry inspect NAME"
	UsageRegistryLogin                  = "usage: koto registry login NAME [--username USER]"
	UsageRegistryLoginB197              = "usage: koto registry login NAME"
	UsageRegistrySearch                 = "usage: koto registry search TERM"
	UsageRename                         = "usage: koto rename OLD NEW"
	UsageRestart                        = "usage: koto restart NAME..."
	UsageRm                             = "usage: koto rm [-f] NAME..."
	UsageRmi                            = "usage: koto rmi [-f] IMAGE..."
	UsageRoot                           = "usage: koto %s NAME..."
	UsageRoot8855                       = "usage: koto %s [flags] IMAGE [COMMAND...]"
	UsageSave                           = "usage: koto save IMAGE [-o FILE] [--format koto|oci]"
	UsageSecurity                       = "usage: koto security <check|profile>"
	UsageSecurityProfile                = "usage: koto security profile <list|show|validate|export|compile> [NAME|FILE] [OUTPUT.bpf]"
	UsageSecurityProfile55E1            = "usage: koto security profile <list|show|validate|export>"
	UsageSecurityProfileExport          = "usage: koto security profile export <advanced|basic> [-o FILE]"
	UsageSecurityProfileShow            = "usage: koto security profile show <advanced|basic|off>"
	UsageSecurityProfileValidate        = "usage: koto security profile validate FILE"
	UsageSnapshotCreate                 = "usage: koto snapshot create NAME [--label L] [--diff] [--sync-files]"
	UsageSnapshotCreate79Be             = "usage: koto snapshot create NAME [--label L] [--diff] [--sync-files]\n"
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
	UsageSystem                         = "usage: koto system <info|status|start|stop|restart|logs|prune|df>"
	UsageSystemDf                       = "usage: koto system df\n"
	UsageSystemLogs                     = "usage: koto system logs [export -o FILE]"
	UsageSystemLogsExport               = "usage: koto system logs export -o FILE"
	UsageSystemPrune                    = "usage: koto system prune [-f]\n"
	UsageSystemStart                    = "usage: koto system start"
	UsageTag                            = "usage: koto tag SRC DST"
	UsageTokenRm                        = "usage: koto token rm REGISTRY"
	UsageTop                            = "usage: koto top NAME..."
	UsageVm                             = "usage: koto vm %s NAME KEY=VALUE"
	UsageVm488D                         = "usage: koto vm %s NAME"
	UsageVm4Bc2                         = "usage: koto vm %s NAME [KEY=VALUE]"
	UsageVmAction                       = "usage: koto vm action VM <FlushMetrics|InstanceStart|SendCtrlAltDel>"
	UsageVmApiRaw                       = "usage: koto vm api raw VM METHOD PATH [--allow-write] [-f FILE]"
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
	UsageVmPresetApply                  = "usage: koto vm preset apply NAME PRESET"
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
	UsageVolumeCp                       = "usage: koto volume cp SRC DST"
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
