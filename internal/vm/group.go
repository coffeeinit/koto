package vm

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/jailer"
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
		if name, choice, handled, err := parseEmptyCreate(args); handled {
			if err != nil {
				return err
			}
			return createEmptyWithJailer(name, choice)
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
	case "hibernate":
		return HibernateCmd(args, c)
	case "wake":
		return WakeCmd(args, c)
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
				return errs.Fail(errs.ExitUsage, cli.UsageVmMetricsFlush)
			}
			v, err := Load(args[1])
			if err != nil {
				return err
			}
			if err := FlushMetrics(v); err != nil {
				return err
			}
			util.Outf("%s", MetricsPath(v.Name))
			return nil
		}
		if len(args) > 0 && args[len(args)-1] == "export" {
			return MetricsCmd(args[:len(args)-1], true)
		}
		return MetricsCmd(args, false)
	case "metrics-export":
		return MetricsCmd(args, true)
	case "metrics-config":
		return MetricsCmd(args, false)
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
			return errs.Fail(errs.ExitUsage, cli.UsageVmDebug)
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
			switch args[0] {
			case "show", "diff", "export", "apply", "validate", "full":
				return ConfigCmd(args) // verb without VM: usage, not a VM named "show"
			}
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

// parseEmptyCreate recognises `koto vm create [--jailer|--no-jailer] NAME`
// (an empty record, no image). Anything else is handled by RunCmd, where
// the positional is an IMAGE. handled is false for the RunCmd form.
func parseEmptyCreate(args []string) (name string, choice jailerChoice, handled bool, err error) {
	choice = jailerDefault
	var pos []string
	for _, a := range args {
		switch a {
		case "--jailer", "--jailer=true":
			if choice == jailerOff {
				return "", choice, true, errs.Fail(errs.ExitUsage, "--jailer and --no-jailer cannot be combined; pass only one")
			}
			choice = jailerOn
		case "--no-jailer", "--no-jailer=true", "--jailer=false":
			if choice == jailerOn {
				return "", choice, true, errs.Fail(errs.ExitUsage, "--jailer and --no-jailer cannot be combined; pass only one")
			}
			choice = jailerOff
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) != 1 || strings.HasPrefix(pos[0], "-") {
		return "", choice, false, nil
	}
	// A lone positional is the empty-record form (existing behaviour);
	// with jailer flags it stays that form rather than becoming an image.
	return pos[0], choice, true, nil
}

// createEmpty implements koto vm create NAME with the default jailer choice.
func createEmpty(name string) error {
	return createEmptyWithJailer(name, jailerDefault)
}

// createEmptyWithJailer makes a record with the default network and no
// image. Like run/create, the jailer defaults on when a usable binary is
// present, with a warned fallback when it is not.
func createEmptyWithJailer(name string, choice jailerChoice) error {
	if err := util.ValidName("vm", name); err != nil {
		return err
	}
	if util.FileExists(JSONPath(name)) {
		return errs.Fail(errs.ExitFailed, "vm %q already exists", name)
	}
	var jailerAvail jailer.Availability
	if choice != jailerOff {
		jailerAvail = jailer.Probe()
	}
	jailerEnabled, jailerWarning, err := resolveJailer(choice, jailerAvail)
	if err != nil {
		return err
	}
	var jailSpec *jailer.Spec
	if jailerEnabled {
		sp := jailer.DefaultSpec()
		jailSpec = &sp
	}
	// Same IP-allocation lock as run: concurrent creates/runs must not be
	// handed the same address.
	ipLock, err := lockIPAllocation()
	if err != nil {
		return errs.Fail(errs.ExitFailed, "cannot lock IP allocation: %v", err)
	}
	defer unlockIPAllocation(ipLock)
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
		Jailer: jailSpec,
	}
	if err := ensureDir(Dir(name)); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	syncJailerSpec(name, jailSpec)
	if err := Save(v); err != nil {
		_ = removeDirAll(Dir(name))
		_ = jailer.RemoveSpec(name)
		return err
	}
	n.Members = util.AppendUnique(n.Members, name)
	if err := network.Save(n); err != nil {
		_ = removeDirAll(Dir(name))
		_ = jailer.RemoveSpec(name)
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	if jailerWarning != "" {
		util.Logf("%s", jailerWarning)
	}
	stateEvent("vm", name, "create", "")
	util.Outf("%s", name)
	return nil
}

// EnvCmd implements koto vm env ls|set|unset NAME.
func EnvCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmEnv3Dd9)
	}
	verb, args := rest[0], rest[1:]
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmEnv, verb)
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
			return errs.Fail(errs.ExitUsage, cli.UsageVmEnvSet)
		}
		k, val, ok := cutEq(args[1])
		if !ok {
			return errs.Fail(errs.ExitUsage, "invalid environment %q (want KEY=VALUE)", args[1])
		}
		v.Env = append(util.RemoveEnvPrefix(v.Env, k+"="), k+"="+val)
		return saveOrFail(v)
	case "unset":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmEnvUnset)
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
		return errs.Fail(errs.ExitUsage, cli.UsageVm4Bc2, verb)
	}
	v, err := Load(rest[0])
	if err != nil {
		return err
	}
	if verb == "unlabel" {
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmUnlabel)
		}
		delete(v.Labels, rest[1])
	} else {
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageVm, verb)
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
		return errs.Fail(errs.ExitUsage, cli.UsageVm488D, verb)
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
		return errs.Fail(errs.ExitUsage, cli.UsageVmRestartPolicySet)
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
		return errs.Fail(errs.ExitUsage, cli.UsageVmHealthCheckSet)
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
		return errs.Fail(errs.ExitUsage, cli.UsageVm488D, verb)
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
		return errs.Fail(errs.ExitUsage, cli.UsageVmRootfs)
	}
	verb := rest[0]
	if verb == "inspect" {
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmRootfsInspect)
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		util.Outf("%s", v.Image)
		return nil
	}
	if verb != "set" || len(rest) != 3 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmRootfsSet)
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
//
// Every preset field is applied: cpus/memory, kernel (installed name
// resolved to its path, or an existing vmlinux path), rootfs image,
// rootfs format (checked against the image and recorded on the VM so
// start refuses a mismatched rootfs), boot args, network (membership
// and IP are moved), and drives (same-ID drives are replaced). The VM
// must be stopped: Firecracker cannot change these on a running VM.
// All references are validated before anything is mutated.
func PresetCmd(rest []string) error {
	if len(rest) != 3 || rest[0] != "apply" {
		return errs.Fail(errs.ExitUsage, cli.UsageVmPresetApply)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	p, err := profile.Load(rest[2])
	if err != nil {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "stop vm %s before applying preset %s", v.Name, p.Name)
	}
	if err := p.Validate(); err != nil {
		return err
	}

	// Resolve/validate everything first; mutate only on success.
	kernelPath := v.Kernel
	if p.Kernel != "" {
		if k, kerr := kernel.Load(p.Kernel); kerr == nil {
			kernelPath = k.Path
		} else if util.FileExists(p.Kernel) {
			kernelPath = p.Kernel
		} else {
			return errs.Fail(errs.ExitNotFound, "preset %s kernel %q: not an installed kernel name or existing file", p.Name, p.Kernel)
		}
	}
	imageRef := v.Image
	rootfsFormat := v.RootfsFormat
	if p.Rootfs != "" {
		img, ierr := image.ResolveImage(p.Rootfs)
		if ierr != nil {
			return ierr
		}
		if p.RootfsFormat != "" && img.RootfsFormat != "" && img.RootfsFormat != p.RootfsFormat {
			return errs.Fail(errs.ExitFailed, "preset %s rootfs-format %s does not match image %s rootfs format %s",
				p.Name, p.RootfsFormat, img.Ref().String(), img.RootfsFormat)
		}
		imageRef = img.Ref().String()
		if img.RootfsFormat != "" {
			rootfsFormat = img.RootfsFormat
		}
	}
	if p.RootfsFormat != "" {
		if p.Rootfs == "" && imageRef != "" {
			if img, ierr := image.ResolveImage(imageRef); ierr == nil &&
				img.RootfsFormat != "" && img.RootfsFormat != p.RootfsFormat {
				return errs.Fail(errs.ExitFailed, "preset %s rootfs-format %s does not match vm %s image %s rootfs format %s",
					p.Name, p.RootfsFormat, v.Name, imageRef, img.RootfsFormat)
			}
		}
		rootfsFormat = p.RootfsFormat
	}
	for _, d := range p.Drives {
		info, serr := os.Stat(d.Path)
		if serr != nil || !info.Mode().IsRegular() {
			return errs.Fail(errs.ExitNotFound, "preset %s drive %s: %s is not an existing file", p.Name, d.ID, d.Path)
		}
	}
	var newNet *network.Network
	if p.Network != "" && p.Network != v.Network && p.Network != "none" {
		if p.Network == errs.DefaultNetworkName {
			newNet, err = network.EnsureDefault()
		} else {
			newNet, err = network.Load(p.Network)
		}
		if err != nil {
			return err
		}
	}

	// Network move: allocate before mutating membership.
	if p.Network != "" && p.Network != v.Network {
		if p.Network == "none" {
			if old, oerr := network.Load(v.Network); oerr == nil {
				old.Members = util.RemoveString(old.Members, v.Name)
				_ = network.Save(old)
			}
			v.Network, v.IP = "none", ""
		} else {
			ip, ierr := network.NextFreeIP(newNet, usedIPs(newNet.Name))
			if ierr != nil {
				return ierr
			}
			if v.Network != "none" && v.Network != "" {
				if old, oerr := network.Load(v.Network); oerr == nil {
					old.Members = util.RemoveString(old.Members, v.Name)
					_ = network.Save(old)
				}
			}
			v.Network, v.IP = newNet.Name, ip
			newNet.Members = util.AppendUnique(newNet.Members, v.Name)
			if err := network.Save(newNet); err != nil {
				return errs.Fail(errs.ExitFailed, "%v", err)
			}
		}
	}

	v.CPUs, v.MemoryMiB, v.Preset = p.CPUs, p.MemoryMiB, p.Name
	v.Kernel = kernelPath
	v.Image = imageRef
	v.RootfsFormat = rootfsFormat
	if p.BootArgs != "" {
		v.BootArgs = p.BootArgs
	}
	for _, d := range p.Drives {
		mount := VMMount{DriveID: d.ID, PathOnHost: d.Path, Dest: d.Mount, RO: d.ReadOnly}
		replaced := false
		for i, m := range v.Mounts {
			if m.DriveID == d.ID {
				v.Mounts[i] = mount
				replaced = true
				break
			}
		}
		if !replaced {
			v.Mounts = append(v.Mounts, mount)
		}
	}
	if err := saveOrFail(v); err != nil {
		return err
	}
	stateEvent("vm", v.Name, "preset-apply", p.Name)
	util.Outf("%s", v.Name)
	return nil
}

