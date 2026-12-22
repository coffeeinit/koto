// Package security holds Koto host security audits and Firecracker seccomp filter profiles.
package security

import (
	"encoding/json"
	"fmt"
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

// ImageView provides baked image policy posture to security checks.
type ImageView struct {
	Name      string
	HasPolicy bool
	Default   string // deny|nat
	AllowOut  []string
}

// Hooks connects security check to VM, network and image state.
type Hooks struct {
	VMs      func() []VMView
	Networks func() []NetworkView
	Images   func() []ImageView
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

// ThreadFilter matches Firecracker seccompiler JSON per-thread
// action/filter arrays. Actions use the seccompiler spelling from
// docs/seccompiler.md: "allow", "trap", "kill", "log", or an object
// like {"errno": -1} / {"trace": 1} (kept raw so both round-trip).
type ThreadFilter struct {
	DefaultAction json.RawMessage `json:"default_action"`
	FilterAction  json.RawMessage `json:"filter_action"`
	Filter        []Rule          `json:"filter"`
}

// Rule is a single allowed syscall in Firecracker seccompiler JSON.
type Rule struct {
	Syscall string      `json:"syscall"`
	Comment string      `json:"comment,omitempty"`
	Args    []Condition `json:"args,omitempty"`
}

// Condition is one seccompiler argument check on a syscall rule.
type Condition struct {
	Index   int    `json:"index"` // 0-based syscall argument
	Type    string `json:"type"`  // dword | qword
	Op      string `json:"op"`    // eq|ge|gt|le|lt|masked_eq|ne
	Val     uint64 `json:"val"`
	Mask    uint64 `json:"mask,omitempty"`
	Comment string `json:"comment,omitempty"`
}

// actionJSON quotes a bare seccomp action name as raw JSON.
func actionJSON(name string) json.RawMessage {
	b, _ := json.Marshal(name)
	return b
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
	blkWorker := &ThreadFilter{DefaultAction: actionJSON("trap"), FilterAction: actionJSON("allow"), Filter: vmmBasic}
	blkWorkerStrict := &ThreadFilter{DefaultAction: actionJSON("kill"), FilterAction: actionJSON("allow"), Filter: vmmBasic}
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
				VMM:       ThreadFilter{DefaultAction: actionJSON("trap"), FilterAction: actionJSON("allow"), Filter: vmmBasic},
				API:       ThreadFilter{DefaultAction: actionJSON("trap"), FilterAction: actionJSON("allow"), Filter: vmmBasic},
				VCPU:      ThreadFilter{DefaultAction: actionJSON("trap"), FilterAction: actionJSON("allow"), Filter: vmmBasic},
			},
		},
		"advanced": {
			Name:        "advanced",
			Description: "Firecracker v1.19.0 strict level 2 seccomp filter (KillProcess on unexpected syscalls).",
			Level:       2,
			Filter: &Filter{
				BlkWorker: blkWorkerStrict,
				VMM:       ThreadFilter{DefaultAction: actionJSON("kill"), FilterAction: actionJSON("allow"), Filter: vmmBasic},
				API:       ThreadFilter{DefaultAction: actionJSON("kill"), FilterAction: actionJSON("allow"), Filter: vmmBasic},
				VCPU:      ThreadFilter{DefaultAction: actionJSON("kill"), FilterAction: actionJSON("allow"), Filter: vmmBasic},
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

// ValidateFilterFile checks a custom Firecracker seccomp JSON or
// compiled BPF file. JSON is validated against the seccompiler format
// (docs/seccompiler.md): thread categories vmm/api/vcpu mandatory,
// blk_worker optional, no others; every category carries
// default_action, filter_action and a filter array; syscall rules and
// argument conditions are shape-checked, including the dword operator
// restriction seccompiler-bin enforces. Catching this here means a bad
// filter fails at config time, not inside Firecracker at boot.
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
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return errs.Fail(errs.ExitUsage, "invalid Firecracker seccomp JSON %s: %v", path, err)
	}
	for _, cat := range []string{"vmm", "api", "vcpu"} {
		if _, ok := raw[cat]; !ok {
			return errs.Fail(errs.ExitUsage, "seccomp JSON %s missing mandatory %q thread filter (vmm, api and vcpu are required; blk_worker is optional)", path, cat)
		}
	}
	for cat, body := range raw {
		switch cat {
		case "vmm", "api", "vcpu", "blk_worker":
		default:
			return errs.Fail(errs.ExitUsage, "seccomp JSON %s has unknown thread category %q (allowed: vmm, api, vcpu, blk_worker)", path, cat)
		}
		var tf ThreadFilter
		if err := json.Unmarshal(body, &tf); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid seccomp JSON %s category %s: %v", path, cat, err)
		}
		if len(tf.DefaultAction) == 0 || len(tf.FilterAction) == 0 {
			return errs.Fail(errs.ExitUsage, "seccomp JSON %s category %s needs default_action and filter_action", path, cat)
		}
		for _, a := range []json.RawMessage{tf.DefaultAction, tf.FilterAction} {
			if err := validateSeccompAction(a); err != nil {
				return errs.Fail(errs.ExitUsage, "seccomp JSON %s category %s: %v", path, cat, err)
			}
		}
		if tf.Filter == nil {
			return errs.Fail(errs.ExitUsage, "seccomp JSON %s category %s needs a filter array (possibly empty)", path, cat)
		}
		for _, r := range tf.Filter {
			if r.Syscall == "" || strings.ContainsAny(r.Syscall, " \t") {
				return errs.Fail(errs.ExitUsage, "seccomp JSON %s category %s has a rule with invalid syscall name %q", path, cat, r.Syscall)
			}
			for _, c := range r.Args {
				if err := validateCondition(c); err != nil {
					return errs.Fail(errs.ExitUsage, "seccomp JSON %s category %s syscall %s: %v", path, cat, r.Syscall, err)
				}
			}
		}
	}
	return nil
}

