// Package misc holds the small top-level commands: init, completion,
// and the commands that are specified but not built yet.
package misc

import (
	"fmt"
	"github.com/coffeeinit/koto/internal/cli"
	"os"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/util"
)

// InitCmd implements koto init [--simple|--full|--compose]. It writes
// the starter pair: firecracker-build.yml (image build only) +
// firecracker.yml (run VM only). --compose writes only the run file.
func InitCmd(rest []string) error {
	mode := "default"
	for _, arg := range rest {
		switch arg {
		case "-h", "--help":
			return errs.Fail(errs.ExitUsage, cli.UsageInit)
		case "--simple":
			mode = "simple"
		case "--full":
			mode = "full"
		case "--compose":
			mode = "compose"
		default:
			return errs.Fail(errs.ExitUsage, cli.UsageInit)
		}
	}
	for _, path := range []string{image.CanonicalBuildConfigName, image.CanonicalConfigName} {
		if util.FileExists(path) {
			return errs.Fail(errs.ExitFailed, "%s already exists", path)
		}
	}
	if util.FileExists("koto.yml") {
		return errs.Fail(errs.ExitFailed, "koto.yml already exists (legacy name; split it into firecracker-build.yml + firecracker.yml)")
	}
	var buildData, runData []byte
	switch mode {
	case "compose":
		runData = []byte("services:\n  app:\n    image: alpine:latest\n    command: [\"/bin/sh\"]\n")
	case "full":
		buildData = []byte(`# Image build only: koto build -f firecracker-build.yml .
# networking.firewall here is the baseline baked into the image.
koto: 1
name: my-sandbox
images:
  app:
    from: alpine:3.20
    format: squashfs
    packages: [ca-certificates, curl, tini]
    symlinks:
      /init: /sbin/tini
    cmd: ["/bin/sh"]
    networking:
      firewall:
        mode: allowlist
        allow_out:
          - "1.1.1.1/32:443"
        allow_in: []
`)
		runData = []byte(`# Run VM only: koto apply -f firecracker.yml (build the image first).
# networking.firewall here is the host-operator mutable allowlist.
koto: 1
name: my-sandbox

defaults:
  cpus: 1
  memory: 256MiB
  cpu_template: None  # templates are host-CPU dependent
  # Jailer defaults on for new VMs when usable; true requires it, false opts out.
  jailer: true
  seccomp: advanced
  isolate_localhost: true
  networking:
    firewall:
      mode: allowlist
      allow_out:
        - "1.1.1.1/32:443"
      allow_in: []
  tmpfs:
    - /tmp:size=64M,mode=1777

networks:
  sandbox-net:
    driver: nat
    subnet: 172.20.0.0/24
    gateway: 172.20.0.1
    isolate_localhost: true
    networking:
      firewall:
        mode: allowlist
        allow_out:
          - "1.1.1.1/32:443"
        allow_in: []

volumes:
  workspace:
    size: 1G
    format: ext4

services:
  app:
    image: app:latest
    networks: [sandbox-net]
    volumes:
      - workspace:/workspace
`)
	default: // simple/default pair
		buildData = []byte(`# Image build only: koto build -f firecracker-build.yml -t my-sandbox:latest .
# networking.firewall here is the baseline baked into the image:
# deny = no inbound/outbound at all (not even DNS/apt/pip).
# To allow exactly what the VM may reach instead:
#   networking:
#     firewall:
#       mode: allowlist
#       allow_out: ["pypi.org:443"]
#       allow_in: []
name: my-sandbox
tag: latest
from: alpine:3.20
format: squashfs
packages: [ca-certificates, curl, tini]
symlinks:
  /init: /sbin/tini
workdir: /workspace
cmd: ["/bin/sh"]
networking:
  firewall:
    mode: deny
`)
		runData = []byte(`# Run VM only: koto run -f firecracker.yml
# (build first: koto build -f firecracker-build.yml -t my-sandbox:latest .)
# networking.firewall here is the host-operator mutable allowlist;
# the baked baseline from the build file still applies.
name: my-sandbox
image: my-sandbox:latest
cpus: 1
memory: 256MiB
cpu_template: None
tmpfs:
  - /tmp:size=64M,mode=1777
# Jailer is on by default for new VMs when a usable binary is present;
# true requires it (fail if unavailable), false opts out.
jailer: true
seccomp: advanced
isolate_localhost: true
networking:
  firewall:
    mode: deny
`)
	}
	if buildData != nil {
		if err := os.WriteFile(image.CanonicalBuildConfigName, buildData, 0o600); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", image.CanonicalBuildConfigName)
	}
	if err := os.WriteFile(image.CanonicalConfigName, runData, 0o600); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	util.Outf("%s", image.CanonicalConfigName)
	return nil
}

