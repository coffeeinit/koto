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
	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

func homeDir() string { return state.Home() }

// doctorCheck is one host check line, shared by doctor + diagnose.
type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok|warn|fail
	Detail string `json:"detail,omitempty"`
}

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
	checks, failed := collectDoctorChecks()
	return renderChecks(checks, failed, asJSON)
}

// renderChecks prints checks (table or JSON) and returns the host
// exit error when any check failed. Shared by doctor + diagnose.
func renderChecks(checks []doctorCheck, failed, asJSON bool) error {
	if asJSON {
		b, _ := json.MarshalIndent(map[string]any{"ok": !failed, "checks": checks}, "", "  ")
		fmt.Println(string(b))
	} else {
		for _, c := range checks {
			if c.Detail != "" && !strings.HasPrefix(c.Detail, " ") && !strings.HasPrefix(c.Detail, "—") {
				c.Detail = " " + c.Detail
			} else if strings.HasPrefix(c.Detail, "—") {
				c.Detail = " " + c.Detail
			}
			switch c.Status {
			case "ok":
				util.Outf("ok    %s%s", c.Name, c.Detail)
			case "warn":
				util.Logf("warn  %s%s", c.Name, c.Detail)
			default:
				util.Logf("FAIL  %s%s", c.Name, c.Detail)
			}
		}
		if !failed {
			fmt.Println("all checks passed")
		}
	}
	if failed {
		return errs.Fail(errs.ExitHost, "host check failed")
	}
	return nil
}

