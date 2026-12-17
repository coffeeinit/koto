// Package misc holds the small top-level commands: init, completion, login, logout,
// and the commands that are specified but not built yet.
package misc

import (
	"fmt"
	"os"

	"github.com/coffeeinit/koto/internal/config"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// InitCmd implements koto init [--simple|--full|--compose]. It writes a starter koto.yml.
func InitCmd(rest []string) error {
	mode := "default"
	for _, arg := range rest {
		switch arg {
		case "-h", "--help":
			return errs.Fail(errs.ExitUsage, "usage: koto init [--simple|--full|--compose]")
		case "--simple":
			mode = "simple"
		case "--full":
			mode = "full"
		case "--compose":
			mode = "compose"
		default:
			return errs.Fail(errs.ExitUsage, "usage: koto init [--simple|--full|--compose]")
		}
	}
	path := "koto.yml"
	if util.FileExists(path) {
		return errs.Fail(errs.ExitFailed, "%s already exists", path)
	}
	var data []byte
	switch mode {
	case "simple":
		data = []byte(`name: my-sandbox
tag: latest
from: alpine:3.20
format: squashfs
packages: [ca-certificates, curl]
symlinks:
  /init: /sbin/tini
workdir: /workspace
cmd: ["/bin/sh"]

# Optional microVM settings (used automatically by koto run -f koto.yml)
cpus: 1
memory: 256MiB
cpu_template: None
tmpfs:
  - /tmp:size=64M,mode=1777
jailer: true
seccomp: advanced
isolate_localhost: true
egress: nat
`)
	case "full":
		data = []byte(`koto: 1
name: my-sandbox

defaults:
  cpus: 1
  memory: 256MiB
  cpu_template: C3
  jailer: true
  seccomp: advanced
  isolate_localhost: true
  egress: nat
  tmpfs:
    - /tmp:size=64M,mode=1777

networks:
  sandbox-net:
    driver: nat
    subnet: 172.20.0.0/24
    gateway: 172.20.0.1
    isolate_localhost: true
    outbound: restricted
    outbound_allow:
      - "1.1.1.1/32:443"
    inbound: deny

volumes:
  workspace:
    size: 1G
    format: ext4

images:
  app:
    from: alpine:3.20
    format: squashfs
    packages: [ca-certificates, curl, tini]
    symlinks:
      /init: /sbin/tini
    cmd: ["/bin/sh"]

services:
  app:
    image: app:latest
    networks: [sandbox-net]
    volumes:
      - workspace:/workspace
`)
	case "compose":
		data = []byte("services:\n  app:\n    image: alpine:latest\n    command: [\"/bin/sh\"]\n")
	default:
		data = []byte(`name: my-sandbox
tag: latest
from: alpine:3.20
format: squashfs
packages: [ca-certificates, tini]
symlinks:
  /init: /sbin/tini
cmd: ["/bin/sh"]

cpus: 1
memory: 256MiB
cpu_template: None
tmpfs:
  - /tmp:size=64M,mode=1777
isolate_localhost: true
`)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	util.Outf("%s", path)
	return nil
}

// CompletionCmd implements koto completion bash|zsh|fish.
func CompletionCmd(rest []string) error {
	shell := "bash"
	if len(rest) == 1 {
		shell = rest[0]
	} else if len(rest) > 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto completion bash|zsh|fish")
	}
	const cmds = "run create ps start stop restart pause unpause kill wait rm rename logs attach console exec cp stats top inspect update build convert images image tag rmi push pull registry kernel os volume network port snapshot checkpoint jailer security cpu-template apply diff delete get compose up down system init doctor info version events completion"
	switch shell {
	case "bash":
		fmt.Printf(`# koto v1.0.0 bash completion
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
    cpu-template) COMPREPLY=( $(compgen -W "list show init validate" -- "${cur}") ) ;;
    snapshot) COMPREPLY=( $(compgen -W "create ls inspect restore export import prune rm" -- "${cur}") ) ;;
    registry) COMPREPLY=( $(compgen -W "ls add inspect login logout rm search" -- "${cur}") ) ;;
    kernel) COMPREPLY=( $(compgen -W "ls install inspect verify use remove" -- "${cur}") ) ;;
    build) COMPREPLY=( $(compgen -W "-f --file -t --tag --fs --format --strip --label --no-cache" -- "${cur}") ) ;;
    convert) COMPREPLY=( $(compgen -W "-f --file -t --tag --fs --format --size --comp --source-format --kernel --strip --label" -- "${cur}") ) ;;
    run|create) COMPREPLY=( $(compgen -W "-d --name -f --file --pull --cpus --memory --cpu-template --cpu-config -p -v --tmpfs --network --dns --egress --egress-allow --egress-deny --inbound-allow --allow-localhost --jailer --seccomp --seccomp-filter -e -w -u --rm" -- "${cur}") ) ;;
  esac
}
complete -F _koto_completions koto
`, cmds)
	case "zsh":
		fmt.Printf(`#compdef koto
# koto v1.0.0 zsh completion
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
		fmt.Printf("# koto v1.0.0 fish completion\ncomplete -c koto -f\n")
		for _, c := range []string{"run", "create", "ps", "start", "stop", "restart", "kill", "rm", "exec", "cp", "logs", "inspect", "build", "convert", "pull", "push", "images", "image", "volume", "network", "snapshot", "jailer", "security", "cpu-template", "registry", "kernel", "apply", "diff", "delete", "get", "compose", "init", "doctor", "version", "system"} {
			fmt.Printf("complete -c koto -n '__fish_use_subcommand' -a '%s'\n", c)
		}
	default:
		return errs.Fail(errs.ExitUsage, "usage: koto completion bash|zsh|fish")
	}
	return nil
}

// NotBuiltCmd is for commands that are specified but not built (install, uninstall, upgrade, debug).
func NotBuiltCmd(name string) error {
	switch name {
	case "install", "uninstall", "upgrade":
		return errs.NotBuilt("koto "+name, "Host setup is manual for now: koto doctor lists what is missing.")
	case "debug":
		return errs.NotBuilt("koto debug", "Toolbox shell without changing the image. koto exec works today.")
	}
	return errs.Fail(errs.ExitUsage, "unknown command %q. Run koto help.", name)
}

// LoginCmd implements koto login [REGISTRY]. With no name it uses the configured registry.
func LoginCmd(rest []string) error {
	registry := ""
	switch len(rest) {
	case 0:
		registry = config.LoadHostConfig().Registry
	case 1:
		registry = rest[0]
	default:
		return errs.Fail(errs.ExitUsage, "usage: koto login [REGISTRY]")
	}
	if registry == "" {
		return errs.Fail(errs.ExitUsage, "configure a registry with koto registry add, or run koto login REGISTRY")
	}
	return image.RegistryGroup([]string{"login", registry})
}

// LogoutCmd implements koto logout [REGISTRY]. With no name it clears every saved token.
func LogoutCmd(rest []string) error {
	tokens := state.LoadTokens()
	if len(rest) == 0 {
		if len(tokens) == 0 {
			util.Outf("no registry tokens")
			return nil
		}
		for registry := range tokens {
			delete(tokens, registry)
		}
		if err := state.SaveTokens(tokens); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("logged out")
		return nil
	}
	delete(tokens, rest[0])
	if err := state.SaveTokens(tokens); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	util.Outf("%s", rest[0])
	return nil
}
