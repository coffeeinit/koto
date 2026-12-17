package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/coffeeinit/koto/internal/agentproto"
)

// runInit is the whole life of the guest: mount the base file systems, read the
// config drive, start the vsock agent, run the workload, and power off.
func runInit() int {
	mountBase()
	makeDevLinks()
	copyEtc()
	cfg := readConfig()
	applyHostname(cfg)
	writeResolv(cfg)
	mountGuestMounts(cfg)

	wl := &workloadState{stopSignal: cfg.StopSignal}
	go runVsockAgent(cfg, wl)

	if len(cfg.Command) == 0 {
		guestLogf("no command configured; nothing to run")
		fmt.Fprintln(os.Stdout, "koto-init: workload exited code=0")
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
	guestLogf("started %s pid=%d cwd=%s", cfg.Command[0], cmd.Process.Pid, cmd.Dir)
	code := reapLoop(cmd.Process.Pid)
	guestLogf("workload exited code=%d", code)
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
func mountGuestMounts(cfg agentproto.GuestConfig) {
	for _, m := range cfg.Mounts {
		if err := os.MkdirAll(m.Path, 0o755); err != nil && !fileExists(m.Path) {
			guestLogf("cannot create mountpoint %s on the read-only rootfs: %v", m.Path, err)
			continue
		}
		var err error
		if m.FSType == "tmpfs" {
			mode := m.Mode
			if mode == "" {
				if m.Path == "/tmp" {
					mode = "1777"
				} else {
					mode = "0755"
				}
			}
			opts := "mode=" + mode
			if m.SizeBytes > 0 {
				opts += fmt.Sprintf(",size=%d", m.SizeBytes)
			}
			err = syscall.Mount("tmpfs", m.Path, "tmpfs", 0, opts)
		} else {
			flags := uintptr(0)
			fstype := m.FSType
			if fstype == "" {
				fstype = "ext4"
			}
			if m.RO || fstype == "squashfs" {
				flags |= syscall.MS_RDONLY
			}
			err = syscall.Mount(m.Device, m.Path, fstype, flags, "")
		}
		if err != nil {
			guestLogf("mount %s at %s (%s) failed: %v", m.Device, m.Path, m.FSType, err)
		} else {
			guestLogf("mounted %s at %s (fstype=%s ro=%v)", m.Device, m.Path, m.FSType, m.RO)
		}
	}
}
