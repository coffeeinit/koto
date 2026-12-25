package main

// surface.go: console + metrics only. Compose/apply/checkpoint/
// events/diff/get/delete were cut (simpler surface): dispatch
// clear-errors them with the core alternative (build + run -f,
// snapshot, logs/inspect). One firecracker.yml, one VM; exec/cp/
// agent/port clear-error (bare VM, ssh root@<vm-ip> yourself),
// stats/top/debug host-side.

import (
	"fmt"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/host"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

func consoleCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageConsole)
	}
	if len(rest) == 1 {
		switch rest[0] {
		case "attach", "detach", "logs", "inspect":
			return errs.Fail(errs.ExitUsage, cli.UsageConsole)
		}
		return vm.AttachCmd(rest)
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "attach":
		return vm.AttachCmd(args)
	case "logs":
		return vm.LogsCmd(args)
	case "inspect":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageConsoleInspect)
		}
		v, err := vm.Load(args[0])
		if err != nil {
			return err
		}
		util.Outf("vm=%s state=%s console=%s api=%s vsock=%s", v.Name, v.State, vm.ConsolePath(v.Name), vm.APIPath(v.Name), vm.VsockPathOf(v))
		return nil
	case "detach":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageConsoleDetach)
		}
		if _, err := vm.Load(args[0]); err != nil {
			return err
		}
		util.Outf("detached %s (press Ctrl-] in active console)", args[0])
		return nil
	default:
		return vm.AttachCmd(rest)
	}
}

func metricsGroup(rest []string) error {
	if len(rest) == 0 {
		return host.MetricsHostCmd(nil)
	}
	switch rest[0] {
	case "prometheus", "node":
		return removedCmd("metrics "+rest[0], "use koto metrics host|firecracker VM, koto stats, or koto system info")
	case "host":
		return host.MetricsHostCmd(rest[1:])
	case "firecracker":
		var name string
		flush, asJSON, raw := false, false, false
		for _, arg := range rest[1:] {
			switch arg {
			case "--flush":
				flush = true
			case "--json":
				asJSON = true
			case "--raw":
				raw = true
			default:
				if name != "" || strings.HasPrefix(arg, "-") {
					return errs.Fail(errs.ExitUsage, cli.UsageMetricsFirecracker)
				}
				name = arg
			}
		}
		if name == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageMetricsFirecracker)
		}
		line, err := vm.FirecrackerMetrics(name, flush)
		if err != nil {
			return err
		}
		if raw {
			util.Outf("%s", line)
			return nil
		}
		if asJSON {
			out, err := vm.MetricsJSON(line)
			if err != nil {
				return err
			}
			fmt.Println(out)
			return nil
		}
		util.Outf("%s", line)
		return nil
	default:
		// koto metrics VM = per-VM metrics.
		return vm.MetricsCmd(rest, false)
	}
}
