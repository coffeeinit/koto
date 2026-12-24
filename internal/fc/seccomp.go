// Firecracker seccomp filter profiles (official default/advanced).
package fc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// SeccompProfile describes a Firecracker seccomp filter profile ("basic" | "advanced" | "off" | custom JSON).
type SeccompProfile struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Level       int            `json:"level"` // 0=off, 1=basic, 2=advanced (Firecracker default)
	Filter      *SeccompFilter `json:"filter,omitempty"`
}

// Filter matches Firecracker's JSON seccomp filter structure (vmm/api/vcpu threads).
type SeccompFilter struct {
	VMM  SeccompThreadFilter `json:"vmm"`
	API  SeccompThreadFilter `json:"api"`
	VCPU SeccompThreadFilter `json:"vcpu"`
	// BlkWorker is the Firecracker 1.19 seccomp category for multi-queue
	// virtio-blk worker threads (drive num_queues > 1).
	BlkWorker *SeccompThreadFilter `json:"blk_worker,omitempty"`
}

// SeccompThreadFilter matches Firecracker seccompiler JSON per-thread
// action/filter arrays. Actions use the seccompiler spelling from
// docs/seccompiler.md: "allow", "trap", "kill", "log", or an object
// like {"errno": -1} / {"trace": 1} (kept raw so both round-trip).
type SeccompThreadFilter struct {
	DefaultAction json.RawMessage `json:"default_action"`
	FilterAction  json.RawMessage `json:"filter_action"`
	Filter        []SeccompRule   `json:"filter"`
}

// Rule is a single allowed syscall in Firecracker seccompiler JSON.
type SeccompRule struct {
	Syscall string             `json:"syscall"`
	Comment string             `json:"comment,omitempty"`
	Args    []SeccompCondition `json:"args,omitempty"`
}

// Condition is one seccompiler argument check on a syscall rule.
type SeccompCondition struct {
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
	vmmBasic := []SeccompRule{
		{Syscall: "read"}, {Syscall: "write"}, {Syscall: "close"}, {Syscall: "openat"},
		{Syscall: "fstat"}, {Syscall: "mmap"}, {Syscall: "mprotect"}, {Syscall: "munmap"},
		{Syscall: "ioctl"}, {Syscall: "futex"}, {Syscall: "epoll_wait"}, {Syscall: "epoll_ctl"},
		{Syscall: "epoll_create1"}, {Syscall: "eventfd2"}, {Syscall: "timerfd_create"},
		{Syscall: "timerfd_settime"}, {Syscall: "rt_sigreturn"}, {Syscall: "exit_group"},
	}
	blkWorker := &SeccompThreadFilter{DefaultAction: actionJSON("trap"), FilterAction: actionJSON("allow"), Filter: vmmBasic}
	blkWorkerStrict := &SeccompThreadFilter{DefaultAction: actionJSON("kill"), FilterAction: actionJSON("allow"), Filter: vmmBasic}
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
			Filter: &SeccompFilter{
				BlkWorker: blkWorker,
				VMM:       SeccompThreadFilter{DefaultAction: actionJSON("trap"), FilterAction: actionJSON("allow"), Filter: vmmBasic},
				API:       SeccompThreadFilter{DefaultAction: actionJSON("trap"), FilterAction: actionJSON("allow"), Filter: vmmBasic},
				VCPU:      SeccompThreadFilter{DefaultAction: actionJSON("trap"), FilterAction: actionJSON("allow"), Filter: vmmBasic},
			},
		},
		"advanced": {
			Name:        "advanced",
			Description: "Firecracker v1.19.0 strict level 2 seccomp filter (KillProcess on unexpected syscalls).",
			Level:       2,
			Filter: &SeccompFilter{
				BlkWorker: blkWorkerStrict,
				VMM:       SeccompThreadFilter{DefaultAction: actionJSON("kill"), FilterAction: actionJSON("allow"), Filter: vmmBasic},
				API:       SeccompThreadFilter{DefaultAction: actionJSON("kill"), FilterAction: actionJSON("allow"), Filter: vmmBasic},
				VCPU:      SeccompThreadFilter{DefaultAction: actionJSON("kill"), FilterAction: actionJSON("allow"), Filter: vmmBasic},
			},
		},
	}
}

// NormalizeMode validates a seccomp setting ("off", "basic", "advanced", or path to a custom filter).
func SeccompNormalizeMode(mode string) (string, error) {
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
func ValidateSeccompFilterFile(path string) error {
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
		var tf SeccompThreadFilter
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
func validateCondition(c SeccompCondition) error {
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
	norm, err := SeccompNormalizeMode(mode)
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
	if err := ValidateSeccompFilterFile(path); err != nil {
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
