// Package misc holds the small top-level commands: init, completion, login, logout,
// and the commands that are specified but not built yet.
package misc

import (
	"fmt"
	"os"

	"github.com/yourorg/koto/internal/config"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/image"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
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
	}
	if shell != "bash" && shell != "zsh" && shell != "fish" {
		return errs.Fail(errs.ExitUsage, "usage: koto completion bash|zsh|fish")
	}
	fmt.Printf("# koto %s completion\ncomplete -c koto\n", shell)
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
