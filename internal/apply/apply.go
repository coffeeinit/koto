// Package apply implements declarative koto.yml (koto: 1) orchestration:
// koto apply -f koto.yml, koto diff -f koto.yml, koto delete -f koto.yml, and koto get.
package apply

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/compose"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/kernel"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

func resolveManifestFile(file string) (string, error) {
	if file != "" {
		if !util.FileExists(file) {
			return "", errs.NotFound("manifest", file)
		}
		return file, nil
	}
	for _, cand := range []string{"koto.yml", "koto.yaml"} {
		if util.FileExists(cand) {
			return cand, nil
		}
	}
	return "", errs.Fail(errs.ExitUsage, "no koto.yml found in current directory; pass -f FILE")
}

func projectPrefix(y *image.KotoYML, file string) string {
	if y.Name != "" {
		return y.Name
	}
	abs, _ := filepath.Abs(file)
	base := strings.ToLower(filepath.Base(filepath.Dir(abs)))
	if base == "" || base == "/" || base == "." {
		return "koto"
	}
	return base
}

func serviceVMName(project, svc string) string {
	return project + "-" + svc
}

// ApplyCmd implements koto apply [-f FILE].
func ApplyCmd(rest []string, c vm.Cmds) error {
	var file string
	var dryRun bool
	fs := cli.NewFlags()
	fs.Str("f,file", &file)
	fs.Bool("dry-run", &dryRun)
	args, err := fs.Parse(rest, cli.UsageApply)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageApply)
	}
	file, err = resolveManifestFile(file)
	if err != nil {
		return err
	}
	y, err := image.LoadKotoYML(file)
	if err != nil {
		return err
	}
	if y.Koto == 0 && len(y.Services) == 0 && y.SourceImage == "" && len(y.Images) == 0 {
		return compose.Group([]string{"up", "-f", file}, c)
	}
	if dryRun {
		return printPlan(y, file)
	}
	baseDir := filepath.Dir(file)

	// 1. Networks
	for _, n := range y.Networks {
		if _, err := network.Load(n.Name); err == nil {
			util.Outf("network/%s  unchanged", n.Name)
			continue
		}
		nargs := []string{"create"}
		if n.Driver != "" {
			nargs = append(nargs, "--driver", n.Driver)
		}
		if n.Bridge != "" {
			nargs = append(nargs, "--bridge", n.Bridge)
		}
		if n.Subnet != "" {
			nargs = append(nargs, "--subnet", n.Subnet)
		}
		if n.Gateway != "" {
			nargs = append(nargs, "--gateway", n.Gateway)
		}
		if n.MTU > 0 {
			nargs = append(nargs, "--mtu", strconv.Itoa(n.MTU))
		}
		for _, d := range n.DNS {
			nargs = append(nargs, "--dns", d)
		}
		if n.Outbound != "" {
			nargs = append(nargs, "--outbound", n.Outbound)
		}
		for _, oa := range n.OutboundAllow {
			nargs = append(nargs, "--outbound-allow", oa)
		}
		for _, od := range n.OutboundDeny {
			nargs = append(nargs, "--outbound-deny", od)
		}
		if n.Inbound != "" {
			nargs = append(nargs, "--inbound", n.Inbound)
		}
		for _, ia := range n.InboundAllow {
			nargs = append(nargs, "--inbound-allow", ia)
		}
		if n.IsolateLocalhost != nil && !*n.IsolateLocalhost {
			nargs = append(nargs, "--allow-localhost")
		}
		nargs = append(nargs, n.Name)
		if err := network.Group(nargs, vm.NetworkHooks()); err != nil {
			return err
		}
		util.Outf("network/%s  created", n.Name)
	}

	// 2. Volumes
	for _, v := range y.Volumes {
		if v.Name == "" {
			continue
		}
		if _, err := volume.Load(v.Name); err == nil {
			util.Outf("volume/%s  unchanged", v.Name)
			continue
		}
		vargs := []string{"create"}
		if v.Size != "" {
			vargs = append(vargs, "--size", v.Size)
		}
		if v.Format != "" {
			vargs = append(vargs, "--format", v.Format)
		}
		if v.Label != "" {
			vargs = append(vargs, "--label", v.Label)
		}
		if v.MkfsOpts != "" {
			vargs = append(vargs, "--mkfs-opts", v.MkfsOpts)
		}
		if v.ReadOnly {
			vargs = append(vargs, "--read-only")
		}
		if v.Seed != "" {
			seedPath := v.Seed
			if !filepath.IsAbs(seedPath) {
				seedPath = filepath.Join(baseDir, seedPath)
			}
			vargs = append(vargs, "--seed", seedPath)
		}
		vargs = append(vargs, v.Name)
		if err := volume.Group(vargs, vm.VolumeHooks()); err != nil {
			return err
		}
		util.Outf("volume/%s  created", v.Name)
	}

	// 3. Kernels
	for _, k := range y.Kernels {
		if _, err := kernel.Load(k.Name); err == nil {
			util.Outf("kernel/%s  unchanged", k.Name)
		} else if k.Path != "" {
			kPath := k.Path
			if !filepath.IsAbs(kPath) {
				kPath = filepath.Join(baseDir, kPath)
			}
			kargs := []string{"install", k.Name, "--file", kPath}
			if k.Version != "" {
				kargs = append(kargs, "--version", k.Version)
			}
			if err := kernel.Group(kargs); err != nil {
				return err
			}
			util.Outf("kernel/%s  installed", k.Name)
		}
		if k.Default {
			_ = kernel.Group([]string{"use", k.Name})
		}
	}

	// 4. Images (pure koto.yml recipes or OCI convert)
	for _, img := range y.Images {
		hasYMLRecipe := len(img.Packages) > 0 || len(img.Copy) > 0 || len(img.Symlinks) > 0 || len(img.Run) > 0 || len(img.Steps) > 0
		if img.From != "" && img.Context == "" && !hasYMLRecipe {
			if _, err := image.ResolveImage(img.Name); err == nil {
				util.Outf("image/%s  unchanged", img.Name)
				continue
			}
			cargs := []string{img.From, "-t", img.Name}
			if img.RootfsFormat != "" {
				cargs = append(cargs, "--rootfs-format", img.RootfsFormat)
			}
			if err := image.ConvertCmd(cargs); err != nil {
				return err
			}
			continue
		}
		ctx := img.Context
		if ctx == "" {
			ctx = baseDir
		} else if !filepath.IsAbs(ctx) {
			ctx = filepath.Join(baseDir, ctx)
		}
		bargs := []string{"-f", file, "-t", img.Name}
		if img.RootfsFormat != "" {
			bargs = append(bargs, "--fs", img.RootfsFormat)
		}
		for k, val := range img.Labels {
			bargs = append(bargs, "--label", k+"="+val)
		}
		for _, s := range img.Strip {
			bargs = append(bargs, "--strip", s)
		}
		bargs = append(bargs, ctx)
		if err := image.Build(bargs); err != nil {
			return err
		}
	}

	// 5. Services (ordered by depends_on)
	ordered, err := orderServices(y.Services)
	if err != nil {
		return err
	}
	proj := projectPrefix(y, file)
	for _, s := range ordered {
		// replicas: N expands to proj-svc-001..NNN, each inheriting
		// the service (and image) policy; re-apply is idempotent and
		// scale-down removes only the numbered delta.
		for _, vmName := range vm.ReplicaNames(serviceVMName(proj, s.Name), s.Replicas) {
			if existing, err := vm.Load(vmName); err == nil {
				if existing.State == "running" || existing.State == "paused" {
					util.Outf("vm/%s  running", vmName)
					continue
				}
				if err := c.StartVM(existing, false); err != nil {
					return err
				}
				util.Outf("vm/%s  started", vmName)
				continue
			}
			if s.Image == "" {
				return errs.Fail(errs.ExitUsage, "service %s needs an image", s.Name)
			}
			rargs := []string{"-f", file, "--name", vmName, "--label", "com.koto.project=" + proj, "--label", "com.koto.service=" + s.Name}
			if s.Replicas > 1 {
				if idx, ok := vm.ReplicaIndex(serviceVMName(proj, s.Name), vmName); ok {
					rargs = append(rargs, "--label", "koto.replica.group="+serviceVMName(proj, s.Name),
						"--label", "koto.replica.index="+strconv.Itoa(idx))
				}
			}
			if s.Profile != "" {
				rargs = append(rargs, "--profile", s.Profile)
			}
			if s.TTL != "" {
				rargs = append(rargs, "--ttl", s.TTL)
			}
			if s.Hostname != "" && s.Replicas <= 1 {
				rargs = append(rargs, "--hostname", s.Hostname)
			}
			if s.CPUs > 0 {
				rargs = append(rargs, "--cpus", strconv.Itoa(s.CPUs))
			}
			if s.Memory != "" {
				rargs = append(rargs, "--memory", s.Memory)
			}
			if s.SMT {
				rargs = append(rargs, "--smt")
			}
			if s.CPUTemplate != "" {
				rargs = append(rargs, "--cpu-template", s.CPUTemplate)
			}
			if s.CPUConfig != "" {
				rargs = append(rargs, "--cpu-config", s.CPUConfig)
			}
			if s.HugePages != "" {
				rargs = append(rargs, "--huge-pages", s.HugePages)
			}
			if s.TrackDirtyPages {
				rargs = append(rargs, "--track-dirty-pages")
			}
			if s.PCIeHotplugPorts > 0 {
				rargs = append(rargs, "--pcie-hotplug-ports", strconv.Itoa(s.PCIeHotplugPorts))
			}
			if s.User != "" {
				rargs = append(rargs, "--user", s.User)
			}
			if s.WorkingDir != "" {
				rargs = append(rargs, "--workdir", s.WorkingDir)
			}
			if len(s.Entrypoint) > 0 {
				rargs = append(rargs, "--entrypoint", strings.Join(s.Entrypoint, " "))
			}
			if s.StopSignal != "" {
				rargs = append(rargs, "--stop-signal", s.StopSignal)
			}
			if s.StopTimeout > 0 {
				rargs = append(rargs, "--stop-timeout", strconv.Itoa(s.StopTimeout))
			}
			if s.BootArgs != "" {
				rargs = append(rargs, "--kernel-arg", s.BootArgs)
			}
			if s.BalloonTarget != "" {
				rargs = append(rargs, "--balloon", s.BalloonTarget)
			}
			if s.MemHotplugTotal != "" {
				rargs = append(rargs, "--mem-hotplug", s.MemHotplugTotal)
			}
			if s.EntropyEnabled {
				rargs = append(rargs, "--entropy")
			}
			if s.MMDSVersion != "" {
				rargs = append(rargs, "--mmds")
			}
			if s.Jailer != nil && !s.Jailer.Enabled {
				// Explicit opt-out: without this, the new-VM jailer default
				// would override jailer: false.
				rargs = append(rargs, "--no-jailer")
			}
			if s.Jailer != nil && s.Jailer.Enabled {
				rargs = append(rargs, "--jailer")
				if s.Jailer.UID > 0 {
					rargs = append(rargs, "--jailer-uid", strconv.Itoa(s.Jailer.UID))
				}
				if s.Jailer.GID > 0 {
					rargs = append(rargs, "--jailer-gid", strconv.Itoa(s.Jailer.GID))
				}
				if s.Jailer.CgroupMem != "" {
					rargs = append(rargs, "--cgroup-mem", s.Jailer.CgroupMem)
				}
			}
			if s.Seccomp != "" {
				rargs = append(rargs, "--seccomp", s.Seccomp)
			}
			if s.Egress != "" {
				rargs = append(rargs, "--egress", s.Egress)
			}
			for _, ea := range s.EgressAllow {
				rargs = append(rargs, "--egress-allow", ea)
			}
			for _, ed := range s.EgressDeny {
				rargs = append(rargs, "--egress-deny", ed)
			}
			for _, ia := range s.InboundAllow {
				rargs = append(rargs, "--inbound-allow", ia)
			}
			if s.IsolateLocalhost != nil && !*s.IsolateLocalhost {
				rargs = append(rargs, "--allow-localhost")
			}
			for _, d := range s.DNS {
				rargs = append(rargs, "--dns", d)
			}
			if s.Restart != "" {
				rargs = append(rargs, "--restart", s.Restart)
			}
			if s.AutoRemove {
				rargs = append(rargs, "--rm")
			}
			if len(s.Networks) > 0 {
				rargs = append(rargs, "--network", s.Networks[0])
			}
			if s.IP != "" {
				rargs = append(rargs, "--ip", s.IP)
			}
			for _, p := range s.Ports {
				rargs = append(rargs, "-p", p)
			}
			for _, vol := range s.Volumes {
				rargs = append(rargs, "-v", vol)
			}
			for _, tmp := range s.Tmpfs {
				rargs = append(rargs, "--tmpfs", tmp)
			}
			envKeys := make([]string, 0, len(y.Env)+len(s.Env))
			mergedEnv := map[string]string{}
			for k, val := range y.Env {
				mergedEnv[k] = val
			}
			for k, val := range s.Env {
				mergedEnv[k] = val
			}
			for k := range mergedEnv {
				envKeys = append(envKeys, k)
			}
			sort.Strings(envKeys)
			for _, k := range envKeys {
				rargs = append(rargs, "-e", k+"="+mergedEnv[k])
			}
			for k, val := range s.Labels {
				rargs = append(rargs, "--label", k+"="+val)
			}
			rargs = append(rargs, s.Image)
			rargs = append(rargs, s.Command...)
			if err := vm.RunCmd(rargs, false, c); err != nil {
				return err
			}
			vrec, err := vm.Load(vmName)
			if err != nil {
				return err
			}
			if s.Kernel != "" {
				if kr, err := kernel.Load(s.Kernel); err == nil {
					vrec.Kernel = kr.Path
				} else {
					vrec.Kernel = s.Kernel
				}
			}
			vrec.InitPath = s.InitPath
			vrec.Initrd = s.Initrd
			vrec.Protected = s.Protected
			vrec.Locked = s.Locked
			if len(s.Annotations) > 0 {
				vrec.Annotations = s.Annotations
			}
			if s.EnclaveEnabled {
				vrec.Enclave = &vm.EnclaveConfig{Enabled: true}
			}
			if s.MMDSVersion != "" {
				if vrec.MMDS == nil {
					vrec.MMDS = &vm.MMDSConfig{Enabled: true}
				}
				vrec.MMDS.Version = s.MMDSVersion
				vrec.MMDS.DisableHostGet = s.MMDSDisableHost
			}
			for _, d := range s.Drives {
				vrec.Mounts = append(vrec.Mounts, vm.VMMount{
					DriveID: d.ID, Volume: d.Volume, PathOnHost: d.Path, Dest: d.Mount,
					RO: d.ReadOnly, IOEngine: d.IOEngine, CacheType: d.CacheType,
					NumQueues: d.NumQueues, BlkSize: d.BlkSize, Discard: d.Discard,
					ImageFormat: d.ImageFormat, DmbSizeMiB: d.DmbSizeMiB, PartUUID: d.PartUUID,
				})
			}
			for _, p := range s.Pmem {
				vrec.Pmem = append(vrec.Pmem, vm.VMPmemConfig{
					ID: p.ID, PathOnHost: p.Path, ReadOnly: p.ReadOnly, RootDevice: p.RootDev,
				})
			}
			for _, pt := range s.Passthrough {
				vrec.Passthrough = append(vrec.Passthrough, vm.VMPassthroughConfig{
					ID: pt.ID, Type: pt.Type, HostDevice: pt.HostDevice,
					PCIAddress: pt.PCIAddress, IOMMUGroup: pt.IOMMUGroup,
					MSIVectors: pt.MSIVectors, BarSizeMiB: pt.BarSizeMiB,
				})
			}
			if err := vm.Save(vrec); err != nil {
				return errs.Fail(errs.ExitFailed, "%v", err)
			}
			if err := c.StartVM(vrec, false); err != nil {
				return err
			}
			util.Outf("vm/%s  started", vmName)
		}
		if err := scaleDownReplicas(proj, s, c); err != nil {
			return err
		}
	}
	return nil
}

