package util

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/coffeeinit/koto/internal/errs"
)

// RequireRoot stops a command that needs root for bridge, tap, nftables or KVM.
func RequireRoot(op string) error {
	if os.Geteuid() != 0 {
		return errs.Fail(errs.ExitHost, "%s needs root (bridge/tap/nftables/KVM access); try sudo", op)
	}
	return nil
}

// LookTool finds a host program on PATH.
func LookTool(name string) (string, error) {
	p, err := exec.LookPath(name)
	if err != nil {
		return "", errs.Fail(errs.ExitHost, "missing tool %q on the host; run koto doctor to see everything koto needs", name)
	}
	return p, nil
}

// RunTool runs a host program and discards its output.
func RunTool(name string, args ...string) error {
	_, err := RunToolOut(name, args...)
	return err
}

// RunToolOut runs a host program and returns its combined output.
func RunToolOut(name string, args ...string) (string, error) {
	p, err := LookTool(name)
	if err != nil {
		return "", err
	}
	out, err := exec.Command(p, args...).CombinedOutput()
	if err != nil {
		return string(out), errs.Fail(errs.ExitHost, "%s %s: %v\n%s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// RunToolIn runs a host program with stdin text.
func RunToolIn(stdin, name string, args ...string) error {
	p, err := LookTool(name)
	if err != nil {
		return err
	}
	cmd := exec.Command(p, args...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return errs.Fail(errs.ExitHost, "%s: %v\n%s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// PidAlive reports whether a process id still exists.
func PidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

// PidMatches reports whether pid is alive and its /proc cmdline contains
// every needle — guards against PID reuse after a supervisor dies.
func PidMatches(pid int, needles ...string) bool {
	if !PidAlive(pid) {
		return false
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	cmd := strings.ReplaceAll(string(b), "\x00", " ")
	for _, n := range needles {
		if !strings.Contains(cmd, n) {
			return false
		}
	}
	return true
}

// SelfPath returns the path of the running koto binary.
func SelfPath() string {
	p, err := os.Executable()
	if err != nil {
		return os.Args[0]
	}
	return p
}
