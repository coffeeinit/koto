// Package state holds the KOTO_HOME folder layout and the event log wrapper.
package state

import (
	"os"
	"path/filepath"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/events"
)

// Home returns the state folder. KOTO_HOME wins; the default is /var/lib/koto.
func Home() string {
	if h := os.Getenv("KOTO_HOME"); h != "" {
		return h
	}
	return "/var/lib/koto"
}

// StatePath joins parts under the state folder.
func StatePath(parts ...string) string {
	return filepath.Join(append([]string{Home()}, parts...)...)
}

// EnsureHome creates the state folders with private permissions.
func EnsureHome() error {
	if err := os.MkdirAll(Home(), 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "cannot create state dir %s: %v (try sudo koto install)", Home(), err)
	}
	_ = os.Chmod(Home(), 0o700)
	for _, d := range []string{"images", "vms", "volumes", "networks", "network-groups", "kernels", "profiles", "jailer", "blobs", "tmp"} {
		if err := os.MkdirAll(StatePath(d), 0o700); err != nil {
			return errs.Fail(errs.ExitFailed, "cannot create state dir: %v", err)
		}
		_ = os.Chmod(StatePath(d), 0o700)
	}
	return nil
}

// EmitEvent writes one line to the event log under the state folder.
func EmitEvent(typ, object, action, msg string) {
	events.Emit(StatePath("events.log"), typ, object, action, msg)
}
