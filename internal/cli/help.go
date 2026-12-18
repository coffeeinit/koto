package cli

import (
	"fmt"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

// RootHelp is the text for koto help with no command.
const RootHelp = `koto — Docker-style commands for Firecracker v1.19.0 microVMs. One binary, one machine.

usage: koto <command> [flags]        (grammar: koto <noun> <verb>, plus Docker shortcuts)

Host & Declarative
  init, install, uninstall, upgrade, version, doctor, login, logout
  apply, diff, delete, get
  completion bash|zsh|fish
  system info|status|start|stop|restart|logs|prune|df
  host top

Images and builds
  build, build cache ls|prune, convert
  image ls|inspect|verify|tag|rm|history|diff|export|import|save|load|
        prune|mount|unmount|pull|push|convert
  registry ls|add|inspect|login|logout|rm|search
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
  agent install|status|restart|logs
  console attach|detach|logs|inspect
  metrics host|node|firecracker
  jailer status|inspect|verify|logs|cleanup|cgroups|limits|netns|config|
         start|stop
  security check | security profile list|show|validate|export
  cpu-template list|show|init|validate|helper
  compose up|down|ps|logs|config|build|pull|restart|stop|start|exec|rm|top

Environment: KOTO_HOME (state folder, default ~/.koto), KOTO_KERNEL (vmlinux),
KOTO_TOKEN (registry token), KOTO_REGISTRY (default registry host).
Exit codes: 0 ok, 1 failed, 2 usage/not implemented, 3 not found,
4 host problem, 5 build failed.

Run koto help <command> for details.
`

// UsageByCmd maps a command name to its usage text.
var UsageByCmd = map[string]string{
	"run": `usage: koto run [-d] [flags] IMAGE [COMMAND...]

Checks if IMAGE exists locally; if missing, automatically builds it from koto.yml
(if declared) or pulls it via Koto's pure-Go OCI v2 client, then boots a Firecracker
v1.19.0 microVM. When -f koto.yml (or cwd koto.yml) is referenced, unset VM/
network/security parameters are inherited from koto.yml; CLI flags always override.

  -d                          Run in the background
  --name NAME                 VM name (lowercase, unique)
  --hostname HOST             Guest hostname
  -f, --file PATH             Optional koto.yml recipe/config path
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
  --network NAME|none         Network (default "default", localhost isolated)
  --ip ADDR                   Static guest IP inside the network subnet
  --dns IP                    Custom guest DNS resolver (repeatable)
  --egress nat|none|restricted  Outbound traffic policy for VM
  --egress-allow CIDR[:PORT]  Allow outbound target when egress=restricted
  --egress-deny CIDR[:PORT]   Deny outbound target
  --inbound-allow CIDR[:PORT] Allow inbound source into VM
  --allow-localhost           Opt out of host localhost (127.0.0.0/8) isolation
  --jailer                    Run Firecracker inside the jailer chroot
  --jailer-uid / --jailer-gid Jailer UID/GID (default 1000)
  --cgroup-cpu / --cgroup-mem Cgroup v2 CPU quota (us) and memory limit
  --seccomp MODE              advanced (default) | basic | off | FILE
  --seccomp-filter FILE       Custom Firecracker seccomp JSON or BPF filter
  --balloon MiB               Enable virtio-balloon target memory
  --mem-hotplug MiB           Enable virtio-mem hotplug max size
  --entropy                   Enable virtio-rng entropy device
  --mmds                      Enable MMDS metadata service (V2)
  --kernel-arg ARG            Extra kernel boot argument (repeatable)
  --restart no|on-failure|always   Restart policy (default no)
  --rm                        Remove the VM when it exits

Planned (exit 2): --disk-size --net-rx-limit --net-tx-limit --disk-iops --disk-bw
--liveness --readiness --startup --autostart --secret --config --cpuset --cpu-shares
--log-max-size --log-keep --spread --require
`,
	"create": "usage: koto create [flags] IMAGE [COMMAND...]\n\nSame flags as koto run (checks local image, else builds from koto.yml or pulls), without starting the VM.\n",
	"ps": `usage: koto ps [-a] [-q] [--filter K=V] [--format TEMPLATE] [--json]

  -a, --all     Include created and exited VMs
  --filter      name=web, state=running, image=..., label=K=V
  --selector*   Label selectors are specified for v1 but not built yet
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

Not built yet (exit 2): --since --grep --source --export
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
	"inspect": "usage: koto inspect [-f FORMAT] NAME...\n\nFull view of a VM, image, volume or network. -f is a Go template,\ne.g. koto inspect -f '{{.State}} {{.IP}}' web\n",
	"events":  "usage: koto events [-f] [--json] [--filter type=T]\n",
	"build": `usage: koto build [-f koto.yml] [-t NAME:TAG] [--fs squashfs|ext4] [--label K=V] [--strip PATH] [CONTEXT | GITHUB_URL]

Builds microVM images step-by-step (Step 1/N .. Step N/N) strictly from koto.yml
YAML image recipes (no Dockerfile or external container daemon), pairs vmlinux kernels,
preserves /init symlinks, installs /koto-init, and packs squashfs (zstd) or ext4.
CONTEXT may be a local directory or a GitHub/Git URL (e.g. https://github.com/user/repo#main:subdir).
`,
	"convert": `usage: koto convert [SRC | -f koto.yml | GITHUB_URL] [-t DEST:TAG] [--fs squashfs|ext4] [--source-format auto|oci|docker]

Converts exclusive OCI images (oci-layout dir, oci-archive:, oci://) or Docker images
(docker save tar, docker-archive:, docker://, registry refs) into native Koto microVM
squashfs or ext4 images with /koto-init. When -f koto.yml (or cwd koto.yml / GITHUB_URL)
is used, reads image recipes, format, size, kernel, strip paths, and metadata from YAML.

  -f, --file PATH                  Read image recipe(s)/defaults from koto.yml
  -t, --tag DEST:TAG               Target Koto image reference
  --fs, --format squashfs|ext4     Target rootfs format (default squashfs or koto.yml)
  --size SIZE                      Target ext4 image size (e.g. 512M, 2G)
  --comp zstd|gzip|xz|lz4          Squashfs compression algorithm (default zstd)
  --source-format auto|oci|docker  Restrict/enforce OCI-only or Docker-only input
  --kernel NAME|PATH               Pair vmlinux kernel with converted image
  --strip PATH                     Exclude path/glob from converted rootfs (repeatable)
  --label K=V                      Add image label (repeatable)
`,
	"images": "usage: koto images [--json] [--digests] [-q] [--filter K=V] [--format TEMPLATE]\n",
	"image": `usage: koto image <verb>

  build [-f koto.yml] [-t TAG] [--fs]         Build microVM image from koto.yml or GitHub URL
  inspect IMAGE...                            Config, size, sha256, labels
  verify IMAGE                                Check kernel, rootfs (squashfs/ext4) and digest
  convert [SRC|-f koto.yml] [-t TAG] [--fs]   Convert OCI/Docker image or koto.yml to microVM rootfs
  prune [-f]                                  Remove unused images
  history IMAGE                               Steps and size per step
  diff SRC IMAGE                              Compare image sizes
  export IMAGE -o FILE / import FILE          Archive transfer
`,
	"tag":  "usage: koto tag SRC DST\n",
	"rmi":  "usage: koto rmi [-f] IMAGE...\n",
	"push": "usage: koto push [REGISTRY/]REPO:TAG\n\nPushes a local microVM image via Koto's pure-Go OCI Distribution v2 client.\n",
	"pull": "usage: koto pull [REGISTRY/]REPO[:TAG]\n\nPulls an OCI image step-by-step ([1/4]..[4/4]) via Koto's pure-Go OCI v2 client.\nUnqualified refs (e.g. alpine:3.20) default to docker.io/library.\n",
	"vm": `usage: koto vm <verb>

  export NAME -o FILE              Move a VM with its volumes as one file
  import FILE [--name N]           Load an exported VM
  update NAME [--cpus N] [--memory MiB]
  console NAME
  machine-config|cpu-config|boot-source|drive|network-interface|vsock
  balloon|hotplug-memory|entropy|serial|mmds|enclave|pmem|device-passthrough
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
	"apply":  "usage: koto apply [-f koto.yml] [--dry-run]\n\nReconciles networks, volumes, kernels, images, and services declared in koto.yml (koto: 1).\n",
	"diff":   "usage: koto diff [-f koto.yml]\n\nShows planned changes for koto.yml or compose file.\n",
	"delete": "usage: koto delete [-f koto.yml] [--force]\n\nRemoves VMs declared in koto.yml.\n",
	"get":    "usage: koto get <vm|image|volume|network|kernel|snapshot> [NAME]\n",
	"volume": `usage: koto volume <verb>

  create [--size 1g] [--format ext4|squashfs|raw] [--seed DIR] [--label L] [--read-only] NAME
  ls                             Volumes, formats, and which VM uses each
  inspect NAME...                Size, free space, format, attached VM
  attach NAME VM --mount /PATH [--read-only]
  detach NAME VM
  resize NAME --size SIZE        Grow an ext4 volume (never shrinks)
  clone SOURCE DEST
  check NAME                     Read-only fsck
  format NAME [--force]          New filesystem; destroys data
  backup NAME [-o FILE] / restore NAME -f BACKUP.gz
  snapshot create|ls NAME
  rm NAME...
`,
	"network": `usage: koto network <verb>

  create [--subnet CIDR] [--driver nat|isolated|bridged] [--mtu N] [--dns IP]
         [--outbound nat|none|restricted] [--outbound-allow CIDR[:PORT]]
         [--outbound-deny CIDR[:PORT]] [--inbound deny|allow]
         [--inbound-allow CIDR[:PORT]] [--allow-localhost] NAME
  ls / inspect NAME / rm NAME
  connect NETWORK VM / disconnect NETWORK VM
  update NAME [--subnet CIDR]
  ip ls|alloc|release
  nat enable|disable NETWORK
  firewall ls|add|rm NETWORK
  policy ls|create|update|rm|rule|attach|detach
`,
	"kernel": `usage: koto kernel <verb>

  ls
  install NAME --file PATH [--version V]
  inspect NAME...
  verify NAME
  use NAME            Make it the default kernel
  remove NAME
`,
	"jailer": `usage: koto jailer <verb>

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
	"cpu-template": `usage: koto cpu-template <verb>

  list                           List Firecracker built-in templates (None, C3, T2, T2S, T2CL, T2A, V1N1)
  show NAME|FILE                 Describe a built-in template or print a custom JSON
  init [-o cpu-config.json]      Generate a custom Firecracker /cpu-config template JSON
  validate FILE                  Validate a custom /cpu-config JSON file
`,
	"compose": `usage: koto compose <up|down|ps|logs|config|build|pull|restart|stop|start|exec|rm|top> [-f FILE] [-p PROJECT]

Multi-service file (block-style YAML). Default file: compose.yaml,
compose.yml or koto-compose.yml in the current directory.
`,
	"system": `usage: koto system <info|status|start|stop|restart|logs|prune|df>

  start               Start VMs with an enabled restart policy
  stop                Stop all VMs
  restart             Restart all VMs
  logs                Show host event logs
  prune [-f]          Clean exited VMs, unused images and temporary data
  df                  Show disk usage
`,
	"info":     "usage: koto info [--json]\n",
	"doctor":   "usage: koto doctor\n\nChecks KVM, Firecracker, jailer, kernel, network and tools. Exit 4 on host problems.\n",
	"version":  "usage: koto version [--json]\n",
	"agent":    "usage: koto agent <install|status|restart|logs> VM\n\nThe guest agent is /koto-init (PID 1) over vsock. install verifies it answers; restart needs a VM restart.\n",
	"registry": "usage: koto registry <ls|add|inspect|login|logout|rm|search>\n",
	"port":     "usage: koto port <publish|ls|inspect|update|rm> [VM] [HOST:GUEST[/tcp|udp]]\n\nNo host ports are published unless you ask.\n",
	"init":     "usage: koto init [--simple|--full|--compose]\n\nWrites a starter koto.yml (Simple Docker-like YAML by default, or Full koto: 1 with --full).\n",
}

// CmdHelp prints the root help, or the help for one command.
func CmdHelp(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(RootHelp)
		return nil
	}
	key := strings.Join(rest, " ")
	if u, ok := UsageByCmd[key]; ok {
		fmt.Print(u)
		return nil
	}
	if u, ok := UsageByCmd[rest[0]]; ok {
		fmt.Print(u)
		return nil
	}
	return errs.Fail(errs.ExitUsage, "no help for %q. Run koto help.", key)
}

// PlannedGroup handles a noun whose verbs are all specified but not built.
func PlannedGroup(name, verbs, when string, rest []string) error {
	usage := fmt.Sprintf("usage: koto %s <%s>\n\nAll %s commands are %s. They exit 2 with a clear message until built.\n", name, verbs, name, when)
	if len(rest) == 0 || rest[0] == "-h" || rest[0] == "--help" || rest[0] == "help" {
		fmt.Print(usage)
		return nil
	}
	verb := rest[0]
	for _, v := range strings.Split(verbs, "|") {
		if v == verb {
			return errs.NotBuilt("koto "+name+" "+verb, "")
		}
	}
	return errs.Fail(errs.ExitUsage, "unknown %s command %q. usage: koto %s <%s>", name, verb, name, verbs)
}
