// Package security holds the Koto host security audit (koto security check).
package security

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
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

// Group implements koto security check. Seccomp profile CRUD was
// removed (dispatch clear-errors it): seccomp mode is baked/flagged
// per VM (--seccomp), and the live filter helpers are in internal/fc.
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
		return errs.Fail(errs.ExitUsage, "security profile removed: only koto security check; seccomp mode is baked/flagged per VM (--seccomp), no profile CRUD")
	case "-h", "--help", "help":
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown security command %q. usage: koto security check", verb)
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
	if a := fc.ProbeSeccompiler(); a.Usable {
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
				emit("warn", "image %s bakes OPEN outbound egress (networking.firewall mode: allow-all); VMs from it can reach the internet", img.Name)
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
