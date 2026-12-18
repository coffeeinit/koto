package host

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/config"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

func homeDir() string { return state.Home() }

// DoctorCmd implements koto doctor. It checks the host and exits with code 4 when a required item is missing.
func DoctorCmd(rest []string) error {
	var asJSON bool
	var output string
	fs := cli.NewFlags()
	fs.Bool("json", &asJSON)
	fs.Str("o,output", &output)
	args, err := fs.Parse(rest, cli.UsageByCmd["doctor"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "doctor takes no arguments")
	}
	if output == "json" {
		asJSON = true
	} else if output != "" && output != "table" {
		return errs.Fail(errs.ExitUsage, "invalid -o/--output %q (want table or json)", output)
	}
	type doctorCheck struct {
		Name   string `json:"name"`
		Status string `json:"status"` // ok|warn|fail
		Detail string `json:"detail,omitempty"`
	}
	var checks []doctorCheck
	failed := false
	record := func(status, label, detail string) {
		checks = append(checks, doctorCheck{label, status, strings.TrimSpace(detail)})
		if asJSON {
			return
		}
		switch status {
		case "ok":
			util.Outf("ok    %s%s", label, detail)
		case "warn":
			util.Logf("warn  %s%s", label, detail)
		default:
			util.Logf("FAIL  %s%s", label, detail)
		}
	}
	check := func(ok bool, label, detail string) {
		if ok {
			record("ok", label, detail)
		} else {
			record("fail", label, detail)
			failed = true
		}
	}
	warn := func(ok bool, label, detail string) {
		if ok {
			record("ok", label, detail)
		} else {
			record("warn", label, detail)
		}
	}
	kvm := false
	if f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0); err == nil {
		f.Close()
		kvm = true
	}
	check(kvm, "/dev/kvm accessible", "")
	fcVer := fc.Version()
	check(fcVer != "", "firecracker", " "+fcVer)
	_, jailerErr := exec.LookPath("jailer")
	warn(jailerErr == nil, "jailer (chroot + seccomp + cgroups sandbox)", "")
	check(util.FileExists(config.KernelPath()), "kernel", " -> "+config.KernelPath())
	for _, t := range []string{"ip", "nft", "mkfs.ext4"} {
		_, err := exec.LookPath(t)
		check(err == nil, "tool "+t, "")
	}
	for _, t := range []string{"mksquashfs", "unsquashfs"} {
		_, err := exec.LookPath(t)
		warn(err == nil, "tool "+t+" (microVM rootfs & squashfs volumes)", "")
	}
	for _, t := range []string{"e2fsck", "resize2fs", "dumpe2fs"} {
		_, err := exec.LookPath(t)
		warn(err == nil, "tool "+t+" (ext4 volumes)", "")
	}
	warn(os.Geteuid() == 0, "running as root (needed to start VMs)", "")
	_, bridgeErr := util.RunToolOut("ip", "link", "show", errs.DefaultBridge)
	warn(bridgeErr == nil, "bridge "+errs.DefaultBridge+" (created on first run)", "")
	fwd, _ := os.ReadFile("/proc/sys/net/ipv4/ip_forward")
	warn(strings.TrimSpace(string(fwd)) == "1", "ip_forward enabled", "")
	var st syscall.Statfs_t
	if err := syscall.Statfs(homeDir(), &st); err == nil {
		free := int64(st.Bavail) * st.Bsize
		warn(free > 1<<30, "disk space", " "+util.HumanSize(free)+" free in "+homeDir())
	}
	if asJSON {
		b, _ := json.MarshalIndent(map[string]any{"ok": !failed, "checks": checks}, "", "  ")
		fmt.Println(string(b))
	} else if !failed {
		fmt.Println("all checks passed")
	}
	if failed {
		return errs.Fail(errs.ExitHost, "host check failed")
	}
	return nil
}
