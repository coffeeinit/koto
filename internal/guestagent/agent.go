package guestagent

import (
	"fmt"

	"github.com/coffeeinit/koto/internal/agentproto"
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
		// Agent is guest PID 1; verify it answers, then direct to VM restart.
		c, err := Dial(v)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "guest agent unavailable: %v (restart the VM: koto vm restart %s)", err, v.Name)
		}
		c.Close()
		return errs.Fail(errs.ExitFailed, "agent is guest PID 1 (/koto-init) and cannot restart in place; restart the VM: koto vm restart %s", v.Name)
	case "logs":
		return vm.LogsCmd([]string{v.Name})
	default:
		return errs.Fail(errs.ExitUsage, "unknown agent command %q", rest[0])
	}
	return nil
}

var _ = fmt.Sprint

// GrowFS asks the guest agent to grow a filesystem (device or mountpoint).
func GrowFS(v *vm.KotoVM, path string) error {
	c, err := Dial(v)
	if err != nil {
		return err
	}
	defer c.Close()
	_, err = c.Request(agentproto.Msg{Op: "grow-fs", Path: path})
	return err
}