// validateSeccompAction accepts the seccompiler action spellings:
// "allow"|"trap"|"kill"|"log" (legacy Capitalised forms included) or
// a single-key object {"errno": n} / {"trace": n}.
func validateSeccompAction(raw json.RawMessage) error {
	var name string
	if err := json.Unmarshal(raw, &name); err == nil {
		switch strings.ToLower(name) {
		case "allow", "trap", "kill", "killprocess", "kill_process", "log":
			return nil
		}
		return errs.Fail(errs.ExitUsage, "invalid seccomp action %q (allow, trap, kill, log, {\"errno\":n} or {\"trace\":n})", name)
	}
	var obj map[string]int64
	if err := json.Unmarshal(raw, &obj); err == nil && len(obj) == 1 {
		for k := range obj {
			if k == "errno" || k == "trace" {
				return nil
			}
		}
	}
	return errs.Fail(errs.ExitUsage, "invalid seccomp action %s (allow, trap, kill, log, {\"errno\":n} or {\"trace\":n})", string(raw))
}

// validateCondition mirrors seccompiler-bin's argument-condition rules:
// index 0..5, type dword|qword, dword supports only eq/masked_eq with
// 32-bit val/mask.
func validateCondition(c Condition) error {
	if c.Index < 0 || c.Index > 5 {
		return errs.Fail(errs.ExitUsage, "condition index %d out of range (syscall arguments are 0..5)", c.Index)
	}
	switch c.Op {
	case "eq", "ge", "gt", "le", "lt", "masked_eq", "ne":
	default:
		return errs.Fail(errs.ExitUsage, "condition op %q is invalid (eq, ge, gt, le, lt, masked_eq, ne)", c.Op)
	}
	switch c.Type {
	case "qword":
	case "dword":
		if c.Op != "eq" && c.Op != "masked_eq" {
			return errs.Fail(errs.ExitUsage, "dword condition op %q is not supported by seccompiler-bin (dword allows eq and masked_eq; use qword for %s)", c.Op, c.Op)
		}
		if c.Val > 0xFFFFFFFF || c.Mask > 0xFFFFFFFF {
			return errs.Fail(errs.ExitUsage, "dword condition val/mask must fit in 32 bits")
		}
	default:
		return errs.Fail(errs.ExitUsage, "condition type %q is invalid (dword or qword)", c.Type)
	}
	return nil
}

