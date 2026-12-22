// Package supervisor starts, supervises and stops microVMs.
// Each running VM has one supervisor process. It owns the Firecracker process
// and applies the restart policy.
package supervisor

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/coffeeinit/koto/internal/agentproto"
	"github.com/coffeeinit/koto/internal/bootcfg"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/security"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

// guestCID is the vsock context id of the guest.
const guestCID = 3

// jailerTapOwner returns the uid/gid that must own the VM tap devices:
// the jailer uid/gid in jailer mode, so jailed Firecracker can open the
// tap (TUNSETIFF on a root-owned tap fails with EPERM). Resolution
// mirrors Supervise: an enabled sidecar spec, overridden by an enabled
// record spec; uid/gid default to 1000 like BuildJailerArgs. Unjailed
// VMs return 0, 0 and keep root-owned taps.
func jailerTapOwner(v *vm.KotoVM) (uid, gid int) {
	var spec jailer.Spec
	if loaded, err := jailer.LoadSpec(v.Name); err == nil && loaded.Enabled {
		spec = loaded
	}
	if v.Jailer != nil && v.Jailer.Enabled {
		spec = *v.Jailer
	}
	if !spec.Enabled {
		return 0, 0
	}
	uid, gid = spec.UID, spec.GID
	if uid <= 0 {
		uid = 1000
	}
	if gid <= 0 {
		gid = 1000
	}
	return uid, gid
}