// DiskCmd implements koto vm disk resize NAME DRIVE-ID --size SIZE.
// Only resize is built. grow-fs needs a guest operation that is not in the agent protocol.
func DiskCmd(rest []string) error {
	if len(rest) < 3 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmDisk)
	}
	verb, name, drive := rest[0], rest[1], rest[2]
	v, err := Load(name)
	if err != nil {
		return err
	}
	if verb == "grow-fs" {
		if v.State != "running" {
			return errs.Fail(errs.ExitFailed, "vm %s is %s; grow-fs needs a running VM", v.Name, v.State)
		}
		if GrowFSHook == nil {
			return errs.Fail(errs.ExitFailed, "guest agent unavailable")
		}
		if err := GrowFSHook(v, drive); err != nil {
			return err
		}
		util.Outf("%s %s filesystem grown", v.Name, drive)
		return nil
	}
	if verb != "resize" {
		return errs.Fail(errs.ExitUsage, cli.UsageVmDisk)
	}
	var size string
	fs := cli.NewFlags()
	fs.Str("size", &size)
	args, err := fs.Parse(rest[3:], cli.UsageVmDiskResize)
	if err != nil {
		return err
	}
	if len(args) != 0 || size == "" {
		return errs.Fail(errs.ExitUsage, cli.UsageVmDiskResize)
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
		return errs.Fail(errs.ExitUsage, cli.UsageVmDeviceLs)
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
		return errs.Fail(errs.ExitUsage, cli.UsageVmNetwork)
	}
	switch rest[0] {
	case "ls", "list":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkLs)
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
			return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkAdd)
		}
		return networkGroup([]string{"connect", rest[2], rest[1]})
	case "remove":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmNetworkRemove)
		}
		return networkGroup([]string{"disconnect", rest[2], rest[1]})
	default:
		return errs.Fail(errs.ExitUsage, cli.UsageVmNetwork)
	}
}