// scaleDownReplicas removes numbered replicas beyond the desired
// count for one service. Only VMs carrying this project/service
// labels are candidates; the bare service VM is never removed here.
func scaleDownReplicas(proj string, s image.YMLService, c vm.Cmds) error {
	base := serviceVMName(proj, s.Name)
	desired := s.Replicas
	if desired < 1 {
		desired = 1
	}
	var existing []string
	byName := map[string]*vm.KotoVM{}
	for _, v := range vm.List() {
		if v.Labels["com.koto.project"] == proj && v.Labels["com.koto.service"] == s.Name {
			existing = append(existing, v.Name)
			byName[v.Name] = v
		}
	}
	_, remove := vm.ReplicaDelta(base, desired, existing)
	for _, name := range remove {
		v := byName[name]
		if (v.State == "running" || v.State == "paused") && c.ForceKill != nil {
			c.ForceKill(v)
		}
		vm.CleanupVM(v)
		util.Outf("vm/%s  scaled down (replicas: %d)", name, desired)
	}
	return nil
}

// DiffCmd implements koto diff [-f FILE].
func DiffCmd(rest []string, c vm.Cmds) error {
	var file string
	fs := cli.NewFlags()
	fs.Str("f,file", &file)
	args, err := fs.Parse(rest, cli.UsageDiff51Bf)
	if err != nil {
		return err
	}
	if len(args) != 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageDiff51Bf)
	}
	if file == "" {
		for _, cand := range []string{"koto.yml", "koto.yaml"} {
			if util.FileExists(cand) {
				file = cand
				break
			}
		}
	}
	if file == "" {
		return compose.DiffCmd(rest, c)
	}
	y, err := image.LoadKotoYML(file)
	if err != nil {
		return err
	}
	if y.Koto == 0 && len(y.Networks) == 0 && len(y.Images) == 0 && len(y.Kernels) == 0 {
		return compose.DiffCmd([]string{"-f", file}, c)
	}
	return printPlan(y, file)
}

