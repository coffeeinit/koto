// Package security holds Koto host security audits and Firecracker seccomp filter profiles.
package security

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// VMView provides VM port/jailer/seccomp posture to security checks without import cycles.
type VMView struct {
	Name          string
	State         string
	JailerEnabled bool
	SeccompMode   string
	ExposedPorts  []string
}

// NetworkView provides network localhost-isolation and policy posture to security checks.
type NetworkView struct {
	Name             string
	IsolateLocalhost bool
	Outbound         string
	InboundDefault   string
}

// Hooks connects security check to VM and network state.
type Hooks struct {
	VMs      func() []VMView
	Networks func() []NetworkView
}

// SeccompProfile describes a Firecracker seccomp filter profile ("basic" | "advanced" | "off" | custom JSON).
type SeccompProfile struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Level       int     `json:"level"` // 0=off, 1=basic, 2=advanced (Firecracker default)
	Filter      *Filter `json:"filter,omitempty"`
}

// Filter matches Firecracker's JSON seccomp filter structure (vmm/api/vcpu threads).
type Filter struct {
	VMM  ThreadFilter `json:"vmm"`
	API  ThreadFilter `json:"api"`
	VCPU ThreadFilter `json:"vcpu"`
	// BlkWorker is the Firecracker 1.19 seccomp category for multi-queue
	// virtio-blk worker threads (drive num_queues > 1).
	BlkWorker *ThreadFilter `json:"blk_worker,omitempty"`
}

// ThreadFilter matches Firecracker seccompiler JSON per-thread action/filter arrays.
type ThreadFilter struct {
	DefaultAction string `json:"default_action"` // Trap | KillProcess | Errno(1)
	FilterAction  string `json:"filter_action"`  // Allow
	Filter        []Rule `json:"filter"`
}

// Rule is a single allowed syscall in Firecracker seccompiler JSON.
type Rule struct {
	Syscall string `json:"syscall"`
}

// BuiltinProfiles returns Koto's Firecracker v1.19.0 seccomp filter profiles.
func BuiltinProfiles() map[string]SeccompProfile {
	vmmBasic := []Rule{
		{Syscall: "read"}, {Syscall: "write"}, {Syscall: "close"}, {Syscall: "openat"},
		{Syscall: "fstat"}, {Syscall: "mmap"}, {Syscall: "mprotect"}, {Syscall: "munmap"},
		{Syscall: "ioctl"}, {Syscall: "futex"}, {Syscall: "epoll_wait"}, {Syscall: "epoll_ctl"},
		{Syscall: "epoll_create1"}, {Syscall: "eventfd2"}, {Syscall: "timerfd_create"},
		{Syscall: "timerfd_settime"}, {Syscall: "rt_sigreturn"}, {Syscall: "exit_group"},
	}
	blkWorker := &ThreadFilter{DefaultAction: "Trap", FilterAction: "Allow", Filter: vmmBasic}
	blkWorkerStrict := &ThreadFilter{DefaultAction: "KillProcess", FilterAction: "Allow", Filter: vmmBasic}
	return map[string]SeccompProfile{
		"off": {
			Name:        "off",
			Description: "Disable Firecracker seccomp filtering (--no-seccomp); only recommended for kernel debugging.",
			Level:       0,
		},
		"basic": {
			Name:        "basic",
			Description: "Firecracker level 1 seccomp filter (Trap default with core VMM/API/vCPU syscalls).",
			Level:       1,
			Filter: &Filter{
				BlkWorker: blkWorker,
				VMM:       ThreadFilter{DefaultAction: "Trap", FilterAction: "Allow", Filter: vmmBasic},
				API:       ThreadFilter{DefaultAction: "Trap", FilterAction: "Allow", Filter: vmmBasic},
				VCPU:      ThreadFilter{DefaultAction: "Trap", FilterAction: "Allow", Filter: vmmBasic},
			},
		},
		"advanced": {
			Name:        "advanced",
			Description: "Firecracker v1.19.0 strict level 2 seccomp filter (KillProcess on unexpected syscalls).",
			Level:       2,
			Filter: &Filter{
				BlkWorker: blkWorkerStrict,
				VMM:       ThreadFilter{DefaultAction: "KillProcess", FilterAction: "Allow", Filter: vmmBasic},
				API:       ThreadFilter{DefaultAction: "KillProcess", FilterAction: "Allow", Filter: vmmBasic},
				VCPU:      ThreadFilter{DefaultAction: "KillProcess", FilterAction: "Allow", Filter: vmmBasic},
			},
		},
	}
}