// collectDoctorChecks runs every host check and returns the lines
// plus whether any required item failed. No printing.
func collectDoctorChecks() ([]doctorCheck, bool) {
	var checks []doctorCheck
	failed := false
	record := func(status, label, detail string) {
		checks = append(checks, doctorCheck{label, status, strings.TrimSpace(detail)})
		if status == "fail" {
			failed = true
		}
	}
	check := func(ok bool, label, detail string) {
		if ok {
			record("ok", label, detail)
		} else {
			record("fail", label, detail)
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
		note := " " + fcVer
		if strings.Contains(fcVer, "-dev") {
			note += " (-dev build of " + fc.TargetVersion + ", accepted)"
		}
		check(true, "firecracker "+fc.TargetVersion, note)
	}
	// The jailer is the default for new VMs when usable. Missing or
	// unusable is a warning, not a failure: creation falls back to
	// unjailed Firecracker with a warning, and --no-jailer opts out.
	jStatus, jLabel, jDetail := jailerDoctorCheck(jailer.Probe())
	record(jStatus, jLabel, jDetail)
	check(util.FileExists(config.KernelPath()), "kernel", " -> "+config.KernelPath())
	if st, err := os.Stat(config.KernelPath()); err == nil {
		ok, detail := kernelModeCheck(st.Mode().Perm(), config.KernelPath())
		warn(ok, "kernel mode", detail)
	}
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
	// Own packer only: no Railpack/BuildKit/Docker builder checks.
	warn(os.Geteuid() == 0, "running as root (needed to start VMs)", "")
	_, bridgeErr := util.RunToolOut("ip", "link", "show", errs.DefaultBridge)
	warn(bridgeErr == nil, "bridge "+errs.DefaultBridge+" (created on first run)", "")
	if meminfo, err := os.ReadFile("/proc/meminfo"); err == nil {
		total, free := "", ""
		for _, line := range strings.Split(string(meminfo), "\n") {
			if strings.HasPrefix(line, "HugePages_Total:") {
				total = strings.TrimSpace(strings.TrimPrefix(line, "HugePages_Total:"))
			}
			if strings.HasPrefix(line, "HugePages_Free:") {
				free = strings.TrimSpace(strings.TrimPrefix(line, "HugePages_Free:"))
			}
		}
		warn(total != "" && total != "0", "hugetlb pool (for --huge-pages 2M)", " total="+total+" free="+free+" (size via /proc/sys/vm/nr_hugepages; not needed for None/Transparent)")
	}
	{
		r := vm.CapacityReport()
		status := "ok"
		if r.FreeVMs <= 0 || r.FreeMemoryMiB <= 0 {
			status = "warn"
		}
		record(status, "capacity", fmt.Sprintf(" — %d/%d VMs, %d vCPUs, %dMiB guest RAM allocated; headroom %d VMs / %dMiB (koto host capacity)",
			r.Allocated.VMs, r.Limits.MaxVMs, r.Allocated.VCPUs, r.Allocated.MemoryMiB, r.FreeVMs, r.FreeMemoryMiB))
	}
	record("ok", "firewall default", " — deny inbound + deny outbound for new VMs/networks; open egress needs explicit networking.firewall mode: allow-all; allow_out domains enforced host-side (DNS filter + per-VM nft)")
	if data, err := os.ReadFile("/sys/devices/system/cpu/smt/control"); err == nil {
		warn(strings.TrimSpace(string(data)) == "off", "SMT off (side-channel hardening)", " — "+strings.TrimSpace(string(data)))
	}
	if data, err := os.ReadFile("/sys/kernel/mm/ksm/run"); err == nil {
		warn(strings.TrimSpace(string(data)) == "0", "KSM off (side-channel hardening)", " — run="+strings.TrimSpace(string(data)))
	}
	if data, err := os.ReadFile("/proc/swaps"); err == nil {
		warn(len(strings.Split(strings.TrimSpace(string(data)), "\n")) <= 1, "swap off (guest memory not swapped)", "")
	}
	fwd, _ := os.ReadFile("/proc/sys/net/ipv4/ip_forward")
	warn(strings.TrimSpace(string(fwd)) == "1", "ip_forward enabled", "")
	if drop, has := network.ForwardAcceptStatus(); drop && !has {
		warn(false, "iptables FORWARD", " — policy DROP (Docker?) and no koto DOCKER-USER accept rule: allowed guest egress will time out; start a VM (sudo koto run ...) or network setup to install it")
	} else if drop {
		record("ok", "iptables FORWARD", " — policy DROP, koto DOCKER-USER accept rule present")
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(homeDir(), &st); err == nil {
		free := int64(st.Bavail) * st.Bsize
		warn(free > 1<<30, "disk space", " "+util.HumanSize(free)+" free in "+homeDir())
	}
	// cgroup v2 unified hierarchy (jailer resource limits need it).
	if _, cgErr := os.Stat("/sys/fs/cgroup/cgroup.controllers"); cgErr != nil {
		record("warn", "cgroup v2", " — /sys/fs/cgroup/cgroup.controllers missing; jailer cgroup limits unavailable")
	} else {
		record("ok", "cgroup v2", "")
	}
	// seccomp: kernel support + seccompiler-bin for custom filters.
	seccompOK := false
	if data, err := os.ReadFile("/proc/self/status"); err == nil {
		seccompOK = strings.Contains(string(data), "Seccomp:")
	}
	warn(seccompOK, "seccomp (kernel)", "")
	_, scErr := exec.LookPath("seccompiler-bin")
	warn(scErr == nil, "tool seccompiler-bin (custom seccomp filters)", "")
	return checks, failed
}

// jailerDoctorCheck maps a jailer probe to a doctor check. Unavailable
// or version-mismatched jailer is "warn", never "fail": new VMs fall
// back to unjailed Firecracker with a warning instead of not booting.
func jailerDoctorCheck(a jailer.Availability) (status, label, detail string) {
	label = "jailer (default for new VMs; chroot + seccomp + cgroups sandbox)"
	if !a.Usable {
		return "warn", label, " — " + a.Reason +
			": new VMs will fall back to unjailed Firecracker with a warning; install jailer from the Firecracker v" +
			fc.TargetVersion + " release, or pass --no-jailer to opt out explicitly"
	}
	if !versionMatches(a.Version, fc.TargetVersion) {
		return "warn", "jailer version", " — found " + a.Version + ", want v" + fc.TargetVersion +
			" to match firecracker (new VMs still default to the jailer; --no-jailer opts out)"
	}
	return "ok", label, " " + a.Path + " (" + a.Version + "; --no-jailer opts out per VM)"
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

// kernelModeCheck flags a kernel the jailer uid cannot read. Kernel
// files were installed 0600 root and hardlinked into jail chroots;
// Firecracker as jailer uid then fails boot-source Permission denied.
func kernelModeCheck(mode os.FileMode, path string) (bool, string) {
	if mode&0o004 != 0 {
		return true, " " + mode.String() + " (jailer readable)"
	}
	return false, " " + mode.String() + " has no other-read; jailer cannot read kernel (fix: sudo chmod 644 " + path + ")"
}
