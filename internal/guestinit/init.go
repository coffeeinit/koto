package guestinit

import (
	"fmt"
	"github.com/coffeeinit/koto/internal/agentproto"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// runInit is the whole life of the guest: mount the base file systems, read the
// config drive, start the vsock agent, run the workload, and power off.
func RunInit() int {
	mountBase()
	cfg := readConfig()

	if cfg.RootfsFormat != "ext4" {
		if err := mountWritableRoot(cfg.WritableOverlayDevice); err != nil {
			if cfg.WritableOverlayDevice != "" {
				guestLogf("fatal: persistent writable overlay failed: %v", err)
				fmt.Fprintf(os.Stderr, "koto-init: fatal: %v\n", err)
				syscall.Sync()
				powerOff()
				return 125
			}
			// Overlay unavailable (kernel without overlayfs): tmpfs
			// mounts below still give writable /tmp /run /var/log
			// /var/tmp /var/cache with image skeletons preserved.
			guestLogf("writable overlay unavailable (%v); continuing with tmpfs writable paths", err)
		}
	}

	// After the overlay pivot (or fallback): fresh writable tmpfs
	// paths preserving image dir skeletons (nginx log/cache dirs).
	mountWritableTmpfs()
	bringUpInterfaces()
	configureInterfaces(cfg)
	makeDevLinks()
	copyEtc()
	applyHostname(cfg)
	writeResolv(cfg)

	if err := mountGuestMounts(cfg); err != nil {
		guestLogf("fatal: guest mount setup failed: %v", err)
		fmt.Fprintf(os.Stderr, "koto-init: fatal: %v\n", err)
		syscall.Sync()
		powerOff()
		return 125
	}

	wl := &workloadState{stopSignal: cfg.StopSignal}
	go runVsockAgent(cfg, wl)

	if len(cfg.Command) == 0 {
		guestLogf("no command configured; agent-only VM")
		if cfg.KeepAlive {
			reapLoop(0) // serve exec until koto stop powers off
		}
		syscall.Sync()
		powerOff()
		return 0
	}

	// PID 1 starts with an empty PATH, so set the PATH of the workload first.
	pathVal := "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	for _, kv := range cfg.Env {
		if strings.HasPrefix(kv, "PATH=") {
			pathVal = strings.TrimPrefix(kv, "PATH=")
		}
	}
	os.Setenv("PATH", pathVal)
	guestLogf("PATH=%s", pathVal)

	// Find the program file ourselves, and report where we looked.
	program := resolveWorkload(cfg.Command[0], pathVal)
	cmd := exec.Command(program, cfg.Command[1:]...)
	cmd.Env = cfg.Env
	cmd.Dir = cfg.WorkingDir
	if cmd.Dir == "" {
		cmd.Dir = "/"
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if uid, gid, ok := resolveGuestUser(cfg.User); ok {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: gid}}
	}
	if err := cmd.Start(); err != nil {
		guestLogf("cannot start command %v: %v", cfg.Command, err)
		fmt.Fprintln(os.Stdout, "koto-init: workload exited code=127")
		syscall.Sync()
		powerOff()
		return 127
	}
	wl.setPID(cmd.Process.Pid)
	guestLogf("started argv=%q pid=%d cwd=%s", cfg.Command, cmd.Process.Pid, cmd.Dir)
	code := reapLoop(cmd.Process.Pid)
	guestLogf("workload exited code=%d argv=%q", code, cfg.Command)
	if code == 0 {
		guestLogf("hint: workload exited 0; if this is a server image it daemonized or its entrypoint got no server args (check argv above, e.g. nginx needs -g 'daemon off;')")
	}
	fmt.Fprintf(os.Stdout, "koto-init: workload exited code=%d\n", code)
	wl.setPID(0)
	if cfg.KeepAlive {
		// MicroVM stays up for exec/snapshot/stats until koto stop,
		// even if workload was /bin/sh or nginx master exited.
		guestLogf("keep-alive: VM stays running, agent serving exec")
		reapLoop(0)
	}
	syscall.Sync()
	powerOff()
	return code
}

// readConfig mounts the config drive and reads koto.json. Missing values get defaults.
func readConfig() agentproto.GuestConfig {
	cfg := agentproto.GuestConfig{Hostname: "koto"}
	_ = os.MkdirAll("/run/koto", 0o700)
	if err := syscall.Mount("/dev/vdb", "/run/koto", "ext4", syscall.MS_RDONLY, ""); err == nil {
		if err := readJSONFile("/run/koto/koto.json", &cfg); err != nil {
			guestLogf("bad koto.json on the config drive: %v", err)
		}
	} else {
		guestLogf("no config drive (/dev/vdb): %v", err)
	}
	return cfg
}

func applyHostname(cfg agentproto.GuestConfig) {
	if cfg.Hostname != "" {
		_ = syscall.Sethostname([]byte(cfg.Hostname))
	}
}

func writeResolv(cfg agentproto.GuestConfig) {
	var rc strings.Builder
	for _, d := range cfg.DNS {
		fmt.Fprintf(&rc, "nameserver %s\n", d)
	}
	_ = os.WriteFile("/etc/resolv.conf", []byte(rc.String()), 0o644)
}

// mountGuestMounts performs the volume and tmpfs mounts from the config.
// mountGuestMounts performs the volume and tmpfs mounts from the config.
func mountGuestMounts(cfg agentproto.GuestConfig) error {
	for _, m := range cfg.Mounts {
		if !filepath.IsAbs(m.Path) {
			return fmt.Errorf("mount path must be absolute: %q", m.Path)
		}

		path := filepath.Clean(m.Path)
		if path == "/" {
			return fmt.Errorf("mounting over guest root is not allowed")
		}

		if err := os.MkdirAll(path, 0o755); err != nil {
			return fmt.Errorf("create mountpoint %s: %w", path, err)
		}

		var err error

		if m.FSType == "tmpfs" {
			mode := m.Mode
			if mode == "" {
				if path == "/tmp" {
					mode = "1777"
				} else {
					mode = "0755"
				}
			}

			opts := "mode=" + mode
			if m.SizeBytes > 0 {
				opts += fmt.Sprintf(",size=%d", m.SizeBytes)
			}

			// Preserve image dirs under the tmpfs (nginx etc).
			err = mountTmpfsWithSkeleton(path, opts)
		} else {
			fstype := m.FSType
			if fstype == "" {
				fstype = "ext4"
			}

			flags := uintptr(0)
			if m.RO || fstype == "squashfs" {
				flags |= syscall.MS_RDONLY
			}

			err = syscall.Mount(m.Device, path, fstype, flags, "")
		}

		if err != nil {
			return fmt.Errorf("mount %s at %s (%s): %w", m.Device, path, m.FSType, err)
		}

		guestLogf("mounted %s at %s (fstype=%s ro=%v)", m.Device, path, m.FSType, m.RO)
	}

	return nil
}