func printPlan(y *image.KotoYML, file string) error {
	proj := projectPrefix(y, file)
	for _, n := range y.Networks {
		action := "create"
		if _, err := network.Load(n.Name); err == nil {
			action = "unchanged"
		}
		util.Outf("network/%s\t%s\t%s", n.Name, action, n.Subnet)
	}
	for _, v := range y.Volumes {
		if v.Name == "" {
			continue
		}
		action := "create"
		if _, err := volume.Load(v.Name); err == nil {
			action = "unchanged"
		}
		util.Outf("volume/%s\t%s\t%s", v.Name, action, v.Size)
	}
	for _, k := range y.Kernels {
		action := "install"
		if _, err := kernel.Load(k.Name); err == nil {
			action = "unchanged"
		}
		util.Outf("kernel/%s\t%s\t%s", k.Name, action, k.Version)
	}
	for _, img := range y.Images {
		action := "build"
		if _, err := image.ResolveImage(img.Name); err == nil {
			action = "rebuild"
		}
		util.Outf("image/%s\t%s\t%s", img.Name, action, img.RootfsFormat)
	}
	for _, s := range y.Services {
		vmName := serviceVMName(proj, s.Name)
		action := "create+start"
		if cur, err := vm.Load(vmName); err == nil {
			action = "existing (" + cur.State + ")"
		}
		util.Outf("vm/%s\t%s\t%s", vmName, action, s.Image)
	}
	return nil
}

