package main

import "github.com/coffeeinit/koto/internal/errs"

// guestCmd is the clear error for the only Docker-v1 verbs that
// cannot work without a guest agent: exec/cp/stats/top/health/
// debug/agent. Official Firecracker has no guest exec API and koto
// ships no koto-init/guestagent; the guest runs its own /sbin/init.
// Everything else in the Docker-v1 surface works host-side.
func guestCmd(verb string) func(rest []string) error {
	return func(rest []string) error {
		return errs.Fail(errs.ExitUsage, "koto %s needs a guest agent, which koto does not ship (official Firecracker only, guest /sbin/init); use SSH or koto console attach / koto logs", verb)
	}
}
