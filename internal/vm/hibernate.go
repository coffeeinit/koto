package vm

import (
	"os"
	"path/filepath"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Hibernation (celld lesson, CLI-sized): an idle VM snapshots to
// disk and stops, releasing its guest RAM; only the snapshot +
// rootfs bytes remain. Wake restores the snapshot and resumes.
// Manual only in v1 — no idle watcher daemon and no wake-on-request
// proxy; those belong to koto-central, not the local CLI. The
// snapshot label is fixed ("hibernate") and replaced each time, so
// hibernating twice never accumulates snapshots.
const HibernateLabel = "hibernate"

// HibernateCmd implements koto vm hibernate NAME...
func HibernateCmd(args []string, c Cmds) error {
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmHibernate)
	}
	var firstErr error
	for _, name := range args {
		if err := hibernateOne(name, c); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func hibernateOne(name string, c Cmds) error {
	v, err := Load(name)
	if err != nil {
		return err
	}
	if v.State == "hibernated" {
		util.Outf("%s already hibernated", name)
		return nil
	}
	if v.State != "running" {
		return errs.Fail(errs.ExitFailed, "vm %s is %s, not running; only a running VM can hibernate", name, v.State)
	}
	// Replace any previous hibernation snapshot.
	_ = os.RemoveAll(SnapDir(name, HibernateLabel))
	if err := c.Snapshot([]string{"create", name, "--label", HibernateLabel}); err != nil {
		return err
	}
	if err := c.Stop([]string{name}); err != nil {
		return errs.Fail(errs.ExitFailed, "vm %s snapshot saved but stop failed: %v (still running; retry koto vm hibernate %s)", name, err, name)
	}
	v, err = Load(name)
	if err != nil {
		return err
	}
	v.State = "hibernated"
	v.PID, v.FCPID = 0, 0
	if err := Save(v); err != nil {
		return err
	}
	state.EmitEvent("vm", name, "hibernate", HibernateLabel)
	util.Outf("%s hibernated (snapshot %s, %dMiB RAM released; wake: koto vm wake %s)",
		name, HibernateLabel, v.MemoryMiB, name)
	return nil
}

// WakeCmd implements koto vm wake NAME...
func WakeCmd(args []string, c Cmds) error {
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmWake)
	}
	var firstErr error
	for _, name := range args {
		if err := wakeOne(name, c); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func wakeOne(name string, c Cmds) error {
	v, err := Load(name)
	if err != nil {
		return err
	}
	if v.State == "running" {
		util.Outf("%s already running", name)
		return nil
	}
	if v.State != "hibernated" {
		return errs.Fail(errs.ExitFailed, "vm %s is %s, not hibernated; use koto start %s", name, v.State, name)
	}
	if !util.FileExists(filepath.Join(SnapDir(name, HibernateLabel), "snapshot.json")) {
		return errs.Fail(errs.ExitFailed, "vm %s is hibernated but snapshot %q is missing; start fresh with koto start %s", name, HibernateLabel, name)
	}
	// Restore refuses running/paused VMs; hibernated passes. It
	// starts the supervisor, which marks the record running.
	if err := c.Snapshot([]string{"restore", name, "--label", HibernateLabel}); err != nil {
		return err
	}
	state.EmitEvent("vm", name, "wake", HibernateLabel)
	util.Outf("%s waking from hibernation snapshot", name)
	return nil
}
