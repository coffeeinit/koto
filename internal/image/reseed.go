package image

import (
	"os"
	"path/filepath"
	"strings"
)

// ReseedRootfsIdentity strips per-machine identity baked into a
// rootfs before it is packed into an image, so every VM cloned or
// created from the image generates its own instead of sharing the
// build machine's:
//
//   - /etc/machine-id and /var/lib/dbus/machine-id are emptied
//     (systemd/dbus regenerate a fresh ID at first boot);
//   - SSH host keys (/etc/ssh/ssh_host_*) are removed (sshd or
//     ssh-keygen -A regenerates per-VM keys; a shared host key
//     across clones would defeat host authentication);
//   - /etc/hostname is removed (the guest hostname comes from the
//     per-VM config drive, set by /koto-init at boot);
//   - saved RNG seeds (systemd/urandom random-seed,
//     credential.secret) are removed so clones do not replay the
//     same entropy stream.
//
// It returns the rootfs-relative paths it reset or removed. Paths
// whose parent components are symlinks are skipped: a pulled rootfs
// must never redirect identity stripping onto the host filesystem
// (e.g. etc/ssh -> /etc/ssh). User keys (root/.ssh, authorized_keys)
// are not host identity and are left untouched.
func ReseedRootfsIdentity(root string) ([]string, error) {
	var changed []string
	empty := []string{"etc/machine-id", "var/lib/dbus/machine-id"}
	remove := []string{
		"etc/hostname",
		"var/lib/systemd/random-seed",
		"var/lib/systemd/credential.secret",
		"var/lib/urandom/random-seed",
		"etc/random-seed",
	}
	for _, rel := range empty {
		p, ok := safeRootfsPath(root, rel)
		if !ok {
			continue
		}
		st, err := os.Lstat(p)
		if err != nil {
			continue // absent: first boot generates it
		}
		if st.Mode()&os.ModeSymlink != 0 {
			// A symlink to /etc/machine-id (the dbus convention)
			// is fine once the target is emptied; a symlink
			// anywhere else must not be followed onto the host.
			if target, terr := os.Readlink(p); terr == nil &&
				(target == "/etc/machine-id" || target == "../../etc/machine-id") {
				continue
			}
			if err := os.Remove(p); err != nil {
				return changed, err
			}
		} else if st.Size() == 0 {
			continue
		}
		if err := os.WriteFile(p, nil, 0o444); err != nil {
			return changed, err
		}
		changed = append(changed, rel)
	}
	if dir, ok := safeRootfsPath(root, "etc/ssh"); ok {
		// The directory itself must not be a symlink either:
		// reading through etc/ssh -> /etc/ssh would list (and
		// delete) the host's host keys.
		if st, err := os.Lstat(dir); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return changed, err
			}
			for _, e := range entries {
				if !strings.HasPrefix(e.Name(), "ssh_host_") {
					continue
				}
				if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
					return changed, err
				}
				changed = append(changed, "etc/ssh/"+e.Name())
			}
		}
	}
	for _, rel := range remove {
		p, ok := safeRootfsPath(root, rel)
		if !ok {
			continue
		}
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		if err := os.RemoveAll(p); err != nil {
			return changed, err
		}
		changed = append(changed, rel)
	}
	return changed, nil
}

// safeRootfsPath joins rel under root, refusing (ok=false) when any
// existing parent component of rel is a symlink, so operations on
// the result cannot escape the rootfs onto the host.
func safeRootfsPath(root, rel string) (string, bool) {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	cur := root
	for _, part := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if err != nil {
			return "", false
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return "", false
		}
	}
	return filepath.Join(root, filepath.FromSlash(rel)), true
}
