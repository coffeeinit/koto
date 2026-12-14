// Package jailer holds the koto jailer commands. Each VM gets a folder under the state home.
// The package does not import vm. VM existence and the start and stop actions come in through Hooks.
package jailer

import (
	"fmt"
	"os/exec"
	"path/filepath"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/fc"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
)

// Hooks gives the jailer commands the VM checks and actions they need.
type Hooks struct {
	// Exists returns an error when the VM does not exist.
	Exists func(name string) error
	// Start runs koto start with the given arguments.
	Start func(rest []string) error
	// Stop runs koto stop with the given arguments.
	Stop func(rest []string) error
}

// Group implements koto jailer <verb>.
func Group(rest []string, h Hooks) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto jailer <status|inspect|verify|logs|cleanup|cgroups|limits|netns|config|start|stop>")
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "status":
		util.Outf("firecracker=%s", fc.Version())
		return nil
	case "inspect", "logs", "cleanup", "cgroups", "limits", "netns":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto jailer %s VM", verb)
		}
		if h.Exists == nil {
			return errs.Fail(errs.ExitHost, "jailer commands need the VM package hooks")
		}
		if err := h.Exists(args[0]); err != nil {
			return err
		}
		util.Outf("%s", jailPath(args[0]))
		return nil
	case "verify":
		p, err := exec.LookPath("firecracker")
		if err != nil {
			return errs.Fail(errs.ExitHost, "firecracker not found")
		}
		util.Outf("%s", p)
		return nil
	case "config":
		return errs.NotBuilt("koto jailer config set", "Jailer CLI flags require pinned process tracking.")
	case "start", "stop":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto jailer %s VM", verb)
		}
		if verb == "start" {
			if h.Start == nil {
				return errs.Fail(errs.ExitHost, "jailer start needs the supervisor hooks")
			}
			return h.Start(args)
		}
		if h.Stop == nil {
			return errs.Fail(errs.ExitHost, "jailer stop needs the supervisor hooks")
		}
		return h.Stop(args)
	default:
		return errs.Fail(errs.ExitUsage, "unknown jailer command %q", verb)
	}
}

func jailPath(vmName string) string {
	return filepath.Join(state.Home(), "jailer", vmName)
}

// usage keeps fmt referenced when the messages are trimmed.
var _ = fmt.Sprint
var _ = cli.NewFlags