// StartVM starts a VM. With foreground set, it runs the supervisor in this process.
// Otherwise it starts a detached supervisor process.
func StartVM(v *vm.KotoVM, foreground bool) error {
	if v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "vm %s is already running", v.Name)
	}
	img, err := image.ResolveImage(v.Image)
	if err != nil {
		return err
	}
	if err := util.RequireRoot("starting a vm"); err != nil {
		return err
	}
	for _, t := range []string{"firecracker", "ip", "nft", "mkfs.ext4"} {
		if _, err := util.LookTool(t); err != nil {
			return err
		}
	}
	kernel := vm.KernelPathFor(v)
	if !util.FileExists(kernel) {
		return errs.Fail(errs.ExitHost, "no guest kernel at %s; install one with koto kernel install NAME --file vmlinux", kernel)
	}
	if !util.FileExists(img.Rootfs()) {
		return errs.Fail(errs.ExitHost, "rootfs missing for image %s", v.Image)
	}
	if v.RootfsFormat != "" && img.RootfsFormat != "" && v.RootfsFormat != img.RootfsFormat {
		return errs.Fail(errs.ExitFailed, "vm %s expects a %s rootfs (preset %s) but image %s is %s",
			v.Name, v.RootfsFormat, v.Preset, v.Image, img.RootfsFormat)
	}
	for _, m := range v.Mounts {
		if m.Volume == "" {
			continue
		}
		for _, other := range vm.VolumeAttachments(m.Volume) {
			if other.Name != v.Name && (other.State == "running" || other.State == "paused") {
				return errs.Fail(errs.ExitFailed, "volume %s is already attached to running vm %s (ext4 is single-writer)", m.Volume, other.Name)
			}
		}
	}
	if v.Network != "none" {
		var n *network.Network
		if v.Network == errs.DefaultNetworkName {
			n, err = network.EnsureDefault()
		} else {
			n, err = network.Load(v.Network)
		}
		if err != nil {
			return err
		}
		effNet := effectiveVMNetwork(v, n)
		if err := network.HostSetup(effNet); err != nil {
			return err
		}
		// Per-VM firewall, rebuilt on every start (reboot-safe), plus
		// network firewall chain re-apply. Siblings cannot rewrite it.
		// Effective policy = host-operator override if present, else
		// the baked image baseline on the record; koto.yml edits
		// after create are never read here.
		pol := vm.VMFirewallPolicyFor(v, n)
		if err := network.ApplyVMFirewall(pol); err != nil {
			return err
		}
		_ = network.ApplyFirewall(n)
		if entries, verr := network.ValidateAllowEntries(pol.AllowOut); verr == nil && network.HasDomainEntries(entries) {
			ensureDNSFilterDaemon()
		}
		tapUID, tapGID := jailerTapOwner(v)
		if err := network.VMNetUp(v.TapName(), n.Bridge, tapUID, tapGID); err != nil {
			return err
		}
		for _, e := range v.ExtraInterfaces {
			if e.Network == "" || e.HostDev == "" {
				continue
			}
			en, err := network.Load(e.Network)
			if err != nil {
				return err
			}
			if err := network.HostSetup(effectiveVMNetwork(v, en)); err != nil {
				return err
			}
			if err := network.VMNetUp(e.HostDev, en.Bridge, tapUID, tapGID); err != nil {
				return err
			}
		}
		ports, err := network.PortsUp(v.Ports, v.IP, n)
		if err != nil {
			return err
		}
		v.Ports = ports
	}
	v.State = "created"
	v.StopRequested = false
	v.ExitCode = nil

	if err := vm.Save(v); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	if foreground {
		return Supervise(v.Name, "", true)
	}
	log, err := os.OpenFile(vm.SupLogPath(v.Name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer log.Close()
	cmd := exec.Command(util.SelfPath(), "supervisor", v.Name)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return errs.Fail(errs.ExitHost, "cannot start supervisor: %v", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// bootArgsFor builds the kernel command line for one VM.
func bootArgsFor(v *vm.KotoVM, img *image.Image) (string, error) {
	ipArg := ""
	if v.Network != "none" && v.IP != "" {
		n, err := network.Load(v.Network)
		if err == nil {
			_, ipnet, perr := net.ParseCIDR(n.Subnet)
			if perr == nil {
				ipArg = bootcfg.IPArg(v.IP, n.Gateway, net.IP(ipnet.Mask).String(), v.Hostname)
			}
		}
	}
	fstype := "squashfs"
	if strings.HasSuffix(img.Rootfs(), ".ext4") {
		fstype = "ext4"
	}
	return bootcfg.BuildBootArgs(bootcfg.BootArgsOptions{
		Extra:      v.BootArgs,
		IPArg:      ipArg,
		PCIEnabled: v.PCIeHotplugPorts > 0 || len(v.Passthrough) > 0,
		InitPath:   v.InitPath,
		RootFSType: fstype,
	}), nil
}

// vmRootfsPath: squashfs images are shared read-only. An ext4 image
// is writable, so each VM gets its own reflink/sparse copy in its VM
// dir on first start: writes survive restart, are deleted with the VM
// (rm/recreate starts fresh), and never pollute the shared image or
// other VMs. Persistent data belongs on an ext4 volume.
func vmRootfsPath(v *vm.KotoVM, img *image.Image) (string, error) {
	if img.RootfsFormat != "ext4" {
		return img.Rootfs(), nil
	}
	dst := filepath.Join(vm.Dir(v.Name), "rootfs.ext4")
	if util.FileExists(dst) {
		return dst, growExt4ToDiskSize(v, dst)
	}
	if err := os.MkdirAll(vm.Dir(v.Name), 0o700); err != nil {
		return "", err
	}
	if err := util.CloneFile(img.Rootfs(), dst, 0o644); err != nil {
		return "", errs.Fail(errs.ExitFailed, "copy ext4 rootfs for vm %s: %v", v.Name, err)
	}
	return dst, growExt4ToDiskSize(v, dst)
}

// ensureVMOverlay creates (once) the per-VM overlay ext4 disk.
func ensureVMOverlay(v *vm.KotoVM) (string, error) {
	dst := filepath.Join(vm.Dir(v.Name), "overlay.ext4")
	if util.FileExists(dst) {
		return dst, growExt4ToDiskSize(v, dst)
	}
	if err := os.MkdirAll(vm.Dir(v.Name), 0o700); err != nil {
		return "", err
	}
	if _, err := util.LookTool("mkfs.ext4"); err != nil {
		return "", err
	}
	// 2GiB apparent, sparse: DBs in overlay need real room.
	sizeArg := "2048M"
	if v.DiskSize != "" {
		if n, perr := util.ParseSize(v.DiskSize); perr == nil && n > 0 {
			sizeArg = fmt.Sprintf("%d", n/1024) + "K"
		}
	}
	if err := util.RunTool("mkfs.ext4", "-q", "-F", dst, sizeArg); err != nil {
		return "", errs.Fail(errs.ExitFailed, "create overlay disk for vm %s: %v", v.Name, err)
	}
	_ = os.Chmod(dst, 0o644) // jailer uid gets ownership at stage time
	return dst, nil
}

// buildDrives prepares the config drive and the drive list for one VM.
func buildDrives(v *vm.KotoVM, img *image.Image) ([]bootcfg.FCDrive, error) {
	user := img.Config.User
	if v.User != "" {
		user = v.User
	}
	workdir := img.Config.WorkingDir
	if v.WorkingDir != "" {
		workdir = v.WorkingDir
	}
	stopSig := img.Config.StopSignal
	if v.StopSignal != "" {
		stopSig = v.StopSignal
	}
	imgCopy := *img
	if len(v.Entrypoint) > 0 {
		imgCopy.Config.Entrypoint = v.Entrypoint
	}
	var dnsServers []string
	disableDNS := false
	if v.Network == "none" {
		disableDNS = len(v.DNS) == 0
		dnsServers = v.DNS
	} else if n, err := network.Load(v.Network); err == nil {
		eff := effectiveVMNetwork(v, n)
		entries, _ := network.ValidateAllowEntries(vm.VMFirewallPolicyFor(v, n).AllowOut)
		if network.HasDomainEntries(entries) {
			// Guest DNS forced to the host-side filter on the gateway.
			dnsServers = []string{n.Gateway}
		} else if len(v.DNS) > 0 {
			dnsServers = v.DNS
		} else if len(eff.DNS) > 0 {
			dnsServers = eff.DNS
		} else if network.EffectiveOutbound(eff) != "nat" {
			disableDNS = true
		}
	} else {
		dnsServers = v.DNS
	}
	rootfsPath, err := vmRootfsPath(v, img)
	if err != nil {
		return nil, err
	}
	in := bootcfg.ConfigInput{
		Hostname:        v.Hostname,
		Command:         image.MergeCommand(&imgCopy, v.Command),
		User:            user,
		WorkingDir:      workdir,
		Env:             v.Env,
		DNS:             dnsServers,
		DisableDNS:      disableDNS,
		StopSignal:      stopSig,
		KeepAlive:       !v.AutoRemove,
		RootfsPath:      rootfsPath,
		RootfsFormat:    img.RootfsFormat,
		RootReadWrite:   img.RootfsFormat == "ext4",
		ConfigDrivePath: vm.ConfigDrive(v.Name),
		SeedDir:         filepath.Join(vm.Dir(v.Name), "config-seed"),
		RootRateLimiter: v.RootRateLimiter,
		Interfaces:      guestInterfaces(v),
	}
	for i, m := range v.Mounts {
		fsType := m.FSType
		mi := bootcfg.MountInput{
			DriveID:     m.DriveID,
			Volume:      m.Volume,
			Dest:        m.Dest,
			FSType:      fsType,
			RO:          m.RO,
			IOEngine:    m.IOEngine,
			CacheType:   m.CacheType,
			NumQueues:   m.NumQueues,
			BlkSize:     m.BlkSize,
			Discard:     m.Discard,
			ImageFormat: m.ImageFormat,
			DmbSizeMiB:  m.DmbSizeMiB,
			PartUUID:    m.PartUUID,
			RateLimiter: m.RateLimiter,
			Topology:    m.Topology,
			IsRoot:      m.IsRoot,
			Socket:      m.Socket,
		}
		if m.Socket != "" {
			// vhost-user drive: no backing file to stage or pack.
		} else if m.Volume != "" {
			if vol, verr := volume.Load(m.Volume); verr == nil {
				if mi.FSType == "" {
					mi.FSType = vol.EffectiveFormat()
				}
				if vol.ReadOnly || mi.FSType == "squashfs" {
					mi.RO = true
				}
			}
			mi.VolumePath = volume.Path(m.Volume)
		} else if m.PathOnHost != "" {
			mi.VolumePath = m.PathOnHost
		} else {
			mi.HostPath = m.HostPath
			mi.ScratchPath = filepath.Join(vm.Dir(v.Name), fmt.Sprintf("host-%d.ext4", i))
		}
		in.Mounts = append(in.Mounts, mi)
	}
	if v.WritableOverlay != "" {
		in.WritableOverlayPath = volume.Path(v.WritableOverlay)
	} else if img.RootfsFormat != "ext4" {
		// Docker-container semantics: squashfs writable layer lives
		// on a per-VM ext4 disk, so writes survive restart and are
		// deleted with the VM. (Tmpfs upper lost DB data on every
		// restart.) --writable-overlay VOLUME overrides for data
		// that must survive vm rm.
		overlayPath, err := ensureVMOverlay(v)
		if err != nil {
			return nil, err
		}
		in.WritableOverlayPath = overlayPath
	}
	for _, t := range v.Tmpfs {
		in.Tmpfs = append(in.Tmpfs, bootcfg.TmpfsInput{Path: t.Path, SizeBytes: t.SizeBytes, Mode: t.Mode})
	}
	return bootcfg.BuildConfigDrive(in)
}

func guestInterfaces(v *vm.KotoVM) []agentproto.GuestInterface {
	var out []agentproto.GuestInterface
	for _, e := range v.ExtraInterfaces {
		if e.IP != "" {
			out = append(out, agentproto.GuestInterface{Name: e.ID, IP: e.IP, Prefix: e.Prefix})
		}
	}
	return out
}

// Supervise owns one VM: it launches Firecracker, records state, applies the
// restart policy and (with --rm) cleans up on exit. It runs detached when
// started by StartVM, or inline for a foreground run.
func Supervise(name, restoreLabel string, foreground bool) error {
	v, err := vm.Load(name)
	if err != nil {
		return err
	}
	img, err := image.ResolveImage(v.Image)
	if err != nil {
		return err
	}
	fcPath, err := util.LookTool("firecracker")
	if err != nil {
		return err
	}
	v.PID = os.Getpid()
	_ = vm.Save(v)

	sigCh := make(chan os.Signal, 1)
	notifySignals(sigCh)
	go func() {
		<-sigCh
		cur, err := vm.ReadRecord(name)
		if err != nil {
			return
		}
		cur.StopRequested = true
		_ = vm.Save(cur)
		sig := cur.StopSignal
		if sig == "" {
			sig = img.Config.StopSignal
		}
		if sig == "" {
			sig = "SIGTERM"
		}
		_ = guestSignal(cur, sig)
		waitSec := cur.StopTimeout
		if waitSec <= 0 {
			waitSec = 10
		}
		time.AfterFunc(time.Duration(waitSec)*time.Second, func() { KillProcess(cur) })
	}()

	if v.TTLSeconds > 0 {
		ttl := time.Duration(v.TTLSeconds) * time.Second
		time.AfterFunc(ttl, func() {
			cur, err := vm.ReadRecord(name)
			if err != nil {
				return
			}
			cur.StopRequested = true
			_ = vm.Save(cur)
			KillProcess(cur)
		})
	}
	for {
		v, err = vm.Load(name)
		if err != nil {
			return err
		}
		v.PID = os.Getpid()
		v.StopRequested = false
		_ = vm.Save(v)
		_ = os.Remove(vm.APIPath(name))
		_ = os.Remove(vm.VsockPathOf(v))
		rotateConsoleLog(v)
		var consoleOffset int64
		if st, err := os.Stat(vm.ConsolePath(name)); err == nil {
			consoleOffset = st.Size()
		}
		console, err := os.OpenFile(vm.ConsolePath(name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		pr, pw := io.Pipe()
		copyDone := make(chan struct{})
		go func() { timestampCopy(pr, console); close(copyDone) }()
		seccompArgs, seccompFile, serr := security.BuildSeccompArgs(vm.Dir(v.Name), v.SeccompMode, v.SeccompFilter)
		if serr != nil {
			pw.Close()
			<-copyDone
			console.Close()
			return serr
		}
		// Firecracker process flags stored by `koto firecracker start`.
		fcOpts := v.Firecracker
		if verr := fcOpts.Validate(); verr != nil {
			pw.Close()
			<-copyDone
			console.Close()
			return verr
		}
		if restoreLabel != "" && fcOpts != nil && fcOpts.ConfigFile != "" {
			pw.Close()
			<-copyDone
			console.Close()
			return errs.Fail(errs.ExitUsage,
				"vm %s has a stored --config-file; snapshot restore configures Firecracker over the API instead — clear it with: koto firecracker start %s --config-file= --no-api=false", name, name)
		}

		// Metrics file: koto owns $KOTO_HOME/vms/<name>/metrics.json;
		// bootFresh configures it via PUT /metrics before InstanceStart.
		if merr := vm.PrepareMetricsFile(name); merr != nil {
			pw.Close()
			<-copyDone
			console.Close()
			return merr
		}

		// Pre-build drives so any staged paths exist if launching inside Firecracker jailer chroot
		drives, derr := buildDrives(v, img)
		if derr != nil {
			pw.Close()
			<-copyDone
			console.Close()
			return derr
		}

		var jailSpec jailer.Spec
		if loadedSpec, lerr := jailer.LoadSpec(v.Name); lerr == nil && loadedSpec.Enabled {
			jailSpec = loadedSpec
		}
		if v.Jailer != nil && v.Jailer.Enabled {
			jailSpec = *v.Jailer
		}

		var proc *exec.Cmd
		var chrootMap map[string]string
		if jailSpec.Enabled && fcOpts != nil &&
			(fcOpts.APISock != "" || fcOpts.ConfigFile != "" || fcOpts.LogPath != "" ||
				fcOpts.MetricsPath != "" || fcOpts.NoAPI || fcOpts.Metadata != "") {
			pw.Close()
			<-copyDone
			console.Close()
			return errs.Fail(errs.ExitUsage,
				"vm %s uses the jailer: stored --api-sock/--config-file/--log-path/--metrics-path/--no-api/--metadata name host paths Firecracker cannot see inside its chroot; clear them or disable the jailer", name)
		}
		if jailSpec.Enabled {
			jailerBin, jerr := util.LookTool("jailer")
			if jerr != nil {
				pw.Close()
				<-copyDone
				console.Close()
				return jerr
			}
			chrootRoot := jailer.ChrootRoot(jailSpec, v.Name)
			_ = os.MkdirAll(filepath.Join(chrootRoot, "run"), 0o700)
			toStage := []string{vm.KernelPathFor(v), v.Initrd}
			for _, d := range drives {
				toStage = append(toStage, d.Path)
			}
			for _, p := range v.Pmem {
				toStage = append(toStage, p.PathOnHost)
			}
			if seccompFile != "" && strings.HasSuffix(strings.ToLower(seccompFile), ".bpf") {
				toStage = append(toStage, seccompFile)
			}
			_ = jailer.CleanStaleChroot(chrootRoot)
			chrootMap, err = jailer.StageIntoChrootFor(chrootRoot, toStage, jailSpec.UID, jailSpec.GID)
			if err != nil {
				pw.Close()
				<-copyDone
				console.Close()
				return err
			}
			// Translate host seccomp BPF path inside chroot when needed
			jailedSecArgs := append([]string{}, seccompArgs...)
			if len(jailedSecArgs) == 2 && jailedSecArgs[0] == "--seccomp-filter" {
				if rel, ok := chrootMap[jailedSecArgs[1]]; ok {
					jailedSecArgs[1] = rel
				}
			}
			_ = os.Symlink(filepath.Join(chrootRoot, "run", "api.sock"), vm.APIPath(name))
			_ = os.Symlink(filepath.Join(chrootRoot, "run", "vsock.sock"), vm.VsockPathOf(v))
			// Metrics: Firecracker (as the jailer uid/gid) appends to
			// /run/metrics.json inside the chroot; the VM metrics path
			// symlinks to it so `koto vm metrics` reads the same file.
			jailedMetrics := filepath.Join(chrootRoot, "run", "metrics.json")
			if mf, merr := os.OpenFile(jailedMetrics, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); merr == nil {
				mf.Close()
				if jailSpec.UID > 0 || jailSpec.GID > 0 {
					_ = os.Chown(jailedMetrics, jailSpec.UID, jailSpec.GID)
				}
				_ = os.Remove(vm.MetricsPath(name))
				_ = os.Symlink(jailedMetrics, vm.MetricsPath(name))
				if custom := vm.MetricsPathOf(v); custom != vm.MetricsPath(name) {
					_ = os.MkdirAll(filepath.Dir(custom), 0o700)
					_ = os.Remove(custom)
					_ = os.Symlink(jailedMetrics, custom)
				}
			}
			// Logger likewise: Firecracker writes /run/firecracker.log
			// in the chroot; the configured log_path symlinks to it.
			if v.Logger != nil {
				jailedLog := filepath.Join(chrootRoot, "run", "firecracker.log")
				if lf, lerr := os.OpenFile(jailedLog, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); lerr == nil {
					lf.Close()
					if jailSpec.UID > 0 || jailSpec.GID > 0 {
						_ = os.Chown(jailedLog, jailSpec.UID, jailSpec.GID)
					}
					logPath := vm.LoggerOf(v).LogPath
					_ = os.MkdirAll(filepath.Dir(logPath), 0o700)
					_ = os.Remove(logPath)
					_ = os.Symlink(jailedLog, logPath)
				}
			}
			jArgs := jailer.BuildJailerArgs(fcPath, v.Name, "/run/api.sock", jailSpec, fcOpts.ArgsExtra(jailedSecArgs))
			proc = exec.Command(jailerBin, jArgs...)
		} else {
			if fcOpts != nil && fcOpts.APISock != "" && fcOpts.APISock != vm.APIPath(name) {
				// Firecracker binds the custom socket; symlink Koto's
				// canonical path to it so every API client keeps working.
				// Validate already refused a non-socket file there; a stale
				// socket from a previous run is safe to remove.
				if st, serr := os.Stat(fcOpts.APISock); serr == nil && st.Mode()&os.ModeSocket != 0 {
					_ = os.Remove(fcOpts.APISock)
				}
				_ = os.Symlink(fcOpts.APISock, vm.APIPath(name))
			}
			proc = exec.Command(fcPath, fcOpts.Args(vm.APIPath(name), seccompArgs)...)
		}

		proc.Stdout, proc.Stderr = pw, pw
		if err := proc.Start(); err != nil {
			pw.Close()
			<-copyDone
			console.Close()
			return errs.Fail(errs.ExitHost, "firecracker: %v", err)
		}
		v.FCPID = proc.Process.Pid
		_ = vm.Save(v)
		client := fc.NewClient(vm.APIPath(name))
		err = nil
		if fcOpts == nil || !fcOpts.NoAPI {
			err = client.WaitReady(5 * time.Second)
		}
		if err == nil {
			switch {
			case restoreLabel != "":
				err = loadSnapshotWithOpts(client, name, restoreLabel)
				restoreLabel = ""
			case fcOpts != nil && fcOpts.ConfigFile != "":
				// Firecracker configured and started the VM from the
				// config file; sending Koto's own configuration (and a
				// second InstanceStart) would be rejected.
			default:
				err = bootFresh(client, v, img, drives, chrootMap)
			}
		}
		if err != nil {
			_ = proc.Process.Kill()
			_ = proc.Wait()
			pw.Close()
			<-copyDone
			console.Close()
			v.State = "exited"
			c := 1
			v.ExitCode = &c
			v.FinishedAt = util.NowStamp()
			_ = vm.Save(v)
			return err
		}
		v.State = "running"
		v.StartedAt = util.NowStamp()
		v.FinishedAt = ""
		v.ExitCode = nil
		_ = vm.Save(v)
		state.EmitEvent("vm", name, "start", "")
		var tailDone chan struct{}
		if foreground {
			tailDone = make(chan struct{})
			go tailConsoleToStdout(vm.ConsolePath(name), consoleOffset, tailDone)
		}
		_ = proc.Wait()
		pw.Close()
		<-copyDone
		console.Close()
		if foreground {
			close(tailDone)
			time.Sleep(250 * time.Millisecond)
		}
		code := consoleExitCodeFrom(vm.ConsolePath(name), consoleOffset)
		stopRequested := false
		if disk, err := vm.ReadRecord(name); err == nil {
			stopRequested = disk.StopRequested
		}
		v.FCPID = 0
		v.ExitCode = &code
		v.FinishedAt = util.NowStamp()
		v.StopRequested = stopRequested
		restart := false
		if !stopRequested {
			switch v.Restart {
			case "always":
				restart = true
			case "on-failure":
				restart = code != 0
			}
		}
		if restart {
			v.State = "created"
			_ = vm.Save(v)
			state.EmitEvent("vm", name, "restart", fmt.Sprintf("exit %d", code))
			time.Sleep(1 * time.Second)
			continue
		}
		v.State = "exited"
		_ = vm.Save(v)
		state.EmitEvent("vm", name, "exit", fmt.Sprintf("code=%d", code))
		if v.AutoRemove {
			vm.CleanupVM(v)
		}
		if foreground && code != 0 {
			return errs.ExitError{Code: code}
		}
		return nil
	}
}

func loadSnapshotWithOpts(client *fc.Client, name, restoreLabel string) error {
	snap := vm.SnapDir(name, restoreLabel)
	params := fc.SnapshotLoadParams{
		SnapshotPath: filepath.Join(snap, "vmstate"),
		MemBackend: &fc.MemBackend{
			BackendType: "File",
			BackendPath: filepath.Join(snap, "mem"),
		},
		ResumeVM: true,
	}
	optsPath := filepath.Join(vm.Dir(name), "restore-opts.json")
	if util.FileExists(optsPath) {
		var saved fc.SnapshotLoadParams
		if err := util.ReadJSON(optsPath, &saved); err == nil {
			if saved.SnapshotPath != "" {
				params = saved
			}
		}
		_ = os.Remove(optsPath)
	}
	return client.LoadSnapshot(params)
}

// bootFresh configures a new Firecracker v1.19.0 VM and starts it.
func bootFresh(client *fc.Client, v *vm.KotoVM, img *image.Image, drives []bootcfg.FCDrive, chrootMap map[string]string) error {
	mapPath := func(hostPath string) string {
		if chrootMap == nil || hostPath == "" {
			return hostPath
		}
		if rel, ok := chrootMap[hostPath]; ok {
			return rel
		}
		return hostPath
	}
	if v.Logger != nil {
		logger := vm.LoggerOf(v)
		logPath := logger.LogPath
		if chrootMap != nil {
			logPath = "/run/firecracker.log"
		}
		if err := client.PutLogger(fc.Logger{
			LogPath: logPath, Level: logger.Level, ShowLevel: logger.ShowLevel,
			ShowLogOrigin: logger.ShowLogOrigin, Module: logger.Module,
		}); err != nil {
			return err
		}
	}
	var memBackend *fc.MemBackend
	if v.MemBackendType != "" {
		if v.MemBackendType != "SharedMemfd" {
			return errs.Fail(errs.ExitUsage, "vm %s mem_backend %q: machine-config accepts SharedMemfd only; unset it with: koto vm machine-config set %s --mem-backend=", v.Name, v.MemBackendType, v.Name)
		}
		memBackend = &fc.MemBackend{BackendType: v.MemBackendType, BackendPath: v.MemBackendPath}
	}
	if err := client.PutMachineConfig(fc.MachineConfiguration{
		VcpuCount:        v.CPUs,
		MemSizeMiB:       v.MemoryMiB,
		SMT:              v.SMT,
		CPUTemplate:      v.CPUTemplate,
		HugePages:        v.HugePages,
		TrackDirtyPages:  v.TrackDirtyPages,
		PCIeHotplugPorts: v.PCIeHotplugPorts,
		MemBackend:       memBackend,
	}); err != nil {
		return err
	}
	if v.CustomCPUConfig != nil {
		if err := client.PutCpuConfig(*v.CustomCPUConfig); err != nil {
			return err
		}
	}
	if v.Enclave != nil && v.Enclave.Enabled {
		var enc fc.EnclaveConfig
		if raw, merr := json.Marshal(v.Enclave.Config); merr == nil {
			_ = json.Unmarshal(raw, &enc)
		}
		if err := client.PutEnclave(enc); err != nil {
			return err
		}
	}
	args, err := bootArgsFor(v, img)
	if err != nil {
		return err
	}
	if err := client.PutBootSource(fc.BootSource{
		KernelImagePath: mapPath(vm.KernelPathFor(v)),
		BootArgs:        args,
		InitrdPath:      mapPath(v.Initrd),
	}); err != nil {
		return err
	}
	for _, d := range drives {
		if err := client.PutDrive(fc.Drive{
			DriveID:     d.ID,
			PathOnHost:  mapPath(d.Path),
			IsRoot:      d.IsRoot,
			IsReadOnly:  d.IsReadOnly,
			PartUUID:    d.PartUUID,
			IOEngine:    d.IOEngine,
			CacheType:   d.CacheType,
			NumQueues:   d.NumQueues,
			BlkSize:     d.BlkSize,
			Discard:     d.Discard,
			ImageFormat: d.ImageFormat,
			DmbSizeMiB:  d.DmbSizeMiB,
			Topology:    d.Topology,
			Socket:      d.Socket,
			RateLimiter: d.RateLimiter,
		}); err != nil {
			return err
		}
	}
	for _, p := range v.Pmem {
		if err := client.PutPmem(fc.Pmem{
			ID:          p.ID,
			PathOnHost:  mapPath(p.PathOnHost),
			RootDevice:  p.RootDevice,
			ReadOnly:    p.ReadOnly,
			RateLimiter: p.RateLimiter,
		}); err != nil {
			return err
		}
	}
	for _, dev := range v.Passthrough {
		if err := client.PutDevicePassthrough(fc.DevicePassthrough{ID: dev.ID, SBDF: dev.PCIAddress}); err != nil {
			return err
		}
	}
	if v.Network != "none" {
		if err := client.PutNetworkInterface(fc.NetworkInterface{
			IfaceID:       "eth0",
			HostDevName:   v.TapName(),
			GuestMAC:      v.MAC,
			MTU:           v.Eth0MTU,
			DmbSizeMiB:    v.Eth0DmbSizeMiB,
			RxRateLimiter: v.RxRateLimiter,
			TxRateLimiter: v.TxRateLimiter,
		}); err != nil {
			return err
		}
	}
	for _, e := range v.ExtraInterfaces {
		if err := client.PutNetworkInterface(fc.NetworkInterface{
			IfaceID: e.ID, HostDevName: e.HostDev, GuestMAC: e.MAC, MTU: e.MTU, DmbSizeMiB: e.DmbSizeMiB,
			RxRateLimiter: e.RxRateLimiter, TxRateLimiter: e.TxRateLimiter,
		}); err != nil {
			return err
		}
	}
	if !v.VsockDisabled {
		vsockUDS := vm.VsockPathOf(v)
		if chrootMap != nil {
			vsockUDS = "/run/vsock.sock"
		}
		if err := client.PutVsock(fc.Vsock{
			VsockID:    vm.VsockIDOf(v),
			GuestCID:   vm.VsockCIDOf(v),
			UDSPath:    vsockUDS,
			DmbSizeMiB: v.VsockDmbMiB,
		}); err != nil {
			return err
		}
	}
	if v.Balloon != nil {
		if err := client.PutBalloon(fc.Balloon{
			AmountMiB:             v.Balloon.TargetMiB,
			DeflateOnOOM:          v.Balloon.DeflateOnOOM,
			StatsPollingIntervalS: v.Balloon.StatsPollingIntervalS,
			FreePageReporting:     v.Balloon.FreePageReporting,
			FreePageHinting:       v.Balloon.FreePageHinting,
		}); err != nil {
			return err
		}
	}
	if v.MemoryHotplug != nil {
		if err := client.PutHotplugMemory(fc.HotplugMemory{
			TotalSizeMiB: v.MemoryHotplug.TotalSizeMiB,
			SlotSizeMiB:  v.MemoryHotplug.SlotSizeMiB,
			BlockSizeMiB: v.MemoryHotplug.BlockSizeMiB,
		}); err != nil {
			return err
		}
		if v.MemoryHotplug.RequestedSizeMiB > 0 {
			if err := client.PatchHotplugMemory(fc.HotplugMemoryUpdate{
				RequestedSizeMiB: v.MemoryHotplug.RequestedSizeMiB,
			}); err != nil {
				return err
			}
		}
	}
	if v.Entropy != nil && v.Entropy.Enabled {
		if err := client.PutEntropy(fc.EntropyDevice{RateLimiter: v.Entropy.RateLimiter}); err != nil {
			return err
		}
	}
	if v.Serial != nil {
		// Serial rate_limiter is a single TokenBucket on the wire; the
		// record keeps bandwidth/ops, of which only bandwidth maps.
		var serialRL *fc.TokenBucket
		if v.Serial.RateLimiter != nil {
			serialRL = v.Serial.RateLimiter.Bandwidth
		}
		if err := client.PutSerial(fc.SerialConfig{
			SerialOutPath: v.Serial.OutPath,
			RateLimiter:   serialRL,
		}); err != nil {
			return err
		}
	}
	if v.MMDS != nil && v.MMDS.Enabled {
		ifaces := v.MMDS.Interfaces
		if len(ifaces) == 0 && v.Network != "none" {
			ifaces = []string{"eth0"}
		}
		if err := client.PutMMDSConfig(fc.MmdsConfig{
			Version:           v.MMDS.Version,
			IPv4Address:       v.MMDS.IPv4Address,
			NetworkInterfaces: ifaces,
			ImdsCompat:        v.MMDS.ImdsCompat,
			DisableHostGet:    v.MMDS.DisableHostGet,
		}); err != nil {
			return err
		}
		// Seed mmds.data (koto.yml firecracker.mmds.data /
		// metadata.mmds.data) before InstanceStart so the guest
		// sees it from first boot.
		if len(v.MMDS.Data) > 0 {
			if err := client.PutMMDS(v.MMDS.Data); err != nil {
				return err
			}
		}
	}
	// PUT /metrics always: emit_id/properties only exist on this
	// call, even when a custom --metrics-path named the file as a
	// process flag.
	metricsCfg := vm.MetricsOf(v)
	metricsPath := metricsCfg.MetricsPath
	if chrootMap != nil {
		metricsPath = "/run/metrics.json"
	}
	if err := client.PutMetrics(fc.Metrics{
		MetricsPath: metricsPath, EmitID: metricsCfg.EmitID, Properties: metricsCfg.Properties,
	}); err != nil {
		return err
	}
	return client.PutAction("InstanceStart")
}

func timestampCopy(r io.Reader, w io.Writer) {
	sc := newLineScanner(r)
	for sc.Scan() {
		fmt.Fprintf(w, "%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), sc.Text())
	}
}

func tailConsoleToStdout(path string, offset int64, done chan struct{}) {
	for {
		f, err := os.Open(path)
		if err == nil {
			_, _ = f.Seek(offset, io.SeekStart)
			chunk, _ := io.ReadAll(f)
			f.Close()
			if len(chunk) > 0 {
				offset += int64(len(chunk))
				for _, line := range splitLines(string(chunk)) {
					if line != "" {
						vm.PrintConsoleLine(line, false)
					}
				}
			}
		}
		select {
		case <-done:
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// consoleExitCodeFrom reads the workload exit code koto-init wrote
// after offset (this run only; a stale marker from a previous run
// must not become this run's exit code).
func consoleExitCodeFrom(path string, offset int64) int {
	f, err := os.Open(path)
	if err != nil {
		return 137
	}
	defer f.Close()
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return 137
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return 137
	}
	lines := splitLines(string(data))
	const marker = "koto-init: workload exited code="
	for i := len(lines) - 1; i >= 0; i-- {
		if j := strings.Index(lines[i], marker); j >= 0 {
			if n, err := strconv.Atoi(strings.TrimSpace(lines[i][j+len(marker):])); err == nil {
				return n
			}
		}
	}
	return 137
}

// KillProcess sends SIGKILL to the Firecracker process of a VM record.
// pidIdentityOK reports whether pid still belongs to the process
// the record claims: the supervisor (cmdline "supervisor <name>")
// or Firecracker/jailer for this VM (cmdline carries the VM name
// via --id, the API socket path, or the chroot path). A recycled
// PID owned by an unrelated process must never be SIGKILLed.
func pidIdentityOK(pid int, name string, supervisor bool) bool {
	if supervisor {
		return util.PidMatches(pid, "supervisor", name)
	}
	if util.PidMatches(pid, "firecracker", name) {
		return true
	}
	if util.PidMatches(pid, "jailer", name) {
		return true
	}
	// Unjailed Firecracker carries the API socket path under the VM
	// folder. Jailed Firecracker replaces the jailer process: its
	// cmdline is just "firecracker --api-sock /run/api.sock", but
	// its cwd is the VM's chroot root, which contains the name.
	if util.PidMatches(pid, vm.APIPath(name)) {
		return true
	}
	if cwd, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid)); err == nil {
		if util.PidMatches(pid, "firecracker") && strings.Contains(cwd, "/"+name+"/") {
			return true
		}
	}
	return false
}

func KillProcess(v *vm.KotoVM) {
	cur, err := vm.ReadRecord(v.Name)
	if err != nil {
		cur = v
	}
	// Kill firecracker/jailer and supervisor. Stale pids from an exited
	// record still hold the chroot binary and drives; rm must reap
	// them — but only after the identity check, never a recycled PID.
	type target struct {
		pid        int
		supervisor bool
	}
	seen := map[int]bool{}
	for _, t := range []target{{cur.FCPID, false}, {cur.PID, true}, {v.FCPID, false}, {v.PID, true}} {
		if t.pid <= 0 || t.pid == os.Getpid() || seen[t.pid] {
			continue
		}
		seen[t.pid] = true
		if !pidIdentityOK(t.pid, v.Name, t.supervisor) {
			if util.PidAlive(t.pid) {
				util.Logf("warn  not killing pid %d for vm %s: process identity does not match the record (recycled pid?)", t.pid, v.Name)
			}
			continue
		}
		_ = syscall.Kill(t.pid, syscall.SIGKILL)
	}
}

func effectiveVMNetwork(v *vm.KotoVM, n *network.Network) *network.Network {
	if n == nil {
		return nil
	}
	eff := *n
	if v.FirewallOverride != nil {
		// Host override decides host setup too (NAT on/off, DNS):
		// baked/network allows must not widen past it.
		pol := vm.VMFirewallPolicyFor(v, n)
		eff.Outbound = pol.Outbound
		eff.NATDisabled = pol.Outbound == "none"
		eff.OutboundAllow = pol.AllowOut
		eff.InboundAllow = pol.AllowIn
		eff.InboundDefault = "deny"
		if v.IsolateLocalhost != nil {
			eff.IsolateLocalhost = *v.IsolateLocalhost
		}
		return &eff
	}
	if v.Egress != "" {
		eff.Outbound = v.Egress
		eff.NATDisabled = v.Egress == "none"
	}
	if len(v.EgressAllow) > 0 {
		eff.OutboundAllow = append(append([]string{}, n.OutboundAllow...), v.EgressAllow...)
	}
	if len(v.EgressDeny) > 0 {
		eff.OutboundDeny = append(append([]string{}, n.OutboundDeny...), v.EgressDeny...)
	}
	if len(v.InboundAllow) > 0 {
		eff.InboundAllow = append(append([]string{}, n.InboundAllow...), v.InboundAllow...)
	}
	if v.IsolateLocalhost != nil {
		eff.IsolateLocalhost = *v.IsolateLocalhost
	}
	return &eff
}

// growExt4ToDiskSize grows a per-VM ext4 file to --disk-size (never shrinks).
func growExt4ToDiskSize(v *vm.KotoVM, path string) error {
	if v.DiskSize == "" {
		return nil
	}
	want, err := util.ParseSize(v.DiskSize)
	if err != nil || want <= 0 {
		return errs.Fail(errs.ExitUsage, "invalid --disk-size %q", v.DiskSize)
	}
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Size() >= want {
		return nil
	}
	if err := os.Truncate(path, want); err != nil {
		return errs.Fail(errs.ExitFailed, "grow %s to %s: %v", path, v.DiskSize, err)
	}
	if err := util.RunTool("resize2fs", path); err != nil {
		return errs.Fail(errs.ExitFailed, "resize2fs %s to %s: %v", path, v.DiskSize, err)
	}
	return nil
}

// rotateConsoleLog rotates console.log at start when --log-max-size is set.
func rotateConsoleLog(v *vm.KotoVM) {
	if v.LogMaxSize == "" {
		return
	}
	max, err := util.ParseSize(v.LogMaxSize)
	if err != nil || max <= 0 {
		return
	}
	path := vm.ConsolePath(v.Name)
	st, err := os.Stat(path)
	if err != nil || st.Size() < max {
		return
	}
	keep := v.LogKeep
	if keep == 0 {
		keep = 3
	}
	_ = os.Remove(fmt.Sprintf("%s.%d", path, keep))
	for i := keep - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", path, i), fmt.Sprintf("%s.%d", path, i+1))
	}
	_ = os.Rename(path, path+".1")
}