// DeleteCmd implements koto delete [-f FILE] [--force].
func DeleteCmd(rest []string, c vm.Cmds) error {
	var file string
	var force bool
	fs := cli.NewFlags()
	fs.Str("f,file", &file)
	fs.Bool("force", &force)
	args, err := fs.Parse(rest, cli.UsageDelete)
	if err != nil {
		return err
	}
	if len(args) != 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageDelete)
	}
	file, err = resolveManifestFile(file)
	if err != nil {
		return err
	}
	y, err := image.LoadKotoYML(file)
	if err != nil {
		return err
	}
	proj := projectPrefix(y, file)
	for _, s := range y.Services {
		var names []string
		for _, v := range vm.List() {
			if v.Labels["com.koto.project"] == proj && v.Labels["com.koto.service"] == s.Name {
				names = append(names, v.Name)
			}
		}
		if len(names) == 0 {
			names = vm.ReplicaNames(serviceVMName(proj, s.Name), s.Replicas)
		}
		for _, vmName := range names {
			if _, err := vm.Load(vmName); err == nil {
				rmArgs := []string{vmName}
				if force {
					rmArgs = append([]string{"-f"}, rmArgs...)
				}
				if err := vm.RmCmd(rmArgs, c); err != nil {
					return err
				}
				util.Outf("vm/%s  deleted", vmName)
			}
		}
	}
	return nil
}

