package main

import (
	"fmt"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/host"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/kernel"
	"github.com/coffeeinit/koto/internal/misc"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/osbase"
	"github.com/coffeeinit/koto/internal/profile"
	"github.com/coffeeinit/koto/internal/security"
	"github.com/coffeeinit/koto/internal/snapshot"
	"github.com/coffeeinit/koto/internal/supervisor"
	"github.com/coffeeinit/koto/internal/system"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

// dispatch runs one koto command. argv excludes the program name.
func dispatch(argv []string) error {
	if len(argv) == 0 {
		fmt.Print(cli.RootHelp)
		return nil
	}
	cmd, rest := argv[0], argv[1:]
	// Every command/group answers --help/-h/help the Docker way: print
	// its help from the central help file and exit 0, whatever the
	// handler does (some group handlers silently swallowed "help").
	if len(rest) > 0 && (rest[0] == "--help" || rest[0] == "-h" || rest[0] == "help") {
		if u, ok := cli.UsageByCmd[cmd]; ok {
			fmt.Print(u)
			if len(u) == 0 || u[len(u)-1] != '\n' {
				fmt.Println()
			}
			return nil
		}
	}
	// Group subcommands answer --help/-h too (koto vm balloon show
	// --help), instead of treating it as a VM name. Only for noun
	// groups, so workload args (run/exec IMAGE --help) are untouched.
	switch cmd {
	case "vm", "container", "metrics", "snapshot", "checkpoint", "firecracker", "network",
		"volume", "image", "compose", "jailer", "system", "build",
		"kernel", "agent", "port", "cpu-template", "node",
		"preset", "profile", "security", "os", "console", "completion",
		"snapshot-editor", "host", "get":
		for _, a := range rest {
			if a == "--" {
				break
			}
			if a == "--help" || a == "-h" {
				if u, ok := cli.UsageByCmd[cmd]; ok {
					fmt.Print(u)
					if len(u) == 0 || u[len(u)-1] != '\n' {
						fmt.Println()
					}
					return nil
				}
			}
		}
	}
	c := vmCmds()
	switch cmd {
	// help and version
	case "help", "--help", "-h":
		return cli.CmdHelp(rest)
	case "version", "--version":
		return host.VersionCmd(rest)
	case "info", "status":
		// status is the UI-friendly alias of system status/info.
		return host.InfoCmd(rest)
	case "doctor":
		return host.DoctorCmd(rest)
	case "diagnose":
		return host.DiagnoseCmd(rest)
	case "node":
		return host.NodeCmd(rest)
	case "host":
		if len(rest) > 0 && rest[0] == "capacity" {
			return host.NodeCmd(append([]string{"detail"}, rest[1:]...))
		}
		if len(rest) > 0 && rest[0] == "top" {
			return host.MetricsHostCmd(rest[1:])
		}
		return host.InfoCmd(rest)

	// VMs
	case "run":
		return vm.RunCmd(rest, true, c)
	case "create":
		return vm.RunCmd(rest, false, c)
	case "ps":
		return vm.PSCmd(rest)
	case "start":
		return supervisor.CmdStart(rest)
	case "stop":
		return supervisor.CmdStop(rest)
	case "restart":
		return supervisor.CmdRestart(rest)
	case "kill":
		return supervisor.CmdKill(rest)
	case "pause":
		return supervisor.CmdPause(rest)
	case "unpause":
		return supervisor.CmdUnpause(rest)
	case "wait":
		return supervisor.CmdWait(rest)
	case "rm":
		return vm.RmCmd(rest, c)
	case "rename":
		return vm.RenameCmd(rest)
	case "logs":
		return vm.LogsCmd(rest)
	case "attach":
		return vm.AttachCmd(rest)
	case "console":
		return consoleCmd(rest)
	case "exec":
		return vm.RemovedSSHCmd("exec", rest)
	case "cp":
		return vm.RemovedSSHCmd("cp", rest)
	case "stats":
		return vm.StatsCmd(rest)
	case "top":
		return vm.StatsCmd(rest)
	case "inspect":
		return vm.InspectCmd(rest)
	case "update":
		return vm.ResizeCmd(rest)
	case "vm":
		return vm.VMGroup(rest, c)
	case "port":
		return vm.PortGroup(rest)
	case "port-forward":
		return vm.PortForward(rest)
	case "agent":
		return guestCmd("agent")(rest)
	case "events":
		return eventsCmd(rest)
	case "supervisor":
		return supervisorCmd(rest)
	case "__firewall-dns":
		// Internal: host-side DNS filter for networking.firewall
		// domain allowlists (spawned detached by the supervisor).
		return network.RunDNSFilter()

	// images
	case "build":
		return image.BuildGroup(rest)
	case "images":
		return image.ImagesCmd(rest)
	case "image":
		return image.ImageGroup(rest, imageDeps())
	case "tag":
		return image.TagCmd(rest)
	case "rmi":
		return image.RmiCmd(rest, imageDeps())
	case "save":
		return image.SaveCmd(rest)
	case "load":
		return image.LoadCmd(rest)
	case "pull":
		return image.PullCmd(rest)
	case "push", "search", "registry", "login", "logout", "manifest":
		return image.RegistryRemoved(cmd)
	case "convert":
		return image.ConvertCmd(rest)
	case "history":
		return image.ImageGroup(append([]string{"history"}, rest...), imageDeps())
	case "commit":
		return vm.VMGroup(append([]string{"commit"}, rest...), c)
	case "export":
		return image.ImageGroup(append([]string{"export"}, rest...), imageDeps())
	case "import":
		return image.LoadCmd(rest)
	case "os":
		return osbase.Group(rest)
	case "kernel":
		return kernel.Group(rest)

	// storage, networks, snapshots
	case "volume":
		return volume.Group(rest, vm.VolumeHooks())
	case "network":
		return network.Group(rest, vm.NetworkHooks())
	case "snapshot":
		return snapshot.Group(rest, snapshotHooks())
	case "checkpoint":
		return checkpointGroup(rest)
	case "jailer":
		return jailer.Group(rest, jailerHooks())
	case "firecracker":
		return firecrackerGroup(rest)
	case "cpu-template":
		return cpuTemplateGroup(rest)
	case "metrics":
		return metricsGroup(rest)
	case "snapshot-editor":
		return misc.SnapshotEditorCmd(rest)

	// declarative manifests, presets and compose
	case "apply":
		return applyCmd(rest, c)
	case "delete":
		return deleteCmd(rest, c)
	case "get":
		return getCmd(rest)
	case "preset":
		return profile.PresetGroup(rest)
	case "profile":
		return profile.Group(rest)
	case "compose":
		return composeCmd(rest, c)
	case "up", "down":
		return composeCmd(append([]string{cmd}, rest...), c)
	case "diff":
		return diffCmd(rest, c)

	// system and security
	case "system":
		return system.Group(rest)
	case "security":
		return security.Group(rest, securityHooks())

	// small top-level commands
	case "init":
		return misc.InitCmd(rest)
	case "completion":
		return misc.CompletionCmd(rest)
	case "install":
		return misc.InstallCmd(rest)
	case "uninstall":
		return misc.UninstallCmd(rest)
	case "upgrade":
		return misc.UpgradeCmd(rest)
	case "health", "wait-healthy":
		return vm.HealthCmd(append([]string{cmd}, rest...))
	case "debug":
		return vm.DebugCmd(rest)
	case "container":
		// Docker-v1 noun group: alias to the same VM verbs, no daemon.
		if len(rest) == 0 {
			return dispatch([]string{"ps"})
		}
		verb, args := rest[0], rest[1:]
		if verb == "ls" || verb == "list" {
			verb = "ps"
		}
		switch verb {
		case "run", "create", "ps", "start", "stop", "restart", "kill",
			"pause", "unpause", "wait", "rm", "rename", "logs", "attach",
			"exec", "cp", "stats", "top", "inspect", "update", "port",
			"diff", "export", "commit", "health", "debug", "events":
			return dispatch(append([]string{verb}, args...))
		case "prune":
			return dispatch([]string{"system", "prune"})
		}
		return errs.Fail(errs.ExitUsage, "unknown container verb %q. Run koto container --help.", verb)
	case "builder":
		if len(rest) > 0 && rest[0] == "prune" {
			return dispatch(append([]string{"build", "cache", "prune"}, rest[1:]...))
		}
		return errs.Fail(errs.ExitUsage, "koto builder: only prune (build cache). Use koto build.")
	case "context", "config", "service", "stack", "swarm", "secret",
		"plugin", "trust", "node-group":
		return errs.Fail(errs.ExitUsage, "koto %s: not shipped - koto is daemonless, one machine, no swarm/orchestration. Use koto run/compose/system.", cmd)
	}
	return errs.Fail(errs.ExitUsage, "unknown command %q. Run koto help.", cmd)
}
