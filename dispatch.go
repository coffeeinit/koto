package main

import (
	"fmt"

	"github.com/coffeeinit/koto/internal/apply"
	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/compose"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/events"
	"github.com/coffeeinit/koto/internal/guestagent"
	"github.com/coffeeinit/koto/internal/host"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/kernel"
	"github.com/coffeeinit/koto/internal/misc"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/nodeagent"
	"github.com/coffeeinit/koto/internal/osbase"
	"github.com/coffeeinit/koto/internal/profile"
	"github.com/coffeeinit/koto/internal/security"
	"github.com/coffeeinit/koto/internal/snapshot"
	"github.com/coffeeinit/koto/internal/state"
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
	case "vm", "metrics", "snapshot", "checkpoint", "firecracker", "network",
		"volume", "image", "registry", "compose", "jailer", "system", "build",
		"kernel", "agent", "port", "cpu-template", "manifest", "node",
		"preset", "profile", "security", "os":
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
	case "node":
		return host.NodeCmd(rest)
	case "host":
		if len(rest) > 0 && rest[0] == "top" {
			return guestagent.CmdTop(rest[1:])
		}
		if len(rest) > 0 && rest[0] == "capacity" {
			return host.CapacityCmd(rest[1:])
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
		return guestagent.CmdExec(rest)
	case "cp":
		return guestagent.CmdCP(rest)
	case "stats":
		return guestagent.CmdStats(rest)
	case "top":
		return guestagent.CmdTop(rest)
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
		// Node agent verbs dial Central outbound. Guest agent verbs
		// keep their VM argument form: agent status VM.
		if len(rest) > 0 {
			switch rest[0] {
			case "join", "run", "leave":
				return nodeagent.Group(rest, agentExecutor)
			case "status":
				if len(rest) == 1 {
					return nodeagent.Group(rest, agentExecutor)
				}
			}
		}
		return guestagent.AgentGroup(rest)
	case "events":
		return events.CommandAt(state.StatePath("events.log"), rest)
	case "supervisor":
		return supervisorCmd(rest)
	case "__firewall-dns":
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
	case "push":
		return image.PushCmd(rest)
	case "pull":
		return image.PullCmd(rest)
	case "convert":
		return image.ConvertCmd(rest)
	case "manifest":
		return image.ManifestCmd(rest)
	case "search":
		return image.RegistryGroup(append([]string{"search"}, rest...))
	case "history":
		return image.ImageGroup(append([]string{"history"}, rest...), imageDeps())
	case "commit":
		return vm.VMGroup(append([]string{"commit"}, rest...), c)
	case "export":
		return image.ImageGroup(append([]string{"export"}, rest...), imageDeps())
	case "import":
		return image.LoadCmd(rest)
	case "registry":
		return image.RegistryGroup(rest)
	case "login":
		return misc.LoginCmd(rest)
	case "logout":
		return misc.LogoutCmd(rest)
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
		return apply.ApplyCmd(rest, c)
	case "delete":
		return apply.DeleteCmd(rest, c)
	case "get":
		return apply.GetCmd(rest, c)
	case "preset":
		return profile.PresetGroup(rest)
	case "profile":
		return profile.Group(rest)
	case "compose":
		return compose.Group(rest, c)
	case "up", "down":
		return compose.Group(append([]string{cmd}, rest...), c)
	case "diff":
		return apply.DiffCmd(rest, c)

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
	case "debug":
		return debugCmd(rest)
	}
	return errs.Fail(errs.ExitUsage, "unknown command %q. Run koto help.", cmd)
}

// debugCmd implements koto debug NAME [COMMAND...]: toolbox shell in a
// running VM via the guest agent, without changing its image.
func debugCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["debug"])
	}
	argv := rest[1:]
	if len(argv) == 0 {
		argv = []string{"sh", "-c", "command -v bash >/dev/null && exec bash || exec sh"}
	}
	return guestagent.CmdExec(append([]string{rest[0]}, argv...))
}
