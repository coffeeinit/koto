package cli

import (
	"fmt"
	"strings"

	"github.com/yourorg/koto/internal/errs"
)

// RootHelp is the text for koto help with no command.
const RootHelp = `koto — Docker-style commands for Firecracker microVMs. One binary, one machine.

usage: koto <command> [flags]        (grammar: koto <noun> <verb>, plus Docker shortcuts)

Host
  init, install, uninstall, upgrade, version, doctor, login, logout
  completion bash|zsh|fish
  system info|status|start|stop|restart|logs|prune|df
  host top

Images and builds
  build, build cache ls|prune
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
     boot-source|mmds|balloon|entropy|serial|logger|api|vsock

Storage and networking
  volume create|ls|inspect|attach|detach|resize|clone|snapshot|backup|
         restore|check|format|mount|unmount|usage|cp|prune|rm
  network create|ls|inspect|connect|disconnect|update|policy|dns|route|
          prune|rm|group|tap|bridge|ip|nat|firewall
  port publish|ls|inspect|update|rm

Snapshots, access and observability
  snapshot create|ls|inspect|restore|export|import|prune
  checkpoint create|restore|ls
  agent install|status|restart|logs
  console attach|detach|logs|inspect
  metrics host|node|firecracker
  jailer status|inspect|verify|logs|cleanup|cgroups|limits|netns|config|
         start|stop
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

Creates and starts a microVM. koto create takes the same flags, without starting.

  -d                    Run in the background
  --name NAME           VM name (lowercase, unique)
  --hostname HOST       Guest hostname
  --label K=V           Labels (repeatable)
  --cpus N              vCPU count (default 1, or the current profile)
  --memory MiB          Memory (default 256, or the current profile)
  -e K=V                Environment (repeatable)
  --env-file FILE       Read environment from a file
  -p HOST:GUEST[/tcp|udp]  Publish a port (repeatable)
  -v SRC:DST[:ro]       Volume name or host folder (repeatable)
  --tmpfs PATH[:size=64m]  Memory-backed folder (repeatable)
  --network NAME|none   Network (default "default", bridge 10.44.0.0/16)
  --ip ADDR             Static guest IP inside the network subnet
  --restart no|on-failure|always   Restart policy (default no)
  --rm                  Remove the VM when it exits

Not built yet (exit 2): --cpu-template --smt --hugepages --balloon
--mem-hotplug --disk-size --net-rx-limit --net-tx-limit --disk-iops --disk-bw
--entropy --mmds --kernel-arg --user --workdir --entrypoint --stop-signal
--stop-timeout --liveness --readiness --startup --autostart --secret --config
--cpuset --cpu-shares --log-max-size --log-keep --egress --spread --require
`,
	"create": "usage: koto create [flags] IMAGE [COMMAND...]\n\nSame flags as koto run, but does not start the VM. See koto help run.\n",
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
-it (interactive shell) is specified for v1 but not built yet.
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
	"build": `usage: koto build [-f FILE] [-t NAME:TAG] [--target STAGE] [--build-arg K=V] [--no-cache] [CONTEXT]

Builds your Dockerfile (docker or buildah on the host), applies the filter
and run settings from koto.yml in the context, installs /koto-init and packs
a read-only squashfs (zstd). Needs skopeo, umoci and mksquashfs.
`,
	"images": "usage: koto images [--json] [--digests] [-q] [--filter K=V] [--format TEMPLATE]\n",
	"image": `usage: koto image <verb>

  inspect IMAGE...   Config, size, sha256, labels
  verify IMAGE       Check kernel, rootfs and digest
  prune [-f]         Remove unused images
  history* IMAGE     Steps and size per step (not built yet)
  diff* SRC IMAGE    Size before and after stripping (not built yet)
  export* IMAGE -o FILE / import* FILE (not built yet)
`,
	"tag":  "usage: koto tag SRC DST\n",
	"rmi":  "usage: koto rmi [-f] IMAGE...\n",
	"push": "usage: koto push REGISTRY/REPO:TAG\n\nThere is no default registry. Set one in the name, KOTO_REGISTRY, or koto config.\n",
	"pull": "usage: koto pull REGISTRY/REPO:TAG\n\nFetches and verifies digests.\n",
	"vm": `usage: koto vm <verb>

  export NAME -o FILE    Move a VM with its volumes as one file
  import FILE [--name N] Load an exported VM
  update NAME [--cpus N] [--memory MiB]
  console NAME
  clone* SRC DST                           (not built yet)
`,
	"snapshot": `usage: koto snapshot <verb>

  create NAME [--label L]   Pause, snapshot memory+state, resume
  ls [NAME]                 List snapshots
  restore NAME --label L    Restore into the same VM (must be stopped)
  rm NAME --label L         Delete a snapshot
`,
	"volume": `usage: koto volume <verb>

  create [--size 1g] NAME        New ext4 volume
  ls                             Volumes and which VM uses each
  inspect NAME...                Size, free space, attached VM
  attach NAME VM --mount /PATH [--read-only]
  detach NAME VM
  resize NAME --size SIZE        Grow with an ext4 check (never shrinks)
  clone SOURCE DEST
  check NAME                     Read-only fsck
  format NAME [--force]          New filesystem; destroys data
  rm NAME...
  backup* restore* snapshot* cp* prune*   (not built yet)
`,
	"network": `usage: koto network <verb>

	  create [--subnet CIDR] NAME
  ls
  inspect NAME
  connect NETWORK VM / disconnect NETWORK VM
	  update NAME [--subnet CIDR]
	  ip ls|alloc|release
	  nat enable|disable NETWORK
	  firewall ls NETWORK
	  firewall add NETWORK 'allow|deny tcp|udp PORT [from SOURCE-CIDR]'
	  firewall rm NETWORK RULE-ID
  rm NAME
	  policy ls|create|update|rm|rule|attach|detach
	  dns*             (not built yet)
`,
	"kernel": `usage: koto kernel <verb>

  ls
  install NAME --file PATH [--version V]
  inspect NAME...
  verify NAME
  use NAME            Make it the default kernel
  remove NAME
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
	"info":    "usage: koto info [--json]\n",
	"doctor":  "usage: koto doctor\n\nChecks KVM, Firecracker, kernel, network and tools. Exit 4 on host problems.\n",
	"version": "usage: koto version [--json]\n",
	"init":    "usage: koto init\n\nWrites a starter koto.yml.\n",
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
