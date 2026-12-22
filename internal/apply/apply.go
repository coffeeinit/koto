// Package apply implements declarative firecracker.yml (koto: 1) orchestration:
// koto apply -f firecracker.yml, koto diff -f firecracker.yml, koto delete -f firecracker.yml, and koto get.
package apply

import (
	"net"
	"os"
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
	if found := image.FindConfigFile(""); found != "" {
		return found, nil
	}
	return "", errs.Fail(errs.ExitUsage, "no firecracker.yml found in current directory (koto.yml legacy alias also accepted); pass -f FILE")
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
	if err := preflightPaths(y, file); err != nil {
		return err
	}
	warnings, err := preflightConflicts(y, file)
	for _, w := range warnings {
		util.Outf("warning: %s", w)
	}
	if err != nil {
		return err
	}
	if y.Koto == 0 && len(y.Services) == 0 && y.SourceImage == "" && len(y.Images) == 0 {
		// Split example: firecracker.yml (run) + sibling
		// firecracker-build.yml (build). Build first if the image
		// is missing locally instead of failing/pulling.
		if dryRun {
			return printPlan(y, file)
		}
		if err := ensureSplitImages(y, file); err != nil {
			return err
		}
		return compose.Group([]string{"up", "-f", file}, c)
	}
	if dryRun {
		return printPlan(y, file)
	}
	baseDir := filepath.Dir(file)

	// 1. Networks
	for _, n := range y.Networks {
		if n.IPv6CIDR != "" {
			// Parsed but the host network backend is IPv4-only;
			// fail loud instead of silently dropping the field.
			if ip, _, err := net.ParseCIDR(n.IPv6CIDR); err != nil || ip.To4() != nil {
				return errs.Fail(errs.ExitUsage, "network %s: invalid ipv6_cidr %q (want an IPv6 CIDR)", n.Name, n.IPv6CIDR)
			}
			return errs.Fail(errs.ExitUsage, "network %s: ipv6_cidr %q is not supported yet (host networking is IPv4-only); remove ipv6_cidr", n.Name, n.IPv6CIDR)
		}
		if existing, err := network.Load(n.Name); err == nil {
			if len(n.Labels) > 0 {
				existing.Labels = n.Labels
				if err := network.Save(existing); err != nil {
					return errs.Fail(errs.ExitFailed, "network %s labels: %v", n.Name, err)
				}
			}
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
		if len(n.Labels) > 0 {
			// network create has no --label flag; persist labels
			// on the record so labels: is applied, not dropped.
			if rec, err := network.Load(n.Name); err == nil {
				rec.Labels = n.Labels
				if err := network.Save(rec); err != nil {
					return errs.Fail(errs.ExitFailed, "network %s labels: %v", n.Name, err)
				}
			}
		}
		util.Outf("network/%s  created", n.Name)
	}

	// 2. Volumes
	for _, v := range y.Volumes {
		if v.Name == "" {
			continue
		}
		if v.Mount != "" {
			util.Outf("warning: volume %s mount: %s is not auto-attached in koto: 1; attach it from a service volumes: [%s:%s]", v.Name, v.Mount, v.Name, v.Mount)
		}
		if existing, err := volume.Load(v.Name); err == nil {
			// Tiny squashfs packed from an empty seed: repack
			// safely when the seed now has content and no
			// running VM has it attached. ID is preserved.
			seedPath := v.Seed
			if seedPath != "" && !filepath.IsAbs(seedPath) {
				seedPath = filepath.Join(baseDir, seedPath)
			}
			attachedRunning := false
			for _, ev := range vm.List() {
				if ev.State != "starting" && ev.State != "running" && ev.State != "paused" {
					continue
				}
				for _, m := range ev.Mounts {
					if m.Volume == v.Name {
						attachedRunning = true
					}
				}
			}
			if squashfsRecreateNeeded(existing, seedPath, attachedRunning) {
				oldID := existing.ID
				if err := volume.Remove(v.Name); err != nil {
					return err
				}
				if err := volume.Group([]string{"create", "--format", "squashfs", "--seed", seedPath, v.Name}, vm.VolumeHooks()); err != nil {
					return err
				}
				if rec, err := volume.Load(v.Name); err == nil && oldID != "" {
					rec.ID = oldID
					_ = volume.Save(rec)
				}
				util.Outf("volume/%s  recreated (squashfs seed now has content)", v.Name)
				continue
			}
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

	// 3. Kernels (path or url, sha256-verified, arch-checked)
	for _, k := range y.Kernels {
		if err := checkKernelArch(k); err != nil {
			return err
		}
		if existing, err := kernel.Load(k.Name); err == nil {
			if k.SHA256 != "" && !sha256Matches(existing.Digest, k.SHA256) {
				return errs.Fail(errs.ExitFailed, "kernel %s already installed with digest %s, want sha256 %s (remove it first)", k.Name, existing.Digest, k.SHA256)
			}
			util.Outf("kernel/%s  unchanged", k.Name)
		} else {
			src := k.Path
			if src == "" && k.URL != "" {
				downloaded, err := downloadKernel(k)
				if err != nil {
					return err
				}
				defer os.Remove(downloaded)
				src = downloaded
			}
			if src != "" {
				kPath := src
				if !filepath.IsAbs(kPath) {
					kPath = filepath.Join(baseDir, kPath)
				}
				if k.SHA256 != "" {
					if err := verifyFileSHA256(kPath, k.SHA256); err != nil {
						return err
					}
				}
				kargs := []string{"install", k.Name, "--file", kPath}
				if k.Version != "" {
					kargs = append(kargs, "--version", k.Version)
				}
				if err := kernel.Group(kargs); err != nil {
					return err
				}
				util.Outf("kernel/%s  installed", k.Name)
			} else if k.SHA256 != "" || k.Version != "" {
				return errs.Fail(errs.ExitUsage, "kernel %s: sha256/version set but no path: or url: to install from", k.Name)
			}
		}
		if k.Default {
			_ = kernel.Group([]string{"use", k.Name})
		}
	}

	// 4. Images (pure firecracker.yml recipes or OCI convert)
	for _, img := range y.Images {
		// Any recipe/config field beyond a bare from: must go
		// through build (which reads the full recipe); the
		// convert shortcut would silently drop env/cmd/profile/
		// networking/etc.
		hasYMLRecipe := len(img.Packages) > 0 || len(img.Copy) > 0 || len(img.Symlinks) > 0 || len(img.Run) > 0 || len(img.Steps) > 0 ||
			len(img.Env) > 0 || len(img.Cmd) > 0 || len(img.Entrypoint) > 0 || img.User != "" || img.Workdir != "" ||
			img.StopSignal != "" || len(img.Exposed) > 0 || len(img.Args) > 0 || img.Healthcheck != "" ||
			len(img.Volumes) > 0 || len(img.Keep) > 0 || img.Profile != "" || img.NetworkingMode != "" ||
			len(img.AllowOut) > 0 || len(img.AllowIn) > 0 || img.HasFirewall
		if img.From != "" && img.Context == "" && !hasYMLRecipe {
			if _, err := image.ResolveImage(img.Name); err == nil {
				util.Outf("image/%s  unchanged", img.Name)
				continue
			}
			cargs := []string{img.From, "-t", img.Name}
			if img.RootfsFormat != "" {
				cargs = append(cargs, "--rootfs-format", img.RootfsFormat)
			}
			if img.Size != "" {
				cargs = append(cargs, "--size", img.Size)
			}
			if img.SquashfsComp != "" {
				cargs = append(cargs, "--comp", img.SquashfsComp)
			}
			if img.Kernel != "" {
				cargs = append(cargs, "--kernel", img.Kernel)
			}
			for _, lk := range sortedKeys(img.Labels) {
				cargs = append(cargs, "--label", lk+"="+img.Labels[lk])
			}
			for _, strip := range img.Strip {
				cargs = append(cargs, "--strip", strip)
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
		for _, lk := range sortedKeys(img.Labels) {
			bargs = append(bargs, "--label", lk+"="+img.Labels[lk])
		}
		for _, s := range img.Strip {
			bargs = append(bargs, "--strip", s)
		}
		bargs = append(bargs, ctx)
		if err := image.Build(bargs); err != nil {
			return err
		}
	}

	// 4b. Split-example / build: images: build first if missing.
	if err := ensureSplitImages(y, file); err != nil {
		return err
	}

	// 5. Services (ordered by depends_on)
	ordered, err := orderServices(y.Services)
	if err != nil {
		return err
	}
	proj := projectPrefix(y, file)
	// Reserve every static IP before creating anything, so an
	// auto-IP job (migrate) cannot steal a later service's ip:.
	reserved := map[string][]string{}
	for _, s := range y.Services {
		if s.IP != "" && len(s.Networks) > 0 {
			reserved[s.Networks[0]] = append(reserved[s.Networks[0]], s.IP)
		}
	}
	vm.ReserveStaticIPs(reserved)
	defer vm.ReserveStaticIPs(nil)
	// Per-replica volumes: a writable volume shared by replicas
	// gets one volume per replica (queue-data-001...), created
	// from the declared spec. Read-only mounts stay shared.
	if err := ensureReplicaVolumes(y, baseDir); err != nil {
		return err
	}
	applyOne := func(s image.YMLService, vmName string) error {
		if existing, err := vm.Load(vmName); err == nil {
			if existing.State == "running" || existing.State == "paused" {
				util.Outf("vm/%s  running", vmName)
				return nil
			}
			if existing.State == "starting" {
				util.Outf("vm/%s  starting", vmName)
				return nil
			}
			// restart: "no" + exited 0 is a completed one-shot job
			// (migrate/report): re-apply must not rerun it. A
			// nonzero exit still reruns so failures can be retried.
			policy := s.Restart
			if policy == "" {
				policy = existing.Restart
			}
			if policy == "no" && existing.State == "exited" && existing.ExitCode != nil && *existing.ExitCode == 0 {
				util.Outf("vm/%s  exited (0, restart: no) — not rerun", vmName)
				return nil
			}
			if err := c.StartVM(existing, false); err != nil {
				return err
			}
			util.Outf("vm/%s  started", vmName)
			return nil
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
		// Boot args, balloon, memory hotplug, entropy, MMDS,
		// enclave, drives, pmem, passthrough and the whole
		// firecracker: block are hydrated onto the record by
		// vm.ApplyYMLService below — the same helper run -f
		// uses, so apply and run cannot drift.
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
		if s.NetworkingMode != "" {
			rargs = append(rargs, "--networking", s.NetworkingMode)
			for _, ea := range s.EgressAllow {
				rargs = append(rargs, "--allow-out", ea)
			}
			for _, ia := range s.InboundAllow {
				rargs = append(rargs, "--allow-in", ia)
			}
		} else if s.Egress != "" {
			// Legacy egress: spelling; was parsed but dropped.
			rargs = append(rargs, "--egress", s.Egress)
			for _, ea := range s.EgressAllow {
				rargs = append(rargs, "--allow-out", ea)
			}
			for _, ia := range s.InboundAllow {
				rargs = append(rargs, "--allow-in", ia)
			}
		}
		for _, ed := range s.EgressDeny {
			rargs = append(rargs, "--egress-deny", ed)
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
			for _, extra := range s.Networks[1:] {
				rargs = append(rargs, "--extra-network", extra)
			}
		}
		if s.IP != "" {
			rargs = append(rargs, "--ip", s.IP)
		}
		for _, p := range s.Ports {
			rargs = append(rargs, "-p", p)
		}
		for _, vol := range s.Volumes {
			rargs = append(rargs, "-v", replicaVolumeMount(y, s, vmName, proj, vol))
		}
		for _, tmp := range s.Tmpfs {
			rargs = append(rargs, "--tmpfs", tmp)
		}
		mergedEnv := map[string]string{}
		// env_file: was parsed but never read in apply.
		// Precedence: env_file < top env: < service env:.
		fileEnv, err := readEnvFiles(baseDir, s.EnvFile)
		if err != nil {
			return err
		}
		for k, val := range fileEnv {
			mergedEnv[k] = val
		}
		for k, val := range y.Env {
			mergedEnv[k] = val
		}
		envKeys := make([]string, 0, len(mergedEnv)+len(s.Env))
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
		for _, lk := range sortedKeys(s.Labels) {
			rargs = append(rargs, "--label", lk+"="+s.Labels[lk])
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
		if err := vm.ApplyYMLService(vrec, s, vm.YMLHydrateOpts{CreateJailerIfEnabled: true}); err != nil {
			return err
		}
		if err := vm.Save(vrec); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		vm.SyncJailerSpec(vrec.Name, vrec.Jailer)
		if err := c.StartVM(vrec, false); err != nil {
			return err
		}
		util.Outf("vm/%s  started", vmName)
		return nil
	}
	var failures []string
	failed := map[string]bool{}
	for _, s := range ordered {
		var badDeps []string
		for _, dep := range s.DependsOn {
			if failed[dep] {
				badDeps = append(badDeps, dep)
			}
		}
		if len(badDeps) > 0 {
			// Never start a dependent on a failed dependency;
			// independent services still continue.
			util.Outf("service/%s  SKIPPED (depends_on failed: %s)", s.Name, strings.Join(badDeps, ", "))
			failures = append(failures, s.Name+" skipped (depends_on failed: "+strings.Join(badDeps, ", ")+")")
			failed[s.Name] = true
			continue
		}
		// Scale down first: extra numbered replicas (queue
		// 3 -> 1) must release their volume/IP before the
		// desired set starts, not after it.
		if err := scaleDownReplicas(proj, s, c); err != nil {
			failures = append(failures, s.Name+" scale-down: "+err.Error())
			failed[s.Name] = true
			continue
		}
		svcFailed := false
		for _, vmName := range vm.ReplicaNames(serviceVMName(proj, s.Name), s.Replicas) {
			if err := applyOne(s, vmName); err != nil {
				util.Outf("vm/%s  FAILED: %v (continuing other services; koto logs %s)", vmName, err, vmName)
				failures = append(failures, vmName+": "+err.Error())
				svcFailed = true
			}
		}
		if svcFailed {
			failed[s.Name] = true
		}
	}
	if len(failures) > 0 {
		return errs.Fail(errs.ExitFailed, "apply: %d service(s) failed: %s", len(failures), strings.Join(failures, "; "))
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
		if (v.State == "starting" || v.State == "running" || v.State == "paused") && c.ForceKill != nil {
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
		file = image.FindConfigFile("")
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
	if bf := siblingBuildFile(file); bf != "" {
		for _, ref := range wantedImages(y) {
			if _, err := image.ResolveImage(ref); err != nil && buildFileDefinesImage(bf, ref) {
				util.Outf("image/%s\tbuild\tfrom %s (missing locally)", ref, filepath.Base(bf))
			}
		}
	}
	// Per-replica volumes the real apply would create.
	seenGen := map[string]bool{}
	for _, s := range y.Services {
		if s.Replicas <= 1 {
			continue
		}
		for _, mount := range s.Volumes {
			src, _, ro := parseVolumeMount(mount)
			declared := false
			for _, v := range y.Volumes {
				if v.Name == src && !v.ReadOnly {
					declared = true
				}
			}
			if src == "" || ro || !declared {
				continue
			}
			for i := 1; i <= s.Replicas; i++ {
				name := replicaVolumeName(src, i)
				if seenGen[name] {
					continue
				}
				seenGen[name] = true
				action := "create (per-replica)"
				if _, err := volume.Load(name); err == nil {
					action = "unchanged (per-replica)"
				}
				util.Outf("volume/%s\t%s\tservice %s", name, action, s.Name)
			}
		}
	}
	for _, s := range y.Services {
		for _, vmName := range vm.ReplicaNames(serviceVMName(proj, s.Name), s.Replicas) {
			action := "create+start"
			if cur, err := vm.Load(vmName); err == nil {
				action = "existing (" + cur.State + ")"
			}
			util.Outf("vm/%s\t%s\t%s", vmName, action, s.Image)
		}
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
	var known []string
	for _, s := range services {
		if _, dup := byName[s.Name]; !dup {
			known = append(known, s.Name)
		}
		byName[s.Name] = s
	}
	sort.Strings(known)
	var out []image.YMLService
	visited := map[string]int{}
	var stack []string
	var visit func(name, referrer string) error
	visit = func(name, referrer string) error {
		s, ok := byName[name]
		if !ok {
			return errs.Fail(errs.ExitUsage, "service %s depends_on unknown service %q (known services: %s)",
				referrer, name, strings.Join(known, ", "))
		}
		switch visited[name] {
		case 1:
			// Print the actual cycle: a -> b -> a.
			start := 0
			for i, n := range stack {
				if n == name {
					start = i
					break
				}
			}
			cycle := append(append([]string{}, stack[start:]...), name)
			return errs.Fail(errs.ExitUsage, "depends_on cycle: %s", strings.Join(cycle, " -> "))
		case 2:
			return nil
		}
		visited[name] = 1
		stack = append(stack, name)
		for _, dep := range s.DependsOn {
			if dep == "" {
				// Map form (depends_on: {db: {condition: ...}})
				// parses to an empty entry in the koto: 1 schema;
				// conditions are compose-only.
				return errs.Fail(errs.ExitUsage, "service %s: depends_on map form is not supported in firecracker.yml apply; use the list form depends_on: [db] (condition: is compose-only)", name)
			}
			if err := visit(dep, name); err != nil {
				return err
			}
		}
		stack = stack[:len(stack)-1]
		visited[name] = 2
		out = append(out, s)
		return nil
	}
	for _, s := range services {
		if err := visit(s.Name, s.Name); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// replicaVolumeMount rewrites a writable named-volume mount of a
// replicated service to its per-replica volume (queue-data ->
// queue-data-001). Read-only and host-path mounts stay shared.
func replicaVolumeMount(y *image.KotoYML, s image.YMLService, vmName, proj, mount string) string {
	if s.Replicas <= 1 {
		return mount
	}
	idx, ok := vm.ReplicaIndex(serviceVMName(proj, s.Name), vmName)
	if !ok {
		return mount
	}
	parts := strings.Split(mount, ":")
	if len(parts) < 2 || (len(parts) == 3 && parts[2] == "ro") {
		return mount
	}
	for _, v := range y.Volumes {
		if v.Name == parts[0] && !v.ReadOnly {
			parts[0] = replicaVolumeName(parts[0], idx)
			return strings.Join(parts, ":")
		}
	}
	return mount
}

func replicaVolumeName(name string, idx int) string {
	return name + "-" + pad3(idx)
}

func pad3(n int) string {
	s := strconv.Itoa(n)
	for len(s) < 3 {
		s = "0" + s
	}
	return s
}

// ensureReplicaVolumes creates per-replica volumes for writable
// named volumes mounted by replicated services.
func ensureReplicaVolumes(y *image.KotoYML, baseDir string) error {
	specs := map[string]image.YMLVolume{}
	for _, v := range y.Volumes {
		specs[v.Name] = v
	}
	for _, s := range y.Services {
		if s.Replicas <= 1 {
			continue
		}
		for _, mount := range s.Volumes {
			parts := strings.Split(mount, ":")
			if len(parts) < 2 || (len(parts) == 3 && parts[2] == "ro") {
				continue
			}
			spec, ok := specs[parts[0]]
			if !ok || spec.ReadOnly {
				continue
			}
			for i := 1; i <= s.Replicas; i++ {
				name := replicaVolumeName(parts[0], i)
				if _, err := volume.Load(name); err == nil {
					continue
				}
				vargs := []string{"create"}
				if spec.Size != "" {
					vargs = append(vargs, "--size", spec.Size)
				}
				if spec.Format != "" {
					vargs = append(vargs, "--format", spec.Format)
				}
				if spec.Seed != "" {
					seedPath := spec.Seed
					if !filepath.IsAbs(seedPath) {
						seedPath = filepath.Join(baseDir, seedPath)
					}
					vargs = append(vargs, "--seed", seedPath)
				}
				vargs = append(vargs, name)
				if err := volume.Group(vargs, vm.VolumeHooks()); err != nil {
					return err
				}
				util.Outf("volume/%s  created (per-replica)", name)
			}
		}
	}
	return nil
}
