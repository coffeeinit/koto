package vm

import (
	"os"
	"strings"

	"github.com/coffeeinit/koto/internal/state"
)

// cutEq splits KEY=VALUE.
func cutEq(s string) (string, string, bool) { return strings.Cut(s, "=") }

// stateEvent writes one event line to the state event log.
func stateEvent(typ, object, action, msg string) { state.EmitEvent(typ, object, action, msg) }

// ensureDir creates a folder with private permissions.
func ensureDir(p string) error { return os.MkdirAll(p, 0o700) }

// removeDirAll deletes a folder tree (rollback of a half-created VM).
func removeDirAll(p string) error { return os.RemoveAll(p) }

// stateJoin joins parts under the state folder.
func stateJoin(parts ...string) string { return state.StatePath(parts...) }

// guestCID is the vsock context id of the guest.
const guestCID = 3

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
