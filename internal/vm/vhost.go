package vm

import (
	"os"
	"path/filepath"
	"syscall"

	"github.com/coffeeinit/koto/internal/errs"
)

// ValidateVhostSocket checks a vhost-user block backend socket path
// before it is recorded or handed to Firecracker. Firecracker connects
// to the socket at drive creation and negotiates features immediately,
// so a missing, relative or non-socket path otherwise fails late with
// an opaque API error. Each vhost-user device needs its own socket:
// the protocol has no way to demultiplex devices sharing one
// (docs/api_requests/block-vhost-user.md). uid/gid, when > 0, are the
// jailer identity Firecracker will connect as; the socket and its
// parent directories must be usable by that identity.
func ValidateVhostSocket(driveID, socket string, uid, gid int) error {
	if !filepath.IsAbs(socket) {
		return errs.Fail(errs.ExitUsage,
			"drive %s: vhost-user socket %q must be an absolute path to the backend's Unix socket", driveID, socket)
	}
	if len(socket) > 107 {
		return errs.Fail(errs.ExitUsage,
			"drive %s: vhost-user socket path %q is %d bytes; Unix socket paths are limited to 107", driveID, socket, len(socket))
	}
	info, err := os.Stat(socket)
	if err != nil {
		return errs.Fail(errs.ExitUsage,
			"drive %s: vhost-user backend socket %s: %v (start the backend first; it must be listening before the vm starts)",
			driveID, socket, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return errs.Fail(errs.ExitUsage,
			"drive %s: %s is not a Unix socket; a vhost-user drive needs the backend's listening socket, not a backing file (use --path for a file-backed drive)",
			driveID, socket)
	}
	if uid > 0 || gid > 0 {
		if err := checkSocketAccess(driveID, socket, info, uid, gid); err != nil {
			return err
		}
	}
	return nil
}

// checkSocketAccess verifies the jailer uid/gid can traverse the
// socket's parent directories and read/write the socket itself.
// Connecting to a Unix socket needs write permission on the socket
// file; Firecracker runs as the jailer uid/gid inside the chroot.
func checkSocketAccess(driveID, socket string, info os.FileInfo, uid, gid int) error {
	for dir := filepath.Dir(socket); ; dir = filepath.Dir(dir) {
		di, err := os.Stat(dir)
		if err != nil {
			return errs.Fail(errs.ExitUsage, "drive %s: vhost-user socket parent %s: %v", driveID, dir, err)
		}
		if !permAllows(di, uid, gid, 0o111) {
			return errs.Fail(errs.ExitUsage,
				"drive %s: jailer uid %d/gid %d cannot traverse %s to reach vhost-user socket %s; chmod +x the directory or move the socket",
				driveID, uid, gid, dir, socket)
		}
		if dir == "/" {
			break
		}
	}
	if !permAllows(info, uid, gid, 0o222) {
		return errs.Fail(errs.ExitUsage,
			"drive %s: jailer uid %d/gid %d cannot connect to vhost-user socket %s (mode %s); chown it to the jailer uid/gid or chmod it writable",
			driveID, uid, gid, socket, info.Mode().Perm())
	}
	return nil
}

// permAllows reports whether uid/gid has any of the permission class
// bits in mask (owner/group/other triplets) on info.
func permAllows(info os.FileInfo, uid, gid int, mask os.FileMode) bool {
	perm := info.Mode().Perm()
	if perm&mask&0o007 != 0 {
		return true
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	if int(st.Uid) == uid && perm&mask&0o700 != 0 {
		return true
	}
	if int(st.Gid) == gid && perm&mask&0o070 != 0 {
		return true
	}
	return false
}

// ValidateVhostDrives checks every socket drive on a VM record:
// each socket is valid for the given jailer identity (0,0 = unjailed)
// and no two drives share one backend socket.
func ValidateVhostDrives(v *KotoVM, uid, gid int) error {
	seen := map[string]string{}
	for i, m := range v.Mounts {
		if m.Socket == "" {
			continue
		}
		id := m.DriveID
		if id == "" {
			id = "drive"
		}
		_ = i
		if prev, dup := seen[m.Socket]; dup {
			return errs.Fail(errs.ExitUsage,
				"drives %s and %s share vhost-user socket %s; each vhost-user device needs its own backend socket",
				prev, id, m.Socket)
		}
		seen[m.Socket] = id
		if err := ValidateVhostSocket(id, m.Socket, uid, gid); err != nil {
			return err
		}
	}
	return nil
}

// HasVhostDrive reports whether the VM record carries any vhost-user
// drive. Firecracker only allows hotplugging a vhost-user device to a
// VM booted with one (guest memory must be memfd-backed), and cannot
// snapshot a VM that has one.
func HasVhostDrive(v *KotoVM) bool {
	for _, m := range v.Mounts {
		if m.Socket != "" {
			return true
		}
	}
	return false
}

// ValidateVhostSocketShape checks only the path shape (absolute,
// length, socket-if-present). Attaching to a stopped VM may precede
// starting the backend; existence and permissions are enforced when
// the VM starts and on live attach, when Firecracker connects.
func ValidateVhostSocketShape(driveID, socket string) error {
	if !filepath.IsAbs(socket) {
		return errs.Fail(errs.ExitUsage,
			"drive %s: vhost-user socket %q must be an absolute path to the backend's Unix socket", driveID, socket)
	}
	if len(socket) > 107 {
		return errs.Fail(errs.ExitUsage,
			"drive %s: vhost-user socket path %q is %d bytes; Unix socket paths are limited to 107", driveID, socket, len(socket))
	}
	if info, err := os.Stat(socket); err == nil && info.Mode()&os.ModeSocket == 0 {
		return errs.Fail(errs.ExitUsage,
			"drive %s: %s exists and is not a Unix socket; a vhost-user drive needs the backend's listening socket, not a backing file (use --path for a file-backed drive)",
			driveID, socket)
	}
	return nil
}