// GetCmd implements koto get <vm|image|volume|network|kernel|snapshot> [NAME].
func GetCmd(rest []string, c vm.Cmds) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageGet)
	}
	kind, args := rest[0], rest[1:]
	switch kind {
	case "vm", "vms":
		if len(args) == 1 && !strings.HasPrefix(args[0], "-") {
			return vm.InspectCmd(args)
		}
		return vm.PSCmd(append([]string{"-a"}, args...))
	case "image", "images":
		if len(args) == 1 && !strings.HasPrefix(args[0], "-") {
			return image.ImageGroup(append([]string{"inspect"}, args...), image.Deps{})
		}
		return image.ImagesCmd(args)
	case "volume", "volumes":
		if len(args) == 1 && !strings.HasPrefix(args[0], "-") {
			return volume.Group(append([]string{"inspect"}, args...), vm.VolumeHooks())
		}
		return volume.Group(append([]string{"ls"}, args...), vm.VolumeHooks())
	case "network", "networks":
		if len(args) == 1 && !strings.HasPrefix(args[0], "-") {
			return network.Group(append([]string{"inspect"}, args...), vm.NetworkHooks())
		}
		return network.Group(append([]string{"ls"}, args...), vm.NetworkHooks())
	case "kernel", "kernels":
		if len(args) == 1 && !strings.HasPrefix(args[0], "-") {
			return kernel.Group(append([]string{"inspect"}, args...))
		}
		return kernel.Group(append([]string{"ls"}, args...))
	case "snapshot", "snapshots":
		if c.Snapshot == nil {
			return errs.Fail(errs.ExitHost, "snapshot command unavailable")
		}
		if len(args) == 1 && !strings.HasPrefix(args[0], "-") {
			return c.Snapshot(append([]string{"inspect"}, args...))
		}
		return c.Snapshot(append([]string{"ls"}, args...))
	default:
		return errs.Fail(errs.ExitUsage, "unknown resource %q (want vm, image, volume, network, kernel, snapshot)", kind)
	}
}

func orderServices(services []image.YMLService) ([]image.YMLService, error) {
	byName := map[string]image.YMLService{}
	for _, s := range services {
		byName[s.Name] = s
	}
	var out []image.YMLService
	visited := map[string]int{}
	var visit func(string) error
	visit = func(name string) error {
		s, ok := byName[name]
		if !ok {
			return errs.Fail(errs.ExitUsage, "depends_on references unknown service %q", name)
		}
		switch visited[name] {
		case 1:
			return errs.Fail(errs.ExitUsage, "depends_on cycle at service %q", name)
		case 2:
			return nil
		}
		visited[name] = 1
		for _, dep := range s.DependsOn {
			if err := visit(dep); err != nil {
				return err
			}
		}
		visited[name] = 2
		out = append(out, s)
		return nil
	}
	for _, s := range services {
		if err := visit(s.Name); err != nil {
			return nil, err
		}
	}
	return out, nil
}