// CompletionCmd implements koto completion bash|zsh|fish.
func CompletionCmd(rest []string) error {
	shell := "bash"
	if len(rest) == 1 {
		shell = rest[0]
	} else if len(rest) > 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageCompletion)
	}
	const cmds = "install uninstall upgrade preset profile metrics debug run create ps start stop restart pause unpause kill wait rm rename logs attach console exec cp stats top inspect update build convert images image tag rmi kernel os volume network port snapshot checkpoint jailer security cpu-template apply diff delete get compose up down system init doctor info version events completion"
	switch shell {
	case "bash":
		fmt.Printf(`# koto v1.0.0-beta bash completion
_koto_completions() {
  local cur prev
  cur="${COMP_WORDS[COMP_CWORD]}"
  prev="${COMP_WORDS[COMP_CWORD-1]}"
  if [[ ${COMP_CWORD} -eq 1 ]]; then
    COMPREPLY=( $(compgen -W "%s" -- "${cur}") )
    return 0
  fi
  case "${COMP_WORDS[1]}" in
    image) COMPREPLY=( $(compgen -W "build ls inspect verify convert prune history diff export import save load mount unmount tag rm pull push" -- "${cur}") ) ;;
    volume) COMPREPLY=( $(compgen -W "create ls inspect attach detach resize clone check format backup restore snapshot rm" -- "${cur}") ) ;;
    network) COMPREPLY=( $(compgen -W "create ls inspect connect disconnect update policy dns route prune rm ip nat firewall" -- "${cur}") ) ;;
    jailer) COMPREPLY=( $(compgen -W "status verify config cgroups limits netns inspect logs cleanup start stop" -- "${cur}") ) ;;
    security) COMPREPLY=( $(compgen -W "check profile" -- "${cur}") ) ;;
    cpu-template) COMPREPLY=( $(compgen -W "list show init validate helper" -- "${cur}") ) ;;
    snapshot) COMPREPLY=( $(compgen -W "create ls inspect restore export import prune rm" -- "${cur}") ) ;;
    kernel) COMPREPLY=( $(compgen -W "ls install inspect verify use remove" -- "${cur}") ) ;;
    build) COMPREPLY=( $(compgen -W "-f --file -t --tag --fs --format --strip --label --no-cache" -- "${cur}") ) ;;
    convert) COMPREPLY=( $(compgen -W "-f --file -t --tag --fs --format --size --comp --source-format --kernel --strip --label" -- "${cur}") ) ;;
    run|create) COMPREPLY=( $(compgen -W "-d --name -f --file --pull --cpus --memory --cpu-template --cpu-config -p -v --tmpfs --network --dns --egress --egress-allow --egress-deny --inbound-allow --allow-localhost --jailer --no-jailer --seccomp --seccomp-filter -e -w -u --rm" -- "${cur}") ) ;;
  esac
}
complete -F _koto_completions koto
`, cmds)
	case "zsh":
		fmt.Printf(`#compdef koto
# koto v1.0.0-beta zsh completion
_koto() {
  local -a subcmds
  subcmds=(%s)
  if (( CURRENT == 2 )); then
    _describe 'command' subcmds
  else
    _files
  fi
}
compdef _koto koto
`, cmds)
	case "fish":
		fmt.Printf("# koto v1.0.0-beta fish completion\ncomplete -c koto -f\n")
		for _, c := range []string{"run", "create", "ps", "start", "stop", "restart", "kill", "rm", "exec", "cp", "logs", "inspect", "build", "convert", "images", "image", "volume", "network", "snapshot", "jailer", "security", "cpu-template", "kernel", "apply", "diff", "delete", "get", "compose", "init", "doctor", "version", "system"} {
			fmt.Printf("complete -c koto -n '__fish_use_subcommand' -a '%s'\n", c)
		}
	default:
		return errs.Fail(errs.ExitUsage, cli.UsageCompletion)
	}
	return nil
}
