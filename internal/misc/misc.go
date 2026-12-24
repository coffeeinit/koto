// Package misc holds the small top-level commands: init, completion,
// install/uninstall/upgrade, snapshot-editor.
package misc

import (
	"fmt"
	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/image"
	"os"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// InitCmd writes one official firecracker.yml: build + networking.firewall
// extras, all other top keys official FullVmConfiguration.
func InitCmd(rest []string) error {
	mode := "default"
	for _, arg := range rest {
		switch arg {
		case "-h", "--help":
			return errs.Fail(errs.ExitUsage, cli.UsageInit)
		case "--simple", "--compose":
			mode = "simple"
		case "--full":
			mode = "full"
		default:
			return errs.Fail(errs.ExitUsage, cli.UsageInit)
		}
	}
	if util.FileExists(image.CanonicalConfigName) {
		return errs.Fail(errs.ExitFailed, "%s already exists", image.CanonicalConfigName)
	}
	extra := ""
	if mode == "full" {
		extra = "balloon: {amount_mib: 64, stats_polling_interval_s: 1}\nlogger: {level: Warning}\nmetrics: {emit_id: true}\n"
	}
	data := []byte(`# One file: koto build -f firecracker.yml . && koto run -f firecracker.yml
build:
  name: my-sandbox
  tag: latest
  from: alpine:3.20
  format: squashfs
  packages: [ca-certificates, curl, tini]
  symlinks:
    /init: /sbin/tini
machine-config:
  vcpu_count: 1
  mem_size_mib: 256
  smt: false
boot-source:
  kernel_image_path: /var/koto/vmlinux
  boot_args: "console=ttyS0 reboot=k panic=1 pci=off root=/dev/vda ro init=/sbin/init"
drives:
  - drive_id: rootfs
    path_on_host: my-sandbox.squashfs
    is_root_device: true
    is_read_only: true
network-interfaces:
  - iface_id: eth0
    host_dev_name: tap-my-sandbox
    guest_mac: "06:00:AC:10:00:02"
networking:
  firewall:
    mode: deny
    allow_out: []
    allow_in: []
` + extra)
	if err := os.WriteFile(image.CanonicalConfigName, data, 0o600); err != nil {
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
		fmt.Printf(`# koto bash completion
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
# koto zsh completion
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
		fmt.Printf("# koto fish completion\ncomplete -c koto -f\n")
		for _, c := range []string{"run", "create", "ps", "start", "stop", "restart", "kill", "rm", "exec", "cp", "logs", "inspect", "build", "convert", "images", "image", "volume", "network", "snapshot", "jailer", "security", "cpu-template", "kernel", "apply", "diff", "delete", "get", "compose", "init", "doctor", "version", "system"} {
			fmt.Printf("complete -c koto -n '__fish_use_subcommand' -a '%s'\n", c)
		}
	default:
		return errs.Fail(errs.ExitUsage, cli.UsageCompletion)
	}
	return nil
}
