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

// InitCmd implements koto init. It writes a starter koto.yml.
func InitCmd(rest []string) error {
	for _, arg := range rest {
		if arg == "-h" || arg == "--help" {
			return errs.Fail(errs.ExitUsage, "usage: koto init [--from Dockerfile|compose|IMAGE]")
		}
	}
	if len(rest) != 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto init")
	}
	path := "koto.yml"
	if util.FileExists(path) {
		return errs.Fail(errs.ExitFailed, "%s already exists", path)
	}
	data := []byte("services:\n  app:\n    image: alpine:latest\n    command: [\"/bin/sh\"]\n")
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