// VolumeRouteCmd implements koto vm volume ls|add|remove.
func VolumeRouteCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmVolume)
	}
	switch rest[0] {
	case "ls", "list":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmVolumeLs)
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
			return errs.Fail(errs.ExitUsage, cli.UsageVmVolumeAdd)
		}
		args := append([]string{rest[2], rest[1]}, rest[3:]...)
		if len(args) == 2 {
			args = append(args, "--mount", "/"+rest[2])
		}
		return volumeGroup(append([]string{"attach"}, args...))
	case "remove":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmVolumeRemove)
		}
		return volumeGroup([]string{"detach", rest[2], rest[1]})
	default:
		return errs.Fail(errs.ExitUsage, cli.UsageVmVolume)
	}
}

// DriveCmd implements koto vm drive ls|inspect|attach|detach|update|rate-limit|rate-limit-rm (Firecracker v1.19.0).
func DriveCmd(rest []string) error {
	if len(rest) > 0 && (rest[0] == "resize" || rest[0] == "grow-fs") {
		return DiskCmd(rest)
	}
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmDriveCbba)
	}
	verb := rest[0]
	switch verb {
	case "ls", "list":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmDriveLs)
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
			util.Outf("%s\t%s\t%s\tpath_on_host=%s\tsocket=%s\tis_root_device=%v\tis_read_only=%v\tio_engine=%s\tcache_type=%s\tnum_queues=%d\tblk_size=%d\tdiscard=%v\timage_format=%s\tdmb_size_mib=%d\tpartuuid=%s\trate_limiter=%s",
				id, m.Volume, m.Dest, m.PathOnHost, m.Socket, m.IsRoot, m.RO, m.IOEngine, m.CacheType,
				m.NumQueues, m.BlkSize, m.Discard, m.ImageFormat, m.DmbSizeMiB, m.PartUUID, rlJSON(m.RateLimiter))
		}
		return nil
	case "attach":
		if len(rest) < 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmDriveAttach)
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		var id, pathOnHost, socket, dest, ioEngine, cacheType, imgFmt, partUUID string
		var numQueues, blkSize, dmb int
		var ro, discard bool
		fs := cli.NewFlags()
		fs.Str("id", &id)
		fs.Str("path", &pathOnHost)
		fs.Str("socket", &socket)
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
		args, err := fs.Parse(rest[2:], cli.UsageVmDriveAttach85Fb)
		if err != nil {
			return err
		}
		if len(args) == 2 && id == "" && pathOnHost == "" {
			id, pathOnHost = args[0], args[1] // spec §8 positional form
			args = nil
		}
		if len(args) != 0 || id == "" || (pathOnHost == "") == (socket == "") {
			return errs.Fail(errs.ExitUsage, cli.UsageVmDriveAttachA0C0)
		}
		if socket != "" && ro {
			return errs.Fail(errs.ExitUsage, "--read-only has no meaning for a socket (vhost-user) drive; is_read_only is omitted on the wire")
		}
		if err := requireHotplugPorts(v, "drive attach (hotplug)"); err != nil {
			return err
		}
		if numQueues > 0 && v.CPUs > 0 && numQueues > v.CPUs {
			return errs.Fail(errs.ExitUsage, "invalid --num-queues %d: exceeds vcpu_count %d (Firecracker: num_queues cannot exceed vCPUs)", numQueues, v.CPUs)
		}
		for _, m := range v.Mounts {
			if m.DriveID == id {
				return errs.Fail(errs.ExitFailed, "drive %s already attached to vm %s", id, v.Name)
			}
			if socket != "" && m.Socket == socket {
				return errs.Fail(errs.ExitUsage, "drive %s already uses vhost-user socket %s; each vhost-user device needs its own backend socket", m.DriveID, socket)
			}
		}
		if socket != "" {
			if err := ValidateVhostSocketShape(id, socket); err != nil {
				return err
			}
			if isLive(v) {
				// Firecracker connects at drive creation on a live VM.
				if err := ValidateVhostSocket(id, socket, 0, 0); err != nil {
					return err
				}
			}
			if isLive(v) && !HasVhostDrive(v) {
				return errs.Fail(errs.ExitFailed, "vm %s was booted without a vhost-user drive; Firecracker cannot hotplug one now (guest memory is not memfd-backed) — stop the vm, attach, and start it again", v.Name)
			}
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		v.Mounts = append(v.Mounts, VMMount{
			DriveID: id, PathOnHost: pathOnHost, Socket: socket, Dest: dest, RO: ro, IsRoot: isRoot,
			IOEngine: ioEngine, CacheType: cacheType, NumQueues: numQueues,
			BlkSize: blkSize, Discard: discard, ImageFormat: imgFmt, DmbSizeMiB: dmb, PartUUID: partUUID,
		})
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return fc.NewClient(APIPath(v.Name)).PutDrive(fc.Drive{
				DriveID: id, PathOnHost: pathOnHost, Socket: socket, IsRoot: isRoot, IsReadOnly: ro,
				PartUUID: partUUID, IOEngine: ioEngine, CacheType: cacheType,
				NumQueues: numQueues, BlkSize: blkSize, Discard: discard,
				ImageFormat: imgFmt, DmbSizeMiB: dmb,
			})
		}); err != nil {
			return err
		}
		util.Outf("%s", id)
		return nil
	case "detach":
		var force bool
		fs := cli.NewFlags()
		fs.Bool("f,force", &force)
		args, err := fs.Parse(rest[1:], cli.UsageVmDriveDetach)
		if err != nil {
			return err
		}
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmDriveDetach)
		}
		v, err := Load(args[0])
		if err != nil {
			return err
		}
		driveID := args[1]
		if err := requireHotplugPorts(v, "drive detach (hot-unplug)"); err != nil {
			return err
		}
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
			return errs.Fail(errs.ExitUsage, cli.UsageVmDriveInspect)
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
			return errs.Fail(errs.ExitUsage, cli.UsageVmDriveUpdate)
		}
		var pathOnHost, socket string
		fs := cli.NewFlags()
		fs.Str("path", &pathOnHost)
		fs.Str("socket", &socket)
		args, err := fs.Parse(rest[3:], cli.UsageVmDriveUpdate)
		if err != nil {
			return err
		}
		if len(args) != 0 || (pathOnHost == "") == (socket == "") {
			return errs.Fail(errs.ExitUsage, cli.UsageVmDriveUpdate)
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		idx := -1
		for i, m := range v.Mounts {
			if rest[2] == m.DriveID || rest[2] == m.Volume || rest[2] == strconv.Itoa(i+1) {
				idx = i
				break
			}
		}
		if idx < 0 {
			return errs.NotFound("drive", rest[2])
		}
		if socket != "" && isLive(v) {
			return errs.Fail(errs.ExitFailed, "stop vm %s before switching drive %s to a socket (PATCH /drives cannot change the backing type)", v.Name, rest[2])
		}
		if socket != "" {
			if err := ValidateVhostSocketShape(rest[2], socket); err != nil {
				return err
			}
			for i, m := range v.Mounts {
				if i != idx && m.Socket == socket {
					return errs.Fail(errs.ExitUsage, "drive %s already uses vhost-user socket %s; each vhost-user device needs its own backend socket", m.DriveID, socket)
				}
			}
		}
		orig, err := cloneVM(v)
		if err != nil {
			return err
		}
		driveID := v.Mounts[idx].DriveID
		if driveID == "" {
			driveID = rest[2]
		}
		if pathOnHost != "" {
			v.Mounts[idx].PathOnHost = pathOnHost
			v.Mounts[idx].Socket = ""
		} else {
			v.Mounts[idx].Socket = socket
			v.Mounts[idx].PathOnHost = ""
			v.Mounts[idx].RO = false
		}
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if err := recordBeforeAPI(v, orig, isLive(v), func() error {
			return fc.NewClient(APIPath(v.Name)).PatchDrive(fc.DrivePatch{DriveID: driveID, PathOnHost: pathOnHost})
		}); err != nil {
			return err
		}
		util.Outf("%s %s", v.Name, driveID)
		return nil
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
			return errs.Fail(errs.ExitUsage, "%s", usageDriveRateLimitSet)
		}
		fs := cli.NewFlags()
		rlFlags := registerDriveRateLimitFlags(fs)
		args, err := fs.Parse(rest[2:], usageDriveRateLimitSet)
		if err != nil {
			return err
		}
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, "%s", usageDriveRateLimitSet)
		}
		rl, err := rlFlags.build()
		if err != nil {
			return err
		}
		v, err := Load(args[0])
		if err != nil {
			return err
		}
		return applyDriveRateLimit(v, args[1], rl)
	case "rate-limit-rm":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmDriveRateLimitRm)
		}
		v, err := Load(rest[1])
		if err != nil {
			return err
		}
		return applyDriveRateLimit(v, argsZeroOr(rest[2]), nil)
	case "set-root":
		if len(rest) != 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmDriveSetRoot)
		}
		// Koto's rootfs drive is always the root device; marking an
		// extra drive root would send Firecracker a second root.
		return errs.Fail(errs.ExitUsage, "drive %s cannot be the root device: koto's rootfs drive is always the root (is_root_device on an extra drive is a second root and Firecracker rejects it)", rest[2])
	case "path", "partuuid", "readonly", "cache", "io-engine", "num-queues", "blk-size", "discard", "image-format", "dmb-size":
		// Accepts both `koto vm drive <attr> set VM DRIVE-ID VAL` and `koto vm drive <attr> VM DRIVE-ID --flags`
		sub := rest[1:]
		if len(sub) > 0 && sub[0] == "set" {
			sub = sub[1:]
		}
		if len(sub) < 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmDrive, verb)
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
		if len(sub) >= 3 {
			val = sub[2]
		}
		switch verb {
		case "path":
			var p string
			fs := cli.NewFlags()
			fs.Str("path", &p)
			if _, perr := fs.Parse(sub[2:], ""); perr != nil {
				return perr
			}
			if p != "" {
				val = p
			}
			if val == "" {
				return errs.Fail(errs.ExitUsage, cli.UsageVmDrivePathSet)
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
		if err := ValidateRecordForBoot(v); err != nil {
			return err
		}
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s %s", v.Name, driveID)
		return nil
	case "topology":
		if len(rest) < 3 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmDriveTopology)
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
				if len(sub) <= 2 {
					return cli.InspectObjects([]any{m}, "")
				}
				var phys, align, minIO, optIO int
				fs := cli.NewFlags()
				fs.Int("physical-block-exp", &phys)
				fs.Int("alignment-offset", &align)
				fs.Int("min-io-size", &minIO)
				fs.Int("opt-io-size", &optIO)
				if _, perr := fs.Parse(sub[2:], cli.UsageVmDriveTopology); perr != nil {
					return perr
				}
				if phys < 0 || align < 0 || minIO < 0 || optIO < 0 {
					return errs.Fail(errs.ExitUsage, "topology values must be >= 0")
				}
				v.Mounts[i].Topology = &fc.DriveTopology{PhysicalBlockExp: phys, AlignmentOffset: align, MinIOSize: minIO, OptIOSize: optIO}
				if err := ValidateRecordForBoot(v); err != nil {
					return err
				}
				if err := saveOrFail(v); err != nil {
					return err
				}
				util.Outf("%s %s topology set (applies at next start)", v.Name, sub[1])
				return nil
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
		return errs.Fail(errs.ExitUsage, cli.UsageVm488D, verb)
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
		return errs.Fail(errs.ExitUsage, cli.UsageVmKernel)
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
	return errs.Fail(errs.ExitUsage, cli.UsageVmKernelSet)
}

// BootArgsCmd implements koto vm boot-args set NAME ARGS.
func BootArgsCmd(rest []string) error {
	if len(rest) != 3 || rest[0] != "set" {
		return errs.Fail(errs.ExitUsage, cli.UsageVmBootArgsSet)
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
