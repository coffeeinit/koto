package vm

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/kernel"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/profile"
	"github.com/coffeeinit/koto/internal/util"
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
	case "inspect":
		return InspectCmd(args)
	case "instance-info":
		return InstanceInfoCmd(args)
	case "logs":
		return LogsCmd(args)
	case "exec":
		return c.Exec(args)
	case "cp":
		return c.CP(args)
	case "stats":
		return c.Stats(args)
	case "metrics":
		if len(args) > 0 && args[0] == "export" {
			return MetricsCmd(args[1:], true)
		}
		if len(args) > 0 && args[0] == "flush" {
			if len(args) != 2 {
				return errs.Fail(errs.ExitUsage, "usage: koto vm metrics flush NAME")
			}
			return ActionCmd([]string{args[1], "FlushMetrics"})
		}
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
		if len(args) >= 3 && args[0] == "restore" && !strings.HasPrefix(args[2], "-") {
			return c.Snapshot(append([]string{"restore", args[1], "--label", args[2]}, args[3:]...))
		}
		if len(args) == 3 && args[0] == "rm" {
			return c.Snapshot([]string{"rm", args[1], "--label", args[2]})
		}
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
	case "enclave":
		return EnclaveCmd(args)
	case "pmem":
		return PmemCmd(args)
	case "device-passthrough":
		return DevicePassthroughCmd(args)
	case "logger":
		return LoggerCmd(args)
	case "cpu-config":
		return CPUConfigCmd(args)
	case "machine-config":
		return MachineConfigCmd(args)
	case "config":
		if len(args) == 1 {
			return ConfigCmd([]string{"show", args[0]}) // spec §6: vm config NAME
		}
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

