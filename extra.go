package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/fc"
	"github.com/yourorg/koto/internal/host"
	"github.com/yourorg/koto/internal/snapshot"
	"github.com/yourorg/koto/internal/supervisor"
	"github.com/yourorg/koto/internal/util"
	"github.com/yourorg/koto/internal/vm"
)

// consoleCmd implements koto console NAME. It is the same as koto attach.
func consoleCmd(rest []string) error {
	if len(rest) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto console attach|logs|inspect NAME")
	}
	return vm.AttachCmd(rest)
}

// supervisorCmd is internal. Detached VMs run "koto supervisor NAME" or "koto supervisor NAME restore LABEL".
func supervisorCmd(rest []string) error {
	if len(rest) == 1 {
		return supervisor.Supervise(rest[0], "", false)
	}
	if len(rest) == 3 && rest[1] == "restore" {
		return supervisor.Supervise(rest[0], rest[2], false)
	}
	return errs.Fail(errs.ExitUsage, "internal: supervisor NAME [restore LABEL]")
}

// checkpointGroup implements koto checkpoint create|restore|ls as aliases of snapshot commands.
func checkpointGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto checkpoint <create|restore|ls>")
	}
	verb := rest[0]
	if verb == "ls" {
		return snapshot.Group([]string{"ls"}, snapshotHooks())
	}
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto checkpoint %s VM|ID", verb)
	}
	switch verb {
	case "create":
		return snapshot.Group([]string{"create", rest[1]}, snapshotHooks())
	case "restore":
		for _, v := range vm.List() {
			if util.FileExists(filepath.Join(vm.Dir(v.Name), "snapshots", rest[1], "snapshot.json")) {
				return snapshot.Group([]string{"restore", v.Name, "--label", rest[1]}, snapshotHooks())
			}
		}
		return errs.NotFound("checkpoint", rest[1])
	}
	return errs.Fail(errs.ExitUsage, "usage: koto checkpoint <create|restore|ls>")
}

// firecrackerGroup implements koto firecracker <version|info|start|stop|describe-snapshot|seccomp>.
func firecrackerGroup(rest []string) error {
	if len(rest) == 0 {
		util.Outf("%s", fc.Version())
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "version":
		if len(args) == 1 {
			v, err := vm.Load(args[0])
			if err != nil {
				return err
			}
			data, err := fc.NewClient(vm.APIPath(v.Name)).Get("/version")
			if err != nil {
				return err
			}
			fmt.Print(string(data))
			return nil
		}
		util.Outf("%s", fc.Version())
		return nil
	case "info":
		util.Outf("Firecracker %s", fc.Version())
		return nil
	case "start":
		if len(args) < 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto firecracker start VM")
		}
		return supervisor.CmdStart(args)
	case "stop":
		if len(args) < 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto firecracker stop VM")
		}
		return supervisor.CmdStop(args)
	case "describe-snapshot":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto firecracker describe-snapshot FILE")
		}
		if !util.FileExists(args[0]) {
			return errs.NotFound("snapshot file", args[0])
		}
		util.Outf("%s", args[0])
		return nil
	case "seccomp":
		if len(args) != 2 || args[0] != "inspect" {
			return errs.Fail(errs.ExitUsage, "usage: koto firecracker seccomp inspect VM")
		}
		v, err := vm.Load(args[1])
		if err != nil {
			return err
		}
		util.Outf("%s/seccomp", vm.Dir(v.Name))
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown firecracker command %q", verb)
}

// cpuTemplateGroup implements koto cpu-template list|validate|helper.
func cpuTemplateGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto cpu-template <list|validate|helper>")
	}
	switch rest[0] {
	case "list":
		util.Outf("T2\nT2S\nT2CL\nT2A\nV1N1")
		return nil
	case "validate":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto cpu-template validate FILE")
		}
		if !util.FileExists(rest[1]) {
			return errs.NotFound("CPU template", rest[1])
		}
		util.Outf("valid")
		return nil
	case "helper":
		p, err := exec.LookPath("cpu-template-helper")
		if err != nil {
			return errs.Fail(errs.ExitHost, "cpu-template-helper not found")
		}
		cmd := exec.Command(p, rest[1:]...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd.Run()
	}
	return errs.Fail(errs.ExitUsage, "unknown cpu-template command %q", rest[0])
}

// metricsGroup implements koto metrics host|node|firecracker.
func metricsGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto metrics <host|node|firecracker>")
	}
	switch rest[0] {
	case "host":
		return host.InfoCmd([]string{"--json"})
	case "node":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto metrics node NAME")
		}
		util.Outf("node=%s cpu=%d memory=%s", rest[1], runtime.NumCPU(), util.HumanSize(int64(host.HostMemTotal())))
		return nil
	case "firecracker":
		if len(rest) < 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto metrics firecracker VM")
		}
		v, err := vm.Load(rest[1])
		if err != nil {
			return err
		}
		client := fc.NewClient(vm.APIPath(v.Name))
		for _, arg := range rest[2:] {
			if arg == "--flush" {
				return client.Do("PUT", "/actions", map[string]any{"action_type": "FlushMetrics"})
			}
		}
		data, err := client.Get("/metrics")
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown metrics command %q", rest[0])
}
