package jailer

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// StageSocketIntoChroot makes a host Unix socket (a vhost-user backend
// or a UFFD handler socket) reachable from inside the jail at
// /run/<base>. A socket cannot be hardlinked or copied, and a symlink
// would point at a host path that does not exist inside the chroot, so
// the socket file is bind-mounted onto a placeholder in the chroot.
// Connecting to the bind-mounted socket reaches the backend process.
// Requires root (the supervisor already runs as root); the mount is
// removed by CleanStaleChroot/UnstageSocket before the next start.
//
// If the socket already lives inside the chroot root, no mount is
// needed: the in-chroot path is returned as-is.
func StageSocketIntoChroot(chrootRoot, hostSocket string) (string, error) {
	if rel, err := filepath.Rel(chrootRoot, hostSocket); err == nil &&
		rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "/" + filepath.ToSlash(rel), nil
	}
	info, err := os.Stat(hostSocket)
	if err != nil {
		return "", errs.Fail(errs.ExitHost, "socket %s: %v", hostSocket, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return "", errs.Fail(errs.ExitUsage, "%s is not a Unix socket; a vhost-user/UFFD backend must listen on a Unix socket", hostSocket)
	}
	runDir := filepath.Join(chrootRoot, "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		return "", errs.Fail(errs.ExitHost, "create jailer chroot run dir: %v", err)
	}
	dst := filepath.Join(runDir, filepath.Base(hostSocket))
	// A stale bind mount from a previous run must go first, or the
	// placeholder unlink below fails / the old backend stays wired.
	_ = UnstageSocket(dst)
	_ = os.Remove(dst)
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return "", errs.Fail(errs.ExitHost, "stage socket %s into jailer chroot: %v", hostSocket, err)
	}
	f.Close()
	if err := util.RunTool("mount", "--bind", hostSocket, dst); err != nil {
		_ = os.Remove(dst)
		return "", errs.Fail(errs.ExitHost,
			"bind-mount socket %s into jailer chroot at %s failed (%v); run the backend with its socket inside %s instead, or disable the jailer for this vm",
			hostSocket, dst, err, runDir)
	}
	return "/run/" + filepath.Base(hostSocket), nil
}

// UnstageSocket removes a bind mount created by StageSocketIntoChroot.
// It is a no-op when dst is not a mount point.
func UnstageSocket(dst string) error {
	if !isMountPoint(dst) {
		return nil
	}
	return util.RunTool("umount", dst)
}

// isMountPoint reports whether path is a mount point per /proc/mounts.
func isMountPoint(path string) bool {
	data, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return false
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && unescapeMountPath(fields[1]) == abs {
			return true
		}
	}
	return false
}

// unescapeMountPath decodes the octal escapes /proc/mounts uses for
// space, tab, newline and backslash in paths.
func unescapeMountPath(p string) string {
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(p)
}

// cleanStaleSockets unmounts any bind-mounted sockets left in
// <chroot>/run by a previous run so RemoveAll in cleanup and the
// jailer's own chroot setup never operate through a live mount.
func cleanStaleSockets(chrootRoot string) {
	entries, err := os.ReadDir(filepath.Join(chrootRoot, "run"))
	if err != nil {
		return
	}
	for _, e := range entries {
		_ = UnstageSocket(filepath.Join(chrootRoot, "run", e.Name()))
	}
}
