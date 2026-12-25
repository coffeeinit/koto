package main

import "github.com/coffeeinit/koto/internal/errs"

// guestCmd is the clear error for koto agent / compose exec: no
// guest/node agent or daemon is shipped (official Firecracker,
// guest own /sbin/init). Bare VM: ssh yourself, ssh root@<vm-ip>
// (default user root, change in image/sshd); stats/top/health/
// debug are host-side (internal/vm/hostops.go).
func guestCmd(verb string) func(rest []string) error {
	return func(rest []string) error {
		return errs.Fail(errs.ExitUsage, "koto %s removed: no guest agent shipped (official Firecracker only, guest /sbin/init); bare VM, ssh yourself with ssh root@<vm-ip> (default user root, change user/key in image/sshd), or koto console attach / koto logs", verb)
	}
}

// removedCmd is the clear error for cut surface: never a silent
// no-op, always the core alternative.
func removedCmd(verb, hint string) error {
	return errs.Fail(errs.ExitUsage, "koto %s removed: %s", verb, hint)
}
