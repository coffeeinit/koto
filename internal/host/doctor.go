package host

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/config"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/fc"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
)

func homeDir() string { return state.Home() }

// DoctorCmd implements koto doctor. It checks the host and exits with code 4 when a required item is missing.
func DoctorCmd(rest []string) error {
	args, err := cli.NewFlags().Parse(rest, cli.UsageByCmd["doctor"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "doctor takes no arguments")
	}
	failed := false
	check := func(ok bool, label, detail string) {
		if ok {
			util.Outf("ok    %s%s", label, detail)
		} else {
			util.Logf("FAIL  %s%s", label, detail)
			failed = true
		}
	}
	warn := func(ok bool, label, detail string) {
		if ok {
			util.Outf("ok    %s%s", label, detail)
		} else {
			util.Logf("warn  %s%s", label, detail)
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
	check(util.FileExists(config.KernelPath()), "kernel", " -> "+config.KernelPath())
	for _, t := range []string{"ip", "nft", "mkfs.ext4"} {
		_, err := exec.LookPath(t)
		check(err == nil, "tool "+t, "")
	}
	for _, t := range []string{"skopeo", "umoci", "mksquashfs", "unsquashfs"} {
		_, err := exec.LookPath(t)
		warn(err == nil, "tool "+t+" (images)", "")
	}
	_, dockerErr := exec.LookPath("docker")
	_, buildahErr := exec.LookPath("buildah")
	warn(dockerErr == nil || buildahErr == nil, "docker or buildah (build)", "")
	for _, t := range []string{"e2fsck", "resize2fs", "dumpe2fs"} {
		_, err := exec.LookPath(t)
		warn(err == nil, "tool "+t+" (volumes)", "")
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
	if failed {
		return errs.Fail(errs.ExitHost, "host check failed")
	}
	fmt.Println("all checks passed")
	return nil
}
