package supervisor

import (
	"fmt"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

// guestSignal requests graceful shutdown via official Firecracker SendCtrlAltDel.
// No guest agent signal path; guest /sbin/init handles power button.
func guestSignal(v *vm.KotoVM, sig string) error {
	_ = sig
	return fc.NewClient(vm.APIPath(v.Name)).PutAction("SendCtrlAltDel")
}

// StopOne stops one VM. It sends the image stop signal, waits up to timeout
// seconds, then kills the Firecracker process.
func StopOne(v *vm.KotoVM, timeout int) error {
	if v.State == "created" || v.State == "exited" {
		return nil
	}
	if v.State == "starting" {
		// No guest to signal yet: mark stop-requested (supervisor
		// honours it between restarts) and kill the supervisor /
		// Firecracker if they have recorded pids.
		v.StopRequested = true
		if err := vm.Save(v); err != nil {
			return err
		}
		KillProcess(v)
		for i := 0; i < 15; i++ {
			cur, err := vm.Load(v.Name)
			if err != nil {
				return err
			}
			if cur.State == "exited" {
				return nil
			}
			if cur.PID > 0 && !util.PidAlive(cur.PID) {
				cur.State = "exited"
				cur.ExitReason = "stopped"
				cur.FinishedAt = util.NowStamp()
				return vm.Save(cur)
			}
			time.Sleep(200 * time.Millisecond)
		}
		return errs.Fail(errs.ExitFailed, "vm %s is still starting after stop; retry koto stop %s", v.Name, v.Name)
	}
	img, err := image.ResolveImage(v.Image)
	if err != nil {
		return err
	}
	if v.State == "paused" {
		_ = fc.NewClient(vm.APIPath(v.Name)).SetState("Resumed")
	}
	v.StopRequested = true
	if err := vm.Save(v); err != nil {
		return err
	}
	sig := v.StopSignal
	if sig == "" {
		sig = img.Config.StopSignal
	}
	if sig == "" {
		sig = "SIGTERM"
	}
	if err := guestSignal(v, sig); err != nil {
		util.Logf("warn  stop %s: guest signal %s failed (%v); waiting then killing", v.Name, sig, err)
	}
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	for time.Now().Before(deadline) {
		v, err = vm.Load(v.Name)
		if err != nil {
			return err
		}
		if v.State == "exited" {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	KillProcess(v)
	for i := 0; i < 15; i++ {
		v, _ = vm.Load(v.Name)
		if v == nil || v.State == "exited" {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errs.Fail(errs.ExitFailed, "vm %s is still %s after stop timeout and kill", v.Name, v.State)
}

// WaitVMState polls until the VM reaches want, or fails when it exits first.
func WaitVMState(name, want string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		v, err := vm.Load(name)
		if err != nil {
			return err
		}
		if v.State == want {
			return nil
		}
		if v.State == "exited" {
			return errs.Fail(errs.ExitFailed, "vm %s exited before reaching %s (see: koto logs %s)", name, want, name)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errs.Fail(errs.ExitFailed, "vm %s did not reach %s within %s", name, want, timeout)
}

func validTimeout(timeout int) error {
	if timeout < 0 {
		return errs.Fail(errs.ExitUsage, "timeout must be >= 0 seconds")
	}
	return nil
}

// CmdStart implements koto start NAME...
func CmdStart(rest []string) error {
	args, err := cli.NewFlags().Parse(rest, cli.UsageByCmd["start"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageStart)
	}
	for _, name := range args {
		if err := withVMLock(name, func() error { return startOne(name) }); err != nil {
			return err
		}
	}
	return nil
}

// withVMLock runs fn under the per-VM lifecycle lock.
func withVMLock(name string, fn func() error) error {
	unlock, err := vm.LockVM(name)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

func startOne(name string) error {
	{
		v, err := vm.Load(name)
		if err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			return errs.Fail(errs.ExitFailed, "vm %s is already running", name)
		}
		if v.State == "starting" {
			return errs.Fail(errs.ExitFailed, "vm %s is already starting (koto ps; koto logs %s)", name, name)
		}
		if err := StartVM(v, false); err != nil {
			return err
		}
		if err := WaitVMState(name, "running", 30*time.Second); err != nil {
			return err
		}
		util.Outf("%s", name)
	}
	return nil
}

// CmdStop implements koto stop [-t SECONDS] NAME...
func CmdStop(rest []string) error {
	timeout := 10
	fs := cli.NewFlags()
	fs.Int("t,time", &timeout)
	args, err := fs.Parse(rest, cli.UsageByCmd["stop"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageStop)
	}
	if err := validTimeout(timeout); err != nil {
		return err
	}
	var firstErr error
	for _, name := range args {
		err := withVMLock(name, func() error {
			v, err := vm.Load(name)
			if err != nil {
				return err
			}
			return StopOne(v, timeout)
		})
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		state.EmitEvent("vm", name, "stop", "")
		util.Outf("%s", name)
	}
	return firstErr
}

// CmdRestart implements koto restart [-t SECONDS] NAME...
func CmdRestart(rest []string) error {
	timeout := 10
	fs := cli.NewFlags()
	fs.Int("t,time", &timeout)
	args, err := fs.Parse(rest, cli.UsageByCmd["restart"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageRestart)
	}
	if err := validTimeout(timeout); err != nil {
		return err
	}
	for _, name := range args {
		if err := withVMLock(name, func() error { return restartOne(name, timeout) }); err != nil {
			return err
		}
	}
	return nil
}

func restartOne(name string, timeout int) error {
	v, err := vm.Load(name)
	if err != nil {
		return err
	}
	if err := StopOne(v, timeout); err != nil {
		return err
	}
	v, err = vm.Load(name)
	if err != nil {
		return err
	}
	if err := StartVM(v, false); err != nil {
		return err
	}
	// StartVM only spawns the supervisor; restart must not report
	// success until the VM is actually running (or has exited).
	if err := WaitVMState(name, "running", 30*time.Second); err != nil {
		return err
	}
	state.EmitEvent("vm", name, "restart", "")
	util.Outf("%s", name)
	return nil
}

// CmdKill implements koto kill [-s SIGNAL] NAME...
func CmdKill(rest []string) error {
	sig := "KILL"
	fs := cli.NewFlags()
	fs.Str("s,signal", &sig)
	args, err := fs.Parse(rest, cli.UsageByCmd["kill"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageKill)
	}
	for _, name := range args {
		if err := withVMLock(name, func() error { return killOne(name, sig) }); err != nil {
			return err
		}
	}
	return nil
}

func killOne(name, sig string) error {
	{
		v, err := vm.Load(name)
		if err != nil {
			return err
		}
		if v.State != "running" && v.State != "paused" {
			return errs.Fail(errs.ExitFailed, "vm %s is not running", name)
		}
		if !validSignal(sig) {
			return errs.Fail(errs.ExitUsage, "invalid signal %q (e.g. KILL, TERM, SIGTERM, 9)", sig)
		}
		v.StopRequested = true
		if err := vm.Save(v); err != nil {
			return err
		}
		if v.State == "paused" {
			_ = fc.NewClient(vm.APIPath(name)).SetState("Resumed")
		}
		// kill (default KILL) must stop the Firecracker process, not
		// just signal the guest workload. Explicit non-KILL signals
		// are delivered to the workload only.
		if sig == "KILL" || sig == "SIGKILL" || sig == "9" {
			KillProcess(v)
			if err := WaitVMState(name, "exited", 10*time.Second); err != nil {
				return err
			}
		} else if err := guestSignal(v, sig); err != nil {
			return err
		}
		state.EmitEvent("vm", name, "kill", sig)
		util.Outf("%s", name)
	}
	return nil
}

// CmdPause implements koto pause NAME...
func CmdPause(rest []string) error { return pauseUnpause(rest, true) }

// CmdUnpause implements koto unpause NAME...
func CmdUnpause(rest []string) error { return pauseUnpause(rest, false) }

func pauseUnpause(rest []string, pause bool) error {
	usage, verb, want, next := cli.UsageByCmd["pause"], "pause", "running", "paused"
	if !pause {
		usage, verb, want, next = cli.UsageByCmd["unpause"], "unpause", "paused", "running"
	}
	args, err := cli.NewFlags().Parse(rest, usage)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageRoot, verb)
	}
	for _, name := range args {
		if err := withVMLock(name, func() error {
			return pauseOne(name, pause, verb, want, next)
		}); err != nil {
			return err
		}
	}
	return nil
}

func pauseOne(name string, pause bool, verb, want, next string) error {
	{
		v, err := vm.Load(name)
		if err != nil {
			return err
		}
		if v.State != want {
			return errs.Fail(errs.ExitFailed, "vm %s is %s, not %s", name, v.State, want)
		}
		fcState := "Resumed"
		if pause {
			fcState = "Paused"
		}
		if err := fc.NewClient(vm.APIPath(name)).SetState(fcState); err != nil {
			return err
		}
		v.State = next
		_ = vm.Save(v)
		state.EmitEvent("vm", name, verb, "")
		util.Outf("%s", name)
	}
	return nil
}

// CmdWait implements koto wait NAME... It blocks until each VM exits and prints its exit code.
func CmdWait(rest []string) error {
	args, err := cli.NewFlags().Parse(rest, cli.UsageByCmd["wait"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageWait)
	}
	for _, name := range args {
		for {
			v, err := vm.Load(name)
			if err != nil {
				return err
			}
			if v.State == "created" {
				return errs.Fail(errs.ExitFailed, "vm %s has not been started", name)
			}
			if v.State == "exited" {
				code := 0
				if v.ExitCode != nil {
					code = *v.ExitCode
				}
				util.Outf("%d", code)
				break
			}
			time.Sleep(300 * time.Millisecond)
		}
	}
	return nil
}

// Unused helper kept so fmt stays referenced when messages are trimmed later.
var _ = fmt.Sprint

func validSignal(sig string) bool {
	s := sig
	if len(s) > 3 && s[:3] == "SIG" {
		s = s[3:]
	}
	switch s {
	case "HUP", "INT", "QUIT", "TERM", "KILL", "USR1", "USR2", "PIPE", "ALRM", "CONT", "STOP":
		return true
	}
	if len(s) == 1 && s[0] >= '1' && s[0] <= '9' {
		return true
	}
	return false
}
