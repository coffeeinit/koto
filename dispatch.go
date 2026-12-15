package main

import (
	"fmt"

	"github.com/yourorg/koto/internal/apply"
	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/compose"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/events"
	"github.com/yourorg/koto/internal/guestagent"
	"github.com/yourorg/koto/internal/host"
	"github.com/yourorg/koto/internal/image"
	"github.com/yourorg/koto/internal/jailer"
	"github.com/yourorg/koto/internal/kernel"
	"github.com/yourorg/koto/internal/misc"
	"github.com/yourorg/koto/internal/network"
	"github.com/yourorg/koto/internal/osbase"
	"github.com/yourorg/koto/internal/profile"
	"github.com/yourorg/koto/internal/security"
	"github.com/yourorg/koto/internal/snapshot"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/supervisor"
	"github.com/yourorg/koto/internal/system"
	"github.com/yourorg/koto/internal/vm"
	"github.com/yourorg/koto/internal/volume"
)

// dispatch runs one koto command. argv excludes the program name.
func dispatch(argv []string) error {
	if len(argv) == 0 {
		fmt.Print(cli.RootHelp)
		return nil
	}
	cmd, rest := argv[0], argv[1:]
	c := vmCmds()
	switch cmd {
	// help and version
	case "help", "--help", "-h":
		return cli.CmdHelp(rest)
	case "version", "--version":
		return host.VersionCmd(rest)
	case "info":
		return host.InfoCmd(rest)
	case "doctor":
		return host.DoctorCmd(rest)
	case "host":
		if len(rest) > 0 && rest[0] == "top" {
			return guestagent.CmdTop(rest[1:])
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
		return guestagent.AgentGroup(rest)
	case "events":
		return events.CommandAt(state.StatePath("events.log"), rest)
	case "supervisor":
		return supervisorCmd(rest)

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
		return errs.NotBuilt("koto snapshot-editor", "Requires the Firecracker snapshot-editor companion tool.")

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
	case "install", "uninstall", "upgrade", "debug":
		return misc.NotBuiltCmd(cmd)
	}
	return errs.Fail(errs.ExitUsage, "unknown command %q. Run koto help.", cmd)
}
