package main

import (
	"fmt"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/host"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/kernel"
	"github.com/coffeeinit/koto/internal/misc"
	"github.com/coffeeinit/koto/internal/network"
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
		return removedCmd("diagnose", "use koto doctor [--json]")
	case "node", "host":
		return removedCmd(cmd, "use koto system info, koto metrics host, or koto doctor")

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
		if len(rest) > 0 {
			switch rest[0] {
			case "commit", "diff", "events", "preset", "ports", "env":
				return removedCmd("vm "+rest[0], "guest files/env via ssh/scp root@<vm-ip> yourself; host state via koto inspect/stats/logs; image change = edit firecracker.yml, rebuild")
			}
		}
		return vm.VMGroup(rest, c)
	case "port":
		return vm.PortGroup(rest)
	case "port-forward":
		return vm.PortForward(rest)
	case "agent":
		return guestCmd("agent")(rest)
	case "events":
		return removedCmd("events", "use koto logs NAME, koto ps -a, or koto inspect NAME")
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
		return removedCmd("commit", "no guest-disk tar/commit; edit firecracker.yml and koto build a new image, or koto snapshot create")
	case "export":
		return image.ImageGroup(append([]string{"export"}, rest...), imageDeps())
	case "import":
		return image.LoadCmd(rest)
	case "os":
		return removedCmd("os", "use koto pull / koto import / koto image ls")
	case "kernel":
		if len(rest) == 0 {
			return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["kernel"])
		}
		if len(rest) > 0 {
			switch rest[0] {
			case "ls", "list", "inspect", "verify":
				return kernel.Group(rest)
			}
		}
		return removedCmd(strings.TrimSpace("kernel "+firstOr(rest, "")), "kernel CRUD removed; install.sh registers the shared /var/koto/vmlinux; read-only: koto kernel ls|inspect|verify")

	// storage, networks, snapshots
	case "volume":
		return volume.Group(rest, vm.VolumeHooks())
	case "network":
		if len(rest) == 0 {
			return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["network"])
		}
		if len(rest) > 0 {
			switch rest[0] {
			case "ls", "list", "inspect", "prune", "firewall", "audit":
				return network.Group(rest, vm.NetworkHooks())
			}
		}
		return removedCmd(strings.TrimSpace("network "+firstOr(rest, "")), "only koto network ls|inspect|prune|firewall; guest reachability is baked networking.firewall in firecracker.yml (edit + rebuild), default network is created on first run")
	case "snapshot":
		return snapshot.Group(rest, snapshotHooks())
	case "checkpoint":
		return removedCmd("checkpoint", "use koto snapshot create|ls|inspect|restore|rm")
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

	// Declarative/preset/compose surface cut: one firecracker.yml,
	// build it, run it. Clear error, never a silent no-op.
	case "apply", "compose", "up", "down":
		return removedCmd(cmd, "use koto build -f firecracker.yml . then koto run -d -f firecracker.yml IMAGE (one file, one VM)")
	case "delete":
		return removedCmd("delete", "use koto stop NAME and koto rm NAME")
	case "get":
		return removedCmd("get", "use koto ps -a, koto image ls, koto volume ls, koto network ls, or koto snapshot ls")
	case "preset", "profile":
		return removedCmd(cmd, "put machine/firewall settings in firecracker.yml and rebuild; no stored presets/profiles")
	case "diff":
		return removedCmd("diff", "no guest-file diff; ssh root@<vm-ip> yourself, or compare images with koto image inspect")

	// system and security
	case "system":
		if len(rest) == 0 {
			return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["system"])
		}
		if len(rest) > 0 {
			switch rest[0] {
			case "df", "prune", "info":
				return system.Group(rest)
			}
		}
		return removedCmd(strings.TrimSpace("system "+firstOr(rest, "")), "only koto system df|prune|info; per-VM start/stop/logs are koto start|stop|logs NAME")
	case "security":
		if len(rest) == 0 {
			return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["security"])
		}
		if len(rest) > 0 && rest[0] == "check" {
			return security.Group(rest, securityHooks())
		}
		return removedCmd(strings.TrimSpace("security "+firstOr(rest, "")), "only koto security check; seccomp mode is baked/flagged per VM (--seccomp), no profile CRUD")

	// small top-level commands
	case "init":
		return misc.InitCmd(rest)
	case "completion":
		return misc.CompletionCmd(rest)
	case "install", "uninstall", "upgrade":
		return removedCmd(cmd, "use ./install.sh (see docs/INSTALL.md); koto doctor checks the host")
	case "health", "wait-healthy":
		return vm.HealthCmd(append([]string{cmd}, rest...))
	case "debug":
		return vm.DebugCmd(rest)
	case "container":
		return removedCmd("container", "duplicate noun group removed; use the VM verbs directly: koto run|ps|start|stop|logs|inspect")
	case "builder":
		if len(rest) > 0 && rest[0] == "prune" {
			return dispatch(append([]string{"build", "cache", "prune"}, rest[1:]...))
		}
		return errs.Fail(errs.ExitUsage, "koto builder: only prune (build cache). Use koto build.")
	case "context", "config", "service", "stack", "swarm", "secret",
		"plugin", "trust", "node-group":
		return errs.Fail(errs.ExitUsage, "koto %s: not shipped - koto is daemonless, one machine, no swarm/orchestration. Use koto run / koto system info.", cmd)
	}
	return errs.Fail(errs.ExitUsage, "unknown command %q. Run koto help.", cmd)
}

func firstOr(rest []string, def string) string {
	if len(rest) > 0 {
		return rest[0]
	}
	return def
}
