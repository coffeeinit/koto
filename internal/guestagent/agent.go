package guestagent

import (
	"fmt"
	"github.com/coffeeinit/koto/internal/cli"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

// AgentGroup implements koto agent install|status|restart|logs VM.
func AgentGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageAgent4622)
	}
	if len(rest) != 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageAgent, rest[0])
	}
	switch rest[0] {
	case "status", "install", "restart", "logs":
	default:
		return errs.Fail(errs.ExitUsage, "unknown agent command %q", rest[0])
	}
	v, err := vm.Load(rest[1])
	if err != nil {
		return err
	}
	switch rest[0] {
	case "status":
		c, err := Dial(v)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "guest agent unavailable: %v", err)
		}
		c.Close()
		util.Outf("running")
	case "install":
		// The agent is /koto-init, baked into the rootfs at build time.
		// Install = verify it answers; there is nothing to copy in.
		c, err := Dial(v)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "guest agent unavailable in vm %s (rebuild the image so /koto-init is included): %v", v.Name, err)
		}
		c.Close()
		util.Outf("/koto-init (already installed and answering)")
	case "restart":
		return errs.NotBuilt("koto agent restart", "The agent is guest PID 1 (/koto-init); restart the VM instead: koto vm restart "+v.Name)
	case "logs":
		return vm.LogsCmd([]string{v.Name})
	default:
		return errs.Fail(errs.ExitUsage, "unknown agent command %q", rest[0])
	}
	return nil
}

var _ = fmt.Sprint
