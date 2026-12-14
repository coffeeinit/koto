package vm

import (
	"fmt"
	"strconv"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/image"
	"github.com/yourorg/koto/internal/kernel"
	"github.com/yourorg/koto/internal/network"
	"github.com/yourorg/koto/internal/profile"
	"github.com/yourorg/koto/internal/util"
)

// VMGroup implements koto vm <verb>. It routes each verb to its function.
func VMGroup(rest []string, c Cmds) error {
	if len(rest) == 0 {
		fmt.Print(cli.UsageByCmd["vm"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls", "list":
		return PSCmd(args)
	case "create":
		if len(args) == 1 {
			return createEmpty(args[0])
		}
		return RunCmd(args, false, c)
	case "run":
		return RunCmd(args, true, c)
	case "up", "start":
		return c.Start(args)
	case "stop":
		return c.Stop(args)
	case "restart":
		return c.Restart(args)
	case "pause":
		return c.Pause(args)
	case "unpause":
		return c.Unpause(args)
	case "kill":
		return c.Kill(args)
	case "rm":
		return RmCmd(args, c)
	case "rename":
		return RenameCmd(args)
	case "inspect", "instance-info":
		return InspectCmd(args)
	case "logs":
		return LogsCmd(args)
	case "exec":
		return c.Exec(args)
	case "cp":
		return c.CP(args)
	case "stats":
		return c.Stats(args)
	case "metrics":
		if len(args) > 0 && args[len(args)-1] == "export" {
			return MetricsCmd(args[:len(args)-1], true)
		}
		return MetricsCmd(args, false)
	case "metrics-export":
		return MetricsCmd(args, true)
	case "top":
		return c.Top(args)
	case "events":
		return c.Events(args)
	case "wait":
		return c.Wait(args)
	case "diff":
		return DiffCmd(args)
	case "attach", "console":
		return AttachCmd(args)
	case "debug":
		if len(args) == 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm debug NAME")
		}
		return c.Exec(append([]string{args[0], "/bin/sh"}, args[1:]...))
	case "commit":
		return CommitCmd(args)
	case "resize", "update":
		return ResizeCmd(args)
	case "health", "wait-healthy":
		return c.Health(append([]string{verb}, args...))
	case "ip", "ports":
		return IPPortsCmd(verb, args)
	case "env":
		return EnvCmd(args)
	case "label", "unlabel", "annotate":
		return MetadataCmd(verb, args)
	case "protect", "unprotect", "lock", "unlock":
		return LockCmd(verb, args)
	case "restart-policy":
		return RestartPolicyCmd(args)
	case "health-check":
		return HealthCheckCmd(args)
	case "reboot", "shutdown", "halt":
		return PowerCmd(verb, args, c)
	case "kernel":
		return KernelCmd(args)
	case "boot-args":
		return BootArgsCmd(args)
	case "boot-source":
		return BootSourceCmd(args)
	case "rootfs":
		return RootfsCmd(args)
	case "snapshot":
		return c.Snapshot(args)
	case "preset":
		return PresetCmd(args)
	case "disk":
		return DiskCmd(args)
	case "device":
		return DeviceCmd(args)
	case "network":
		return NetworkRouteCmd(args)
	case "volume":
		return VolumeRouteCmd(args)
	case "drive":
		return DriveCmd(args)
	case "network-interface":
		return NetworkInterfaceCmd(args)
	case "vsock":
		return VsockCmd(args, c)
	case "mmds":
		return MMDSCmd(args)
	case "balloon":
		return BalloonCmd(args)
	case "entropy":
		return EntropyCmd(args)
	case "serial":
		return SerialCmd(args)
	case "hotplug-memory":
		return HotplugCmd(args)
	case "logger":
		return LoggerCmd(args)
	case "cpu-config":
		return CPUConfigCmd(args)
	case "machine-config":
		return MachineConfigCmd(args)
	case "config":
		return ConfigCmd(args)
	case "api":
		return APICmd(args)
	case "action":
		return ActionCmd(args)
	case "jailer":
		return c.Jailer(args)
	case "export":
		return ExportCmd(args)
	case "import":
		return ImportCmd(args)
	case "clone":
		return CloneCmd(args)
	case "-h", "--help", "help":
		fmt.Print(cli.UsageByCmd["vm"])
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown vm command %q. Run koto help vm.", verb)
}

// createEmpty implements koto vm create NAME. It makes a record with the default network and no image.
func createEmpty(name string) error {
	if err := util.ValidName("vm", name); err != nil {
		return err
	}
	if util.FileExists(JSONPath(name)) {
		return errs.Fail(errs.ExitFailed, "vm %q already exists", name)
	}
	n, err := network.EnsureDefault()
	if err != nil {
		return err
	}
	ip, err := network.NextFreeIP(n, usedIPs(n.Name))
	if err != nil {
		return err
	}
	v := &KotoVM{
		Name: name, Hostname: name, State: "created",
		CPUs: 1, MemoryMiB: 256, Network: n.Name, IP: ip,
		MAC: MacFor(name), Restart: "no", CreatedAt: util.NowStamp(),
	}
	n.Members = util.AppendUnique(n.Members, name)
	if err := network.Save(n); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	if err := ensureDir(Dir(name)); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	if err := Save(v); err != nil {
		return err
	}
	stateEvent("vm", name, "create", "")
	util.Outf("%s", name)
	return nil
}

// EnvCmd implements koto vm env ls|set|unset NAME.
func EnvCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm env <ls|set|unset> NAME")
	}
	verb, args := rest[0], rest[1:]
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm env %s NAME", verb)
	}
	v, err := Load(args[0])
	if err != nil {
		return err
	}
	switch verb {
	case "ls", "list":
		for _, e := range v.Env {
			util.Outf("%s", e)
		}
	case "set":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm env set NAME KEY=VALUE")
		}
		k, val, ok := cutEq(args[1])
		if !ok {
			return errs.Fail(errs.ExitUsage, "invalid environment %q (want KEY=VALUE)", args[1])
		}
		v.Env = append(util.RemoveEnvPrefix(v.Env, k+"="), k+"="+val)
		return saveOrFail(v)
	case "unset":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm env unset NAME KEY")
		}
		v.Env = util.RemoveEnvPrefix(v.Env, args[1]+"=")
		return saveOrFail(v)
	default:
		return errs.Fail(errs.ExitUsage, "unknown vm env command %q", verb)
	}
	return nil
}

