package vm

import (
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/jailer"
)

// jailerChoice is what the user asked for when creating a NEW VM.
// Existing VM records are never re-decided: their stored Jailer spec
// (or lack of one) is honoured as-is at start time.
type jailerChoice int

const (
	// jailerDefault: no explicit request. The jailer is required:
	// creation fails closed when no usable binary is present, so a
	// new VM is never silently unjailed. --no-jailer is the only
	// opt-out, and it is persisted (KotoVM.JailerOptOut).
	jailerDefault jailerChoice = iota
	// jailerOn: --jailer, jailer: true, or a jailer-only flag such as
	// --jailer-uid/--cpuset. Fails closed when no usable jailer exists:
	// explicitly requested isolation is never silently dropped.
	jailerOn
	// jailerOff: --no-jailer, --jailer=false, or jailer: false.
	jailerOff
)

// resolveJailer decides jailer enablement for a new VM from the user's
// choice and a jailer probe. Default and explicit-on both fail
// closed when the jailer is unavailable; only jailerOff creates an
// unjailed VM. warning is retained for caller compatibility and is
// always empty now (no warned fallback).
func resolveJailer(choice jailerChoice, a jailer.Availability) (enabled bool, warning string, err error) {
	switch choice {
	case jailerOff:
		return false, "", nil
	case jailerOn:
		if a.Usable {
			return true, "", nil
		}
		return false, "", errs.Fail(errs.ExitHost,
			"jailer was requested but is unavailable: %s; install jailer from the Firecracker v%s release, or pass --no-jailer to create the VM without it",
			a.Reason, fc.TargetVersion)
	default: // jailerDefault: fail closed, never silently unjailed
		if a.Usable {
			return true, "", nil
		}
		return false, "", errs.Fail(errs.ExitHost,
			"jailer is required by default but is unavailable: %s; install jailer from the Firecracker v%s release for the default chroot/uid-drop sandbox (see koto doctor), or pass --no-jailer to explicitly create this VM without jailer isolation",
			a.Reason, fc.TargetVersion)
	}
}

// syncJailerSpec makes the persisted sidecar spec match a new VM's
// record: saved when jailed, removed when not, so a stale spec from a
// removed VM of the same name cannot change this VM's isolation.
func syncJailerSpec(name string, spec *jailer.Spec) {
	if spec != nil {
		_ = jailer.SaveSpec(name, *spec)
	} else {
		_ = jailer.RemoveSpec(name)
	}
}
