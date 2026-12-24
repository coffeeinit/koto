// Package state holds the KOTO_HOME folder layout and the event log wrapper.
package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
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
	_ = os.MkdirAll(Home(), 0o700)
	f, err := os.OpenFile(StatePath("events.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(map[string]string{
		"time": time.Now().UTC().Format(time.RFC3339),
		"type": typ, "object": object, "action": action, "msg": msg,
	})
	_, _ = f.Write(append(b, '\n'))
}