// MetadataCmd implements koto vm label|unlabel|annotate NAME [KEY=VALUE].
func MetadataCmd(verb string, rest []string) error {
	if len(rest) < 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm %s NAME [KEY=VALUE]", verb)
	}
	v, err := Load(rest[0])
	if err != nil {
		return err
	}
	if verb == "unlabel" {
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm unlabel NAME KEY")
		}
		delete(v.Labels, rest[1])
	} else {
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm %s NAME KEY=VALUE", verb)
		}
		k, val, ok := cutEq(rest[1])
		if !ok {
			return errs.Fail(errs.ExitUsage, "invalid metadata %q (want KEY=VALUE)", rest[1])
		}
		if verb == "annotate" {
			if v.Annotations == nil {
				v.Annotations = map[string]string{}
			}
			v.Annotations[k] = val
		} else {
			if v.Labels == nil {
				v.Labels = map[string]string{}
			}
			v.Labels[k] = val
		}
	}
	if err := saveOrFail(v); err != nil {
		return err
	}
	util.Outf("%s", v.Name)
	return nil
}

// LockCmd implements koto vm protect|unprotect|lock|unlock NAME.
func LockCmd(verb string, rest []string) error {
	if len(rest) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm %s NAME", verb)
	}
	v, err := Load(rest[0])
	if err != nil {
		return err
	}
	switch verb {
	case "protect":
		v.Protected = true
	case "unprotect":
		v.Protected = false
	case "lock":
		v.Locked = true
	case "unlock":
		v.Locked = false
	}
	if err := saveOrFail(v); err != nil {
		return err
	}
	util.Outf("%s", v.Name)
	return nil
}