// NormalizeMode validates a seccomp setting ("off", "basic", "advanced", or path to a custom filter).
func NormalizeMode(mode string) (string, error) {
	if mode == "" {
		return "advanced", nil
	}
	low := strings.ToLower(strings.TrimSpace(mode))
	switch low {
	case "off", "none", "disabled":
		return "off", nil
	case "basic", "advanced":
		return low, nil
	default:
		if strings.HasSuffix(low, ".json") || strings.HasSuffix(low, ".bpf") || strings.HasPrefix(mode, "/") || strings.HasPrefix(mode, "./") || strings.HasPrefix(mode, "~/") {
			return mode, nil
		}
		return "", errs.Fail(errs.ExitUsage, "invalid seccomp profile %q (expected basic, advanced, off, or path to .json/.bpf filter)", mode)
	}
}

// ValidateFilterFile checks a custom Firecracker seccomp JSON or compiled BPF file.
func ValidateFilterFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return errs.Fail(errs.ExitUsage, "cannot read seccomp filter %s: %v", path, err)
	}
	if strings.HasSuffix(strings.ToLower(path), ".bpf") {
		if len(data) == 0 {
			return errs.Fail(errs.ExitUsage, "seccomp BPF filter %s is empty", path)
		}
		return nil
	}
	var f Filter
	if err := json.Unmarshal(data, &f); err != nil {
		return errs.Fail(errs.ExitUsage, "invalid Firecracker seccomp JSON %s: %v", path, err)
	}
	if f.VMM.DefaultAction == "" && f.API.DefaultAction == "" && f.VCPU.DefaultAction == "" {
		return errs.Fail(errs.ExitUsage, "seccomp JSON %s missing vmm/api/vcpu thread filters", path)
	}
	return nil
}

// BuildSeccompArgs builds Firecracker CLI flags and writes the resolved seccomp profile JSON into vmDir/seccomp.json.
func BuildSeccompArgs(vmDir, mode, customFilterPath string) ([]string, string, error) {
	if mode == "" && customFilterPath == "" {
		mode = "advanced"
	}
	if customFilterPath != "" {
		if err := ValidateFilterFile(customFilterPath); err != nil {
			return nil, "", err
		}
		if strings.HasSuffix(strings.ToLower(customFilterPath), ".bpf") {
			return []string{"--seccomp-filter", customFilterPath}, customFilterPath, nil
		}
		// Firecracker takes compiled BPF with --seccomp-filter or --level 2 built-in; keep JSON copy in vmDir/seccomp.json
		dst := filepath.Join(vmDir, "seccomp.json")
		_ = util.CopyFile(customFilterPath, dst, 0o600)
		return []string{"--level", "2"}, dst, nil
	}
	norm, err := NormalizeMode(mode)
	if err != nil {
		return nil, "", err
	}
	if norm == "off" {
		return []string{"--no-seccomp"}, "", nil
	}
	if norm == "advanced" {
		// Firecracker uses its built-in advanced seccomp filter by default.
		return nil, "", nil
	}
	if norm == "advanced" {
		// Firecracker uses its built-in advanced seccomp filter by default.
		return nil, "", nil
	}
	if prof, ok := BuiltinProfiles()[norm]; ok {
		dst := filepath.Join(vmDir, "seccomp.json")
		_ = util.WriteJSON(dst, &prof)
		level := "2"
		if prof.Level == 1 {
			level = "1"
		}
		return []string{"--level", level}, dst, nil
	}
	// norm is a file path
	if err := ValidateFilterFile(norm); err != nil {
		return nil, "", err
	}
	if strings.HasSuffix(strings.ToLower(norm), ".bpf") {
		return []string{"--seccomp-filter", norm}, norm, nil
	}
	dst := filepath.Join(vmDir, "seccomp.json")
	_ = util.CopyFile(norm, dst, 0o600)
	return []string{"--level", "2"}, dst, nil
}

