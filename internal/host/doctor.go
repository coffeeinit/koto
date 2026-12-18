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
	// KVM: device present, read/write for us, CPU virt flags advertised.
	if _, err := os.Stat("/dev/kvm"); err != nil {
		check(false, "/dev/kvm exists", " — not found: enable VT-x/AMD-V in BIOS and load kvm_intel/kvm_amd (modprobe kvm_intel)")
	} else if f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0); err != nil {
		check(false, "/dev/kvm read/write", " — "+err.Error()+": run as root or add your user to the kvm group (usermod -aG kvm $USER, then re-login)")
	} else {
		f.Close()
		check(true, "/dev/kvm read/write", "")
	}
	if cpuinfo, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		virt := cpuVirtFlag(string(cpuinfo))
		warn(virt != "", "CPU virtualisation flags (vmx/svm)", " "+virt)
	}
	// State under /var: exists (or creatable) with private perms.
	if info, err := os.Stat(homeDir()); err == nil {
		warn(info.IsDir() && info.Mode().Perm() == 0o700, "state dir "+homeDir(), " mode "+info.Mode().String()+" (want drwx------; fix: sudo koto install)")
	} else {
		warn(false, "state dir "+homeDir(), " — missing; create it with: sudo koto install")
	}
	fcVer := fc.Version()
	if fcVer == "" {
		check(false, "firecracker "+fc.TargetVersion, " — not on PATH: install Firecracker v"+fc.TargetVersion+" (docs/INSTALL.md)")
	} else if !versionMatches(fcVer, fc.TargetVersion) {
		check(false, "firecracker "+fc.TargetVersion, " — found "+fcVer+": koto v1 targets Firecracker v"+fc.TargetVersion+" exactly; replace the binary (docs/INSTALL.md)")
	} else {
		check(true, "firecracker "+fc.TargetVersion, " "+fcVer)
	}
	jailerPath, jailerErr := exec.LookPath("jailer")
	if jailerErr != nil {
		warn(false, "jailer (chroot + seccomp + cgroups sandbox)", " — not on PATH: install jailer from the Firecracker v"+fc.TargetVersion+" release")
	} else if out, err := exec.Command(jailerPath, "--version").CombinedOutput(); err == nil && !versionMatches(string(out), fc.TargetVersion) {
		warn(false, "jailer version", " — found "+strings.TrimSpace(strings.Split(string(out), "\n")[0])+", want v"+fc.TargetVersion+" to match firecracker")
	} else {
		warn(true, "jailer (chroot + seccomp + cgroups sandbox)", " "+jailerPath)
	}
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
	// Optional external builders: Railpack (zero-config) on BuildKit.
	for _, t := range []struct{ name, hint string }{
		{"railpack", "zero-config GitHub/app builds (https://railpack.com)"},
		{"buildctl", "BuildKit client for Dockerfile/railpack builds"},
		{"buildkitd", "BuildKit daemon"},
		{"docker", "docker buildx Dockerfile builds"},
	} {
		p, err := exec.LookPath(t.name)
		if err != nil {
			warn(false, "builder "+t.name, " — not on PATH: "+t.hint)
			continue
		}
		ver := ""
		for _, arg := range []string{"--version", "version"} {
			if out, verr := exec.Command(p, arg).CombinedOutput(); verr == nil && len(out) > 0 {
				ver = " " + strings.TrimSpace(strings.Split(string(out), "\n")[0])
				break
			}
		}
		warn(true, "builder "+t.name, ver)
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

// cpuVirtFlag returns "vmx" or "svm" when /proc/cpuinfo advertises
// hardware virtualisation, else "" (also on non-x86, where the flag
// names differ; doctor treats that as a warning, not a failure).
func cpuVirtFlag(cpuinfo string) string {
	for _, line := range strings.Split(cpuinfo, "\n") {
		if !strings.HasPrefix(line, "flags") {
			continue
		}
		for _, f := range strings.Fields(line) {
			if f == "vmx" || f == "svm" {
				return f
			}
		}
	}
	return ""
}

// versionMatches reports whether a --version line carries the target
// version (e.g. "Firecracker v1.19.0" matches "1.19.0").
func versionMatches(line, target string) bool {
	return strings.Contains(line, "v"+target) || strings.Contains(line, " "+target)
}