// RestartPolicyCmd implements koto vm restart-policy set NAME POLICY.
func RestartPolicyCmd(rest []string) error {
	if len(rest) != 3 || rest[0] != "set" {
		return errs.Fail(errs.ExitUsage, "usage: koto vm restart-policy set NAME POLICY")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	if rest[2] != "no" && rest[2] != "on-failure" && rest[2] != "always" {
		return errs.Fail(errs.ExitUsage, "invalid restart policy %q", rest[2])
	}
	v.Restart = rest[2]
	if err := saveOrFail(v); err != nil {
		return err
	}
	util.Outf("%s", v.Name)
	return nil
}

// HealthCheckCmd implements koto vm health-check set NAME COMMAND.
func HealthCheckCmd(rest []string) error {
	if len(rest) != 3 || rest[0] != "set" {
		return errs.Fail(errs.ExitUsage, "usage: koto vm health-check set NAME COMMAND")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	v.HealthCheck = rest[2]
	if err := saveOrFail(v); err != nil {
		return err
	}
	util.Outf("%s", v.Name)
	return nil
}

// PowerCmd implements koto vm shutdown|halt|reboot NAME.
// shutdown stops the VM, halt kills it, and reboot restarts it.
func PowerCmd(verb string, rest []string, c Cmds) error {
	if len(rest) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm %s NAME", verb)
	}
	switch verb {
	case "shutdown":
		return c.Stop(rest)
	case "halt":
		return c.Kill(rest)
	default:
		return c.Restart(rest)
	}
}

// RootfsCmd implements koto vm rootfs set|inspect NAME [IMAGE].
func RootfsCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm rootfs <set|inspect> NAME [IMAGE]")
	}
	verb := rest[0]
	if verb == "inspect" {
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm rootfs inspect NAME")
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		util.Outf("%s", v.Image)
		return nil
	}
	if verb != "set" || len(rest) != 3 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm rootfs set NAME IMAGE")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "stop vm %s before changing its rootfs", v.Name)
	}
	img, err := image.ResolveImage(rest[2])
	if err != nil {
		return err
	}
	v.Image = img.Ref().String()
	if err := saveOrFail(v); err != nil {
		return err
	}
	util.Outf("%s", v.Image)
	return nil
}

// PresetCmd implements koto vm preset apply NAME PRESET.
func PresetCmd(rest []string) error {
	if len(rest) != 3 || rest[0] != "apply" {
		return errs.Fail(errs.ExitUsage, "usage: koto vm preset apply NAME PRESET")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	p, err := profile.Load(rest[2])
	if err != nil {
		return err
	}
	v.CPUs, v.MemoryMiB, v.Preset = p.CPUs, p.MemoryMiB, p.Name
	if err := saveOrFail(v); err != nil {
		return err
	}
	util.Outf("%s", v.Name)
	return nil
}

// DiskCmd implements koto vm disk resize NAME DRIVE-ID --size SIZE.
// Only resize is built. grow-fs needs a guest operation that is not in the agent protocol.
func DiskCmd(rest []string) error {
	if len(rest) < 3 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm disk <resize|grow-fs> NAME DRIVE-ID")
	}
	verb, name, drive := rest[0], rest[1], rest[2]
	v, err := Load(name)
	if err != nil {
		return err
	}
	if verb == "grow-fs" {
		return errs.NotBuilt("koto vm disk grow-fs", "Guest-side filesystem growth requires a guest agent operation that is not in this agent protocol.")
	}
	if verb != "resize" {
		return errs.Fail(errs.ExitUsage, "usage: koto vm disk <resize|grow-fs> NAME DRIVE-ID")
	}
	var size string
	fs := cli.NewFlags()
	fs.Str("size", &size)
	args, err := fs.Parse(rest[3:], "usage: koto vm disk resize NAME DRIVE-ID --size SIZE")
	if err != nil {
		return err
	}
	if len(args) != 0 || size == "" {
		return errs.Fail(errs.ExitUsage, "usage: koto vm disk resize NAME DRIVE-ID --size SIZE")
	}
	for i, m := range v.Mounts {
		if drive == m.Volume || drive == strconv.Itoa(i+1) {
			if m.Volume == "" {
				return errs.Fail(errs.ExitFailed, "drive %s is not a managed volume", drive)
			}
			return volumeGroup([]string{"resize", m.Volume, "--size", size})
		}
	}
	return errs.NotFound("drive", drive)
}

// DeviceCmd implements koto vm device ls NAME.
func DeviceCmd(rest []string) error {
	if len(rest) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm device ls NAME")
	}
	v, err := Load(rest[0])
	if err != nil {
		return err
	}
	util.Outf("network %s", v.MAC)
	for _, m := range v.Mounts {
		util.Outf("drive %s", m.Volume)
	}
	return nil
}

// NetworkRouteCmd implements koto vm network ls|add|remove.
func NetworkRouteCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm network <ls|add|remove>")
	}
	switch rest[0] {
	case "ls", "list":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm network ls NAME")
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		if v.Network != "" {
			util.Outf("%s", v.Network)
		}
		return nil
	case "add":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm network add NAME NETWORK")
		}
		return networkGroup([]string{"connect", rest[2], rest[1]})
	case "remove":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm network remove NAME NETWORK")
		}
		return networkGroup([]string{"disconnect", rest[2], rest[1]})
	default:
		return errs.Fail(errs.ExitUsage, "usage: koto vm network <ls|add|remove>")
	}
}

