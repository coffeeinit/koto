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
	// jailerDefault: no explicit request. The jailer is enabled when a
	// usable binary is present, and creation falls back to unjailed
	// Firecracker with a warning when it is not.
	jailerDefault jailerChoice = iota
	// jailerOn: --jailer, jailer: true, or a jailer-only flag such as
	// --jailer-uid/--cpuset. Fails closed when no usable jailer exists:
	// explicitly requested isolation is never silently dropped.
	jailerOn
	// jailerOff: --no-jailer, --jailer=false, or jailer: false.
	jailerOff
)

// resolveJailer decides jailer enablement for a new VM from the user's
// choice and a jailer probe. warning is non-empty only for the default
// fallback; the caller prints it once the VM record exists.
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
	default: // jailerDefault
		if a.Usable {
			return true, "", nil
		}
		return false, "warn  " + a.Reason +
			"; creating this VM without jailer isolation — install jailer from the Firecracker v" + fc.TargetVersion +
			" release for the default chroot/uid-drop sandbox (see koto doctor), or pass --no-jailer to opt out explicitly", nil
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