// Group implements koto security <check|profile>.
func Group(rest []string, h Hooks) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto security <check|profile>")
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "check":
		if _, err := cli.NewFlags().Parse(args, cli.UsageByCmd["security"]); err != nil {
			return err
		}
		return check(h)
	case "profile":
		return profileCmd(args)
	case "-h", "--help", "help":
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown security command %q. usage: koto security <check|profile>", verb)
}

func profileCmd(args []string) error {
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto security profile <list|show|validate|export> [NAME|FILE]")
	}
	sub := args[0]
	profiles := BuiltinProfiles()
	switch sub {
	case "list", "ls":
		for _, name := range []string{"advanced", "basic", "off"} {
			p := profiles[name]
			util.Outf("%-10s level=%d  %s", p.Name, p.Level, p.Description)
		}
		return nil
	case "show":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto security profile show <advanced|basic|off>")
		}
		p, ok := profiles[args[1]]
		if !ok {
			return errs.NotFound("seccomp profile", args[1])
		}
		return cli.InspectObjects([]any{p}, "")
	case "validate":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto security profile validate FILE")
		}
		if err := ValidateFilterFile(args[1]); err != nil {
			return err
		}
		util.Outf("valid Firecracker seccomp filter: %s", args[1])
		return nil
	case "export":
		var out string
		fs := cli.NewFlags()
		fs.Str("o,output", &out)
		rem, err := fs.Parse(args[1:], "usage: koto security profile export <advanced|basic> [-o FILE]")
		if err != nil {
			return err
		}
		if len(rem) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto security profile export <advanced|basic> [-o FILE]")
		}
		p, ok := profiles[rem[0]]
		if !ok || p.Filter == nil {
			return errs.NotFound("exportable seccomp profile", rem[0])
		}
		if out == "" {
			out = p.Name + "-seccomp.json"
		}
		if err := util.WriteJSON(out, p.Filter); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", out)
		return nil
	default:
		return errs.Fail(errs.ExitUsage, "usage: koto security profile <list|show|validate|export>")
	}
}

func check(h Hooks) error {
	bad := false
	if st, err := os.Stat(state.Home()); err == nil {
		if st.Mode().Perm()&0o077 != 0 {
			util.Logf("warn  %s is group/other accessible (chmod 700 recommended)", state.Home())
		} else {
			util.Outf("ok    %s permissions", state.Home())
		}
	}
	tp := state.StatePath("tokens.json")
	if st, err := os.Stat(tp); err == nil {
		if st.Mode().Perm()&0o077 != 0 {
			util.Logf("FAIL  %s is group/other readable; it holds registry tokens", tp)
			bad = true
		} else {
			util.Outf("ok    registry token file permissions")
		}
	}
	if os.Getenv("KOTO_TOKEN") != "" {
		util.Logf("warn  KOTO_TOKEN is set in the environment (visible to child processes)")
	}
	if st, err := os.Stat("/dev/kvm"); err == nil {
		util.Outf("ok    /dev/kvm present (mode %s)", st.Mode().Perm())
	} else {
		util.Logf("warn  /dev/kvm missing; VMs cannot start")
	}
	if h.Networks != nil {
		for _, n := range h.Networks() {
			if n.IsolateLocalhost {
				util.Outf("ok    network %s isolates host localhost (127.0.0.0/8 blocked)", n.Name)
			} else {
				util.Logf("warn  network %s allows host localhost access", n.Name)
			}
			util.Outf("ok    network %s policy outbound=%s inbound_default=%s", n.Name, n.Outbound, n.InboundDefault)
		}
	}
	exposed := 0
	if h.VMs != nil {
		for _, v := range h.VMs() {
			if v.State != "running" {
				continue
			}
			sec := v.SeccompMode
			if sec == "" {
				sec = "advanced"
			}
			if sec == "off" {
				util.Logf("warn  vm %s has seccomp disabled", v.Name)
			} else {
				util.Outf("ok    vm %s seccomp=%s jailer=%v", v.Name, sec, v.JailerEnabled)
			}
			for _, p := range v.ExposedPorts {
				exposed++
				util.Logf("note  exposed port %s on vm %s", p, v.Name)
			}
		}
	}
	if exposed == 0 {
		util.Outf("ok    no exposed ports on running VMs")
	}
	if bad {
		return errs.Fail(errs.ExitFailed, "security check found problems")
	}
	util.Outf("security check passed")
	return nil
}