// VolumeRouteCmd implements koto vm volume ls|add|remove.
func VolumeRouteCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm volume <ls|add|remove>")
	}
	switch rest[0] {
	case "ls", "list":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm volume ls NAME")
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		for _, m := range v.Mounts {
			util.Outf("%s %s", m.Volume, m.Dest)
		}
		return nil
	case "add":
		if len(rest) != 3 && len(rest) != 4 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm volume add NAME VOLUME --mount PATH")
		}
		args := append([]string{rest[2], rest[1]}, rest[3:]...)
		if len(args) == 2 {
			args = append(args, "--mount", "/"+rest[2])
		}
		return volumeGroup(append([]string{"attach"}, args...))
	case "remove":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm volume remove NAME VOLUME")
		}
		return volumeGroup([]string{"detach", rest[2], rest[1]})
	default:
		return errs.Fail(errs.ExitUsage, "usage: koto vm volume <ls|add|remove>")
	}
}

// DriveCmd implements koto vm drive ls|inspect|detach and the names that are not built.
func DriveCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm drive <ls|inspect|attach|detach|update|rate-limit|topology>")
	}
	verb := rest[0]
	switch verb {
	case "ls", "list":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive ls NAME")
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		for i, m := range v.Mounts {
			util.Outf("rootfs\t%s", v.Image)
			util.Outf("%d\t%s\t%s", i+1, m.Volume, m.Dest)
		}
		return nil
	case "attach":
		return errs.NotBuilt("koto vm drive attach", "Use koto volume attach VOLUME VM --mount /PATH; raw Firecracker drive attachment is not modeled yet.")
	case "detach", "inspect":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive %s VM DRIVE-ID", verb)
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		for i, m := range v.Mounts {
			if rest[2] == m.Volume || rest[2] == strconv.Itoa(i+1) {
				if verb == "inspect" {
					return cli.InspectObjects([]any{m}, "")
				}
				if m.Volume == "" {
					return errs.NotBuilt("koto vm drive detach", "This host-path drive is not a managed volume.")
				}
				return volumeGroup([]string{"detach", m.Volume, v.Name})
			}
		}
		return errs.NotFound("drive", rest[2])
	case "update", "rate-limit", "topology", "set-root", "path", "partuuid", "readonly", "cache", "io-engine", "rate-limit-rm":
		return errs.NotBuilt("koto vm drive "+verb, "This Firecracker drive operation is not modeled yet.")
	default:
		return errs.Fail(errs.ExitUsage, "unknown vm drive command %q", verb)
	}
}

// IPPortsCmd implements koto vm ip NAME and koto vm ports NAME.
func IPPortsCmd(verb string, rest []string) error {
	if len(rest) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm %s NAME", verb)
	}
	v, err := Load(rest[0])
	if err != nil {
		return err
	}
	if verb == "ip" {
		util.Outf("%s", v.IP)
		return nil
	}
	for _, p := range v.Ports {
		util.Outf("%s", p.String())
	}
	return nil
}

// KernelCmd implements koto vm kernel set NAME KERNEL and koto vm kernel inspect NAME.
func KernelCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm kernel <set|inspect> NAME [KERNEL]")
	}
	verb, name := rest[0], rest[1]
	v, err := Load(name)
	if err != nil {
		return err
	}
	if verb == "inspect" {
		util.Outf("%s", v.Kernel)
		return nil
	}
	if verb == "set" && len(rest) == 3 {
		if k, err := kernel.Load(rest[2]); err == nil {
			v.Kernel = k.Path
		} else if util.FileExists(rest[2]) {
			v.Kernel = rest[2]
		} else {
			return err
		}
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s", v.Kernel)
		return nil
	}
	return errs.Fail(errs.ExitUsage, "usage: koto vm kernel set NAME KERNEL")
}

// BootArgsCmd implements koto vm boot-args set NAME ARGS.
func BootArgsCmd(rest []string) error {
	if len(rest) != 3 || rest[0] != "set" {
		return errs.Fail(errs.ExitUsage, "usage: koto vm boot-args set NAME ARGS")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	v.BootArgs = rest[2]
	if err := saveOrFail(v); err != nil {
		return err
	}
	util.Outf("%s", v.Name)
	return nil
}

// saveOrFail saves a record and wraps the error as a failed exit.
func saveOrFail(v *KotoVM) error {
	if err := Save(v); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	return nil
}