// BuildSeccompArgs builds Firecracker CLI flags for a seccomp setting.
//
// Firecracker's --level is its *logger* level, not a seccomp level, so it
// must never be emitted here. The only seccomp process flags are
// --no-seccomp and --seccomp-filter <compiled BPF>; with neither, Firecracker
// installs its built-in advanced filter. A JSON filter (the built-in "basic"
// profile or a custom .json) is compiled with seccompiler-bin into
// vmDir/seccomp.bpf when the binary is present; when it is absent the
// error names the install path and the alternatives instead of silently
// running a different filter than the one requested. The resolved JSON is
// staged at vmDir/seccomp.json so `koto firecracker seccomp inspect` can
// show it.
func BuildSeccompArgs(vmDir, mode, customFilterPath string) ([]string, string, error) {
	if mode == "" && customFilterPath == "" {
		mode = "advanced"
	}
	if customFilterPath != "" {
		return seccompFilterArgs(vmDir, customFilterPath)
	}
	norm, err := NormalizeMode(mode)
	if err != nil {
		return nil, "", err
	}
	switch norm {
	case "off":
		return []string{"--no-seccomp"}, "", nil
	case "advanced":
		// Firecracker uses its built-in advanced seccomp filter by default.
		return nil, "", nil
	case "basic":
		dst := filepath.Join(vmDir, "seccomp.json")
		prof := BuiltinProfiles()["basic"]
		if err := util.WriteJSON(dst, prof.Filter); err != nil {
			return nil, dst, errs.Fail(errs.ExitHost, "stage basic seccomp profile: %v", err)
		}
		bpf, err := compileJSONFilter(vmDir, dst)
		if err != nil {
			return nil, dst, err
		}
		return []string{"--seccomp-filter", bpf}, bpf, nil
	default: // norm is a file path
		return seccompFilterArgs(vmDir, norm)
	}
}

func seccompFilterArgs(vmDir, path string) ([]string, string, error) {
	if err := ValidateFilterFile(path); err != nil {
		return nil, "", err
	}
	if strings.HasSuffix(strings.ToLower(path), ".bpf") {
		return []string{"--seccomp-filter", path}, path, nil
	}
	dst := filepath.Join(vmDir, "seccomp.json")
	_ = util.CopyFile(path, dst, 0o600)
	bpf, err := compileJSONFilter(vmDir, path)
	if err != nil {
		return nil, dst, err
	}
	return []string{"--seccomp-filter", bpf}, bpf, nil
}

// Group implements koto security <check|profile>.
func Group(rest []string, h Hooks) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageSecurity)
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "check":
		var strict, jsonOut bool
		fs := cli.NewFlags()
		fs.Bool("strict", &strict)
		fs.Bool("json", &jsonOut)
		if _, err := fs.Parse(args, cli.UsageByCmd["security"]); err != nil {
			return err
		}
		return check(h, strict, jsonOut)
	case "profile":
		return profileCmd(args)
	case "-h", "--help", "help":
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown security command %q. usage: koto security <check|profile>", verb)
}

func profileCmd(args []string) error {
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageSecurityProfile)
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
			return errs.Fail(errs.ExitUsage, cli.UsageSecurityProfileShow)
		}
		p, ok := profiles[args[1]]
		if !ok {
			return errs.NotFound("seccomp profile", args[1])
		}
		return cli.InspectObjects([]any{p}, "")
	case "validate":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageSecurityProfileValidate)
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
		rem, err := fs.Parse(args[1:], cli.UsageSecurityProfileExport)
		if err != nil {
			return err
		}
		if len(rem) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageSecurityProfileExport)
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
	case "compile":
		// koto security profile compile INPUT.json [OUTPUT.bpf]
		if len(args) < 2 || len(args) > 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto security profile compile INPUT.json [OUTPUT.bpf]")
		}
		if err := ValidateFilterFile(args[1]); err != nil {
			return err
		}
		out := strings.TrimSuffix(args[1], filepath.Ext(args[1])) + ".bpf"
		if len(args) == 3 {
			out = args[2]
		}
		if err := CompileSeccompJSON(args[1], out); err != nil {
			return err
		}
		util.Outf("%s", out)
		return nil
	default:
		return errs.Fail(errs.ExitUsage, cli.UsageSecurityProfile55E1)
	}
}