// DriveCmd implements koto vm drive ls|inspect|attach|detach|update|rate-limit|rate-limit-rm (Firecracker v1.19.0).
func DriveCmd(rest []string) error {
	if len(rest) > 0 && (rest[0] == "resize" || rest[0] == "grow-fs") {
		return DiskCmd(rest)
	}
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm drive <ls|inspect|attach|detach|update|rate-limit|rate-limit-rm>")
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
		util.Outf("rootfs\t%s", v.Image)
		for i, m := range v.Mounts {
			id := m.DriveID
			if id == "" {
				id = strconv.Itoa(i + 1)
			}
			util.Outf("%s\t%s\t%s", id, m.Volume, m.Dest)
		}
		return nil
	case "attach":
		if len(rest) < 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive attach VM --id ID --path FILE [--mount /PATH] [--io-engine Sync|Async] [--cache Unsafe|Writeback] [--num-queues N] [--blk-size N] [--discard] [--image-format Raw|Vmdk] [--dmb-size-mib N]")
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		var id, pathOnHost, dest, ioEngine, cacheType, imgFmt, partUUID string
		var numQueues, blkSize, dmb int
		var ro, discard bool
		fs := cli.NewFlags()
		fs.Str("id", &id)
		fs.Str("path", &pathOnHost)
		fs.Str("mount", &dest)
		fs.Str("io-engine", &ioEngine)
		fs.Str("cache", &cacheType)
		fs.Str("image-format", &imgFmt)
		fs.Str("partuuid", &partUUID)
		fs.Int("num-queues", &numQueues)
		fs.Int("blk-size", &blkSize)
		fs.Int("dmb-size-mib,dmb-size", &dmb)
		fs.Bool("ro,read-only,readonly", &ro)
		var isRoot bool
		fs.Bool("root", &isRoot)
		fs.Bool("discard", &discard)
		args, err := fs.Parse(rest[2:], "usage: koto vm drive attach VM --id ID --path FILE [flags]")
		if err != nil {
			return err
		}
		if len(args) == 2 && id == "" && pathOnHost == "" {
			id, pathOnHost = args[0], args[1] // spec §8 positional form
			args = nil
		}
		if len(args) != 0 || id == "" || pathOnHost == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive attach VM <DRIVE-ID PATH|--id ID --path FILE> [flags]")
		}
		for _, m := range v.Mounts {
			if m.DriveID == id {
				return errs.Fail(errs.ExitFailed, "drive %s already attached to vm %s", id, v.Name)
			}
		}
		v.Mounts = append(v.Mounts, VMMount{
			DriveID: id, PathOnHost: pathOnHost, Dest: dest, RO: ro, IsRoot: isRoot,
			IOEngine: ioEngine, CacheType: cacheType, NumQueues: numQueues,
			BlkSize: blkSize, Discard: discard, ImageFormat: imgFmt, DmbSizeMiB: dmb, PartUUID: partUUID,
		})
		if err := saveOrFail(v); err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return fc.NewClient(APIPath(v.Name)).PutDrive(fc.Drive{
				DriveID: id, PathOnHost: pathOnHost, IsRoot: isRoot, IsReadOnly: ro,
				PartUUID: partUUID, IOEngine: ioEngine, CacheType: cacheType,
				NumQueues: numQueues, BlkSize: blkSize, Discard: discard,
				ImageFormat: imgFmt, DmbSizeMiB: dmb,
			})
		}
		util.Outf("%s", id)
		return nil
	case "detach":
		var force bool
		fs := cli.NewFlags()
		fs.Bool("f,force", &force)
		args, err := fs.Parse(rest[1:], "usage: koto vm drive detach VM DRIVE-ID [--force]")
		if err != nil {
			return err
		}
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive detach VM DRIVE-ID [--force]")
		}
		v, err := Load(args[0])
		if err != nil {
			return err
		}
		driveID := args[1]
		if v.State == "running" || v.State == "paused" {
			if err := fc.NewClient(APIPath(v.Name)).DeleteDrive(driveID, force); err != nil {
				return err
			}
		}
		for i, m := range v.Mounts {
			if driveID == m.DriveID || driveID == m.Volume || driveID == strconv.Itoa(i+1) {
				if m.Volume != "" {
					return volumeGroup([]string{"detach", m.Volume, v.Name})
				}
				v.Mounts = append(v.Mounts[:i], v.Mounts[i+1:]...)
				return saveOrFail(v)
			}
		}
		util.Outf("%s", driveID)
		return nil
	case "inspect":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive inspect VM DRIVE-ID")
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		for i, m := range v.Mounts {
			if rest[2] == m.DriveID || rest[2] == m.Volume || rest[2] == strconv.Itoa(i+1) {
				return cli.InspectObjects([]any{m}, "")
			}
		}
		return errs.NotFound("drive", rest[2])
	case "update":
		if len(rest) < 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive update VM DRIVE-ID --path FILE")
		}
		var pathOnHost string
		fs := cli.NewFlags()
		fs.Str("path", &pathOnHost)
		args, err := fs.Parse(rest[3:], "usage: koto vm drive update VM DRIVE-ID --path FILE")
		if err != nil {
			return err
		}
		if len(args) != 0 || pathOnHost == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive update VM DRIVE-ID --path FILE")
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		return fc.NewClient(APIPath(v.Name)).PatchDrive(fc.DrivePatch{DriveID: rest[2], PathOnHost: pathOnHost})
	case "rate-limit":
		if len(rest) == 4 && rest[1] == "rm" {
			return DriveCmd([]string{"rate-limit-rm", rest[2], rest[3]})
		}
		if len(rest) == 3 && rest[1] != "set" && rest[1] != "rm" {
			v, err := Load(rest[1])
			if err != nil {
				return err
			}
			for _, m := range v.Mounts {
				if rest[2] == m.DriveID || rest[2] == m.Volume {
					return cli.InspectObjects([]any{m.RateLimiter}, "")
				}
			}
			return errs.NotFound("drive", rest[2])
		}
		if len(rest) < 4 || rest[1] != "set" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive rate-limit set VM DRIVE-ID --bw-bytes SIZE")
		}
		var bwStr string
		fs := cli.NewFlags()
		fs.Str("bw-bytes", &bwStr)
		args, err := fs.Parse(rest[2:], "usage: koto vm drive rate-limit set VM DRIVE-ID --bw-bytes SIZE")
		if err != nil {
			return err
		}
		if len(args) != 2 || bwStr == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive rate-limit set VM DRIVE-ID --bw-bytes SIZE")
		}
		v, err := Load(args[0])
		if err != nil {
			return err
		}
		sz, err := util.ParseSize(bwStr)
		if err != nil || sz < 1 {
			return errs.Fail(errs.ExitUsage, "invalid --bw-bytes %q", bwStr)
		}
		return fc.NewClient(APIPath(v.Name)).PatchDrive(fc.DrivePatch{
			DriveID:     args[1],
			RateLimiter: &fc.RateLimiter{Bandwidth: &fc.TokenBucket{Size: sz, RefillTime: 1000}},
		})
	case "rate-limit-rm":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive rate-limit-rm VM DRIVE-ID")
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		return fc.NewClient(APIPath(v.Name)).PatchDrive(fc.DrivePatch{
			DriveID: argsZeroOr(rest[2]),
			RateLimiter: &fc.RateLimiter{
				Bandwidth: &fc.TokenBucket{Size: 0, RefillTime: 0},
				Ops:       &fc.TokenBucket{Size: 0, RefillTime: 0},
			},
		})
	case "set-root":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive set-root VM DRIVE-ID")
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		found := false
		for i := range v.Mounts {
			isThis := rest[2] == v.Mounts[i].DriveID || rest[2] == v.Mounts[i].Volume
			v.Mounts[i].IsRoot = isThis
			found = found || isThis
		}
		if !found {
			return errs.NotFound("drive", rest[2])
		}
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s root=%s", v.Name, rest[2])
		return nil
	case "path", "partuuid", "readonly", "cache", "io-engine", "num-queues", "blk-size", "discard", "image-format", "dmb-size":
		// Accepts both `koto vm drive <attr> set VM DRIVE-ID VAL` and `koto vm drive <attr> VM DRIVE-ID --flags`
		sub := rest[1:]
		if len(sub) > 0 && sub[0] == "set" {
			sub = sub[1:]
		}
		if len(sub) < 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive %s [set] VM DRIVE-ID VALUE", verb)
		}
		v, err := Load(sub[0])
		if err != nil {
			return err
		}
		driveID := sub[1]
		idx := -1
		for i, m := range v.Mounts {
			if driveID == m.DriveID || driveID == m.Volume || driveID == strconv.Itoa(i+1) {
				idx = i
				break
			}
		}
		if idx < 0 {
			return errs.NotFound("drive", driveID)
		}
		val := ""
		if len(sub) >= 3 && !strings.HasPrefix(sub[2], "-") {
			val = sub[2]
		}
		switch verb {
		case "path":
			var p string
			fs := cli.NewFlags()
			fs.Str("path", &p)
			_, _ = fs.Parse(sub[2:], "")
			if p != "" {
				val = p
			}
			if val == "" {
				return errs.Fail(errs.ExitUsage, "usage: koto vm drive path set VM DRIVE-ID PATH")
			}
			v.Mounts[idx].PathOnHost = val
			if v.State == "running" || v.State == "paused" {
				if err := fc.NewClient(APIPath(v.Name)).PatchDrive(fc.DrivePatch{DriveID: driveID, PathOnHost: val}); err != nil {
					return err
				}
			}
		case "partuuid":
			v.Mounts[idx].PartUUID = val
		case "readonly":
			v.Mounts[idx].RO = !(val == "false" || val == "off" || val == "--off")
		case "cache":
			if strings.HasPrefix(val, "--type=") {
				val = strings.TrimPrefix(val, "--type=")
			} else if val == "--type" && len(sub) >= 4 {
				val = sub[3]
			}
			if val != "Unsafe" && val != "Writeback" {
				return errs.Fail(errs.ExitUsage, "invalid cache type %q (Unsafe|Writeback)", val)
			}
			v.Mounts[idx].CacheType = val
		case "io-engine":
			if strings.HasPrefix(val, "--engine=") {
				val = strings.TrimPrefix(val, "--engine=")
			} else if val == "--engine" && len(sub) >= 4 {
				val = sub[3]
			}
			if val != "Sync" && val != "Async" {
				return errs.Fail(errs.ExitUsage, "invalid io-engine %q (Sync|Async)", val)
			}
			v.Mounts[idx].IOEngine = val
		case "num-queues":
			n, perr := strconv.Atoi(val)
			if perr != nil || n < 1 {
				return errs.Fail(errs.ExitUsage, "invalid num-queues %q", val)
			}
			v.Mounts[idx].NumQueues = n
		case "blk-size":
			n, perr := strconv.Atoi(val)
			if perr != nil || n < 512 {
				return errs.Fail(errs.ExitUsage, "invalid blk-size %q", val)
			}
			v.Mounts[idx].BlkSize = n
		case "discard":
			v.Mounts[idx].Discard = val != "false" && val != "off" && val != "--off"
		case "image-format":
			if val != "Raw" && val != "Vmdk" {
				return errs.Fail(errs.ExitUsage, "invalid image-format %q (Raw|Vmdk)", val)
			}
			v.Mounts[idx].ImageFormat = val
		case "dmb-size":
			n, perr := strconv.Atoi(val)
			if perr != nil || n < 0 {
				return errs.Fail(errs.ExitUsage, "invalid dmb-size %q", val)
			}
			v.Mounts[idx].DmbSizeMiB = n
		}
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s %s", v.Name, driveID)
		return nil
	case "topology":
		if len(rest) < 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm drive topology [set] VM DRIVE-ID")
		}
		sub := rest[1:]
		if sub[0] == "set" {
			sub = sub[1:]
		}
		v, err := Load(sub[0])
		if err != nil {
			return err
		}
		for i, m := range v.Mounts {
			if sub[1] == m.DriveID || sub[1] == m.Volume || sub[1] == strconv.Itoa(i+1) {
				return cli.InspectObjects([]any{m}, "")
			}
		}
		return errs.NotFound("drive", sub[1])
	default:
		return errs.Fail(errs.ExitUsage, "unknown vm drive command %q", verb)
	}
}

func argsZeroOr(s string) string { return s }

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
