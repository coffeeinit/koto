// Package security holds koto security check.
package security

import (
	"os"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
	"github.com/yourorg/koto/internal/vm"
)

// Group implements koto security check.
func Group(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto security check")
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "check":
		if _, err := cli.NewFlags().Parse(args, cli.UsageByCmd["security"]); err != nil {
			return err
		}
		return check()
	case "profile":
		return errs.NotBuilt("koto security profile", "Only security check is in the v1 reference.")
	case "-h", "--help", "help":
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown security command %q. usage: koto security check", verb)
}

func check() error {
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
	if os.Geteuid() == 0 {
		util.Logf("note  running as root (needed for bridge/tap/nftables)")
	}
	exposed := 0
	for _, v := range vm.List() {
		if v.State != "running" {
			continue
		}
		for _, p := range v.Ports {
			exposed++
			util.Logf("note  exposed port 0.0.0.0:%d -> %s:%d/%s", p.Host, v.Name, p.Guest, p.Proto)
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
