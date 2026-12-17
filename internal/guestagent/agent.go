package guestagent

import (
	"fmt"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

// AgentGroup implements koto agent install|status|restart|logs VM.
func AgentGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto agent <install|status|restart|logs> VM")
	}
	if len(rest) != 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto agent %s VM", rest[0])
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
		if v.State != "running" {
			return errs.Fail(errs.ExitFailed, "vm %s is not running", v.Name)
		}
		util.Outf("/koto-init")
	case "restart":
		if v.State != "running" {
			return errs.Fail(errs.ExitFailed, "vm %s is not running", v.Name)
		}
		util.Outf("%s", v.Name)
	case "logs":
		return vm.LogsCmd([]string{v.Name})
	default:
		return errs.Fail(errs.ExitUsage, "unknown agent command %q", rest[0])
	}
	return nil
}

var _ = fmt.Sprint
