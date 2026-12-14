// Package supervisor starts, supervises and stops microVMs.
// Each running VM has one supervisor process. It owns the Firecracker process
// and applies the restart policy.
package supervisor

import (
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

	"github.com/yourorg/koto/internal/bootcfg"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/fc"
	"github.com/yourorg/koto/internal/image"
	"github.com/yourorg/koto/internal/network"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
	"github.com/yourorg/koto/internal/vm"
	"github.com/yourorg/koto/internal/volume"
)

// guestCID is the vsock context id of the guest.
const guestCID = 3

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
		if err := network.HostSetup(n); err != nil {
			return err
		}
		if err := network.VMNetUp(v.TapName(), n.Bridge); err != nil {
			return err
		}
		ports, err := network.PortsUp(v.Ports, v.IP, n)
		if err != nil {
			return err
		}
		v.Ports = ports
	}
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
func bootArgsFor(v *vm.KotoVM) (string, error) {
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
	return bootcfg.BootArgs(v.BootArgs, ipArg), nil
}

// buildDrives prepares the config drive and the drive list for one VM.
func buildDrives(v *vm.KotoVM, img *image.Image) ([]bootcfg.FCDrive, error) {
	in := bootcfg.ConfigInput{
		Hostname:        v.Hostname,
		Command:         image.MergeCommand(img, v.Command),
		User:            img.Config.User,
		WorkingDir:      img.Config.WorkingDir,
		Env:             v.Env,
		StopSignal:      img.Config.StopSignal,
		RootfsPath:      img.Rootfs(),
		ConfigDrivePath: vm.ConfigDrive(v.Name),
		SeedDir:         filepath.Join(vm.Dir(v.Name), "config-seed"),
	}
	for i, m := range v.Mounts {
		mi := bootcfg.MountInput{
			Volume: m.Volume,
			Dest:   m.Dest,
			RO:     m.RO,
		}
		if m.Volume != "" {
			mi.VolumePath = volume.Path(m.Volume)
		} else {
			mi.HostPath = m.HostPath
			mi.ScratchPath = filepath.Join(vm.Dir(v.Name), fmt.Sprintf("host-%d.ext4", i))
		}
		in.Mounts = append(in.Mounts, mi)
	}
	for _, t := range v.Tmpfs {
		in.Tmpfs = append(in.Tmpfs, bootcfg.TmpfsInput{Path: t.Path, SizeBytes: t.SizeBytes})
	}
	return bootcfg.BuildConfigDrive(in)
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
		sig := img.Config.StopSignal
		if sig == "" {
			sig = "SIGTERM"
		}
		_ = guestSignal(cur, sig)
		time.AfterFunc(10*time.Second, func() { KillProcess(cur) })
	}()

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
		proc := exec.Command(fcPath, "--api-sock", vm.APIPath(name))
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
		err = client.WaitReady(5 * time.Second)
		if err == nil {
			if restoreLabel != "" {
				snap := vm.SnapDir(name, restoreLabel)
				err = client.Do("PUT", "/snapshot/load", map[string]any{
					"snapshot_path": filepath.Join(snap, "vmstate"),
					"mem_backend": map[string]any{
						"backend_type": "File",
						"backend_path": filepath.Join(snap, "mem"),
					},
					"resume_vm": true,
				})
				restoreLabel = ""
			} else {
				err = bootFresh(client, v, img)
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
		code := consoleExitCode(vm.ConsolePath(name))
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

// bootFresh configures a new Firecracker VM and starts it.
func bootFresh(client *fc.Client, v *vm.KotoVM, img *image.Image) error {
	drives, err := buildDrives(v, img)
	if err != nil {
		return err
	}
	if err := client.Do("PUT", "/machine-config", map[string]any{
		"vcpu_count": v.CPUs, "mem_size_mib": v.MemoryMiB, "smt": false,
	}); err != nil {
		return err
	}
	args, err := bootArgsFor(v)
	if err != nil {
		return err
	}
	if err := client.Do("PUT", "/boot-source", map[string]any{
		"kernel_image_path": vm.KernelPathFor(v), "boot_args": args,
	}); err != nil {
		return err
	}
	for _, d := range drives {
		if err := client.Do("PUT", "/drives/"+d.ID, d); err != nil {
			return err
		}
	}
	if v.Network != "none" {
		if err := client.Do("PUT", "/network-interfaces/eth0", map[string]any{
			"iface_id": "eth0", "host_dev_name": v.TapName(), "guest_mac": v.MAC,
		}); err != nil {
			return err
		}
	}
	if err := client.Do("PUT", "/vsock", map[string]any{
		"vsock_id": "vsock0", "guest_cid": guestCID, "uds_path": vm.VsockPathOf(v),
	}); err != nil {
		return err
	}
	return client.Do("PUT", "/actions", map[string]any{"action_type": "InstanceStart"})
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

// consoleExitCode reads the workload exit code that koto-init writes to the console log.
func consoleExitCode(path string) int {
	data, err := os.ReadFile(path)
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
func KillProcess(v *vm.KotoVM) {
	cur, err := vm.ReadRecord(v.Name)
	if err == nil && cur.FCPID > 0 {
		_ = syscall.Kill(cur.FCPID, syscall.SIGKILL)
	}
}