func check(h Hooks, strict, jsonOut bool) error {
	type finding struct {
		Level   string `json:"level"`
		Message string `json:"message"`
	}
	var findings []finding
	emit := func(level, format string, a ...any) {
		findings = append(findings, finding{level, fmt.Sprintf(format, a...)})
	}
	bad := false
	warned := false
	if st, err := os.Stat(state.Home()); err == nil {
		if st.Mode().Perm()&0o077 != 0 {
			warned = true
			emit("warn", "%s is group/other accessible (chmod 700 recommended)", state.Home())
		} else {
			emit("ok", "%s permissions", state.Home())
		}
	}
	tp := state.StatePath("tokens.json")
	if st, err := os.Stat(tp); err == nil {
		if st.Mode().Perm()&0o077 != 0 {
			emit("fail", "%s is group/other readable; it holds registry tokens", tp)
			bad = true
		} else {
			emit("ok", "registry token file permissions")
		}
	}
	if os.Getenv("KOTO_TOKEN") != "" {
		warned = true
		emit("warn", "KOTO_TOKEN is set in the environment (visible to child processes)")
	}
	if a := ProbeSeccompiler(); a.Usable {
		emit("ok", "seccompiler-bin present at %s (JSON seccomp profiles can compile)", a.Path)
	} else {
		emit("note", "seccompiler-bin absent (%s); advanced/off seccomp still work, JSON profiles (basic/custom .json) need it", a.Reason)
	}
	if st, err := os.Stat("/dev/kvm"); err == nil {
		emit("ok", "/dev/kvm present (mode %s)", st.Mode().Perm())
	} else {
		warned = true
		emit("warn", "/dev/kvm missing; VMs cannot start")
	}
	if h.Networks != nil {
		for _, n := range h.Networks() {
			if n.IsolateLocalhost {
				emit("ok", "network %s isolates host localhost (127.0.0.0/8 blocked)", n.Name)
			} else {
				warned = true
				emit("warn", "network %s allows host localhost access", n.Name)
			}
			if n.Outbound == "nat" {
				warned = true
				emit("warn", "network %s outbound=nat OPEN egress (explicit opt-out; default is deny)", n.Name)
			} else {
				emit("ok", "network %s firewall default deny outbound=%s inbound_default=%s", n.Name, n.Outbound, n.InboundDefault)
			}
		}
	}
	if h.Images != nil {
		for _, img := range h.Images() {
			switch {
			case !img.HasPolicy:
				warned = true
				emit("warn", "image %s has no baked firewall policy (legacy record; deny applies at run, re-pull/rebuild to stamp it)", img.Name)
			case img.Default == "nat":
				warned = true
				emit("warn", "image %s bakes OPEN outbound egress (egress: nat); VMs from it can reach the internet", img.Name)
			default:
				emit("ok", "image %s firewall default deny allow_out=%v", img.Name, img.AllowOut)
			}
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
				warned = true
				emit("warn", "vm %s has seccomp disabled", v.Name)
			} else {
				emit("ok", "vm %s seccomp=%s jailer=%v", v.Name, sec, v.JailerEnabled)
			}
			for _, p := range v.ExposedPorts {
				exposed++
				emit("note", "exposed port %s on vm %s", p, v.Name)
			}
		}
	}
	if exposed == 0 {
		emit("ok", "no exposed ports on running VMs")
	}
	if jsonOut {
		data, _ := json.MarshalIndent(map[string]any{"ok": !bad && !(strict && warned), "strict": strict, "findings": findings}, "", "  ")
		util.Outf("%s", data)
	} else {
		for _, f := range findings {
			if f.Level == "ok" {
				util.Outf("ok    %s", f.Message)
			} else {
				util.Logf("%-5s %s", f.Level, f.Message)
			}
		}
	}
	if bad || (strict && warned) {
		return errs.Fail(errs.ExitFailed, "security check found problems")
	}
	if !jsonOut {
		util.Outf("security check passed")
	}
	return nil
}
