package guestinit

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"syscall"
)

// mountBase mounts proc, sys, dev and a tmpfs /run (overlay upper and
// config drive live there). Writable tmpfs paths are mounted later by
// mountWritableTmpfs, after the overlay pivot, so their directory
// skeleton can be read from the image itself.
// imageSkeletons are captured before any tmpfs mount hides image
// dirs: mountBase puts tmpfs on /run, which otherwise erases
// /run/mysqld (MariaDB entrypoint dies: find: '/run/mysqld': No
// such file) and any other image-shipped runtime dirs.
var imageSkeletons = map[string][]skeletonEntry{}

func mountBase() {
	for _, d := range writableTmpfs {
		imageSkeletons[d.path] = snapshotSkeleton(d.path)
	}
	_ = syscall.Mount("proc", "/proc", "proc", 0, "")
	_ = syscall.Mount("sysfs", "/sys", "sysfs", 0, "")
	_ = syscall.Mount("devtmpfs", "/dev", "devtmpfs", 0, "")
	_ = syscall.Mount("tmpfs", "/run", "tmpfs", 0, "mode=0755,size=67108864")
}

// writableTmpfs are the paths guaranteed writable on a read-only
// squashfs root. /var/cache is where nginx & friends keep temp dirs.
var writableTmpfs = []struct{ path, opts string }{
	{"/run", "mode=0755,size=67108864"},
	{"/tmp", "mode=1777,size=268435456"},
	{"/var/log", "mode=0755,size=67108864"},
	{"/var/tmp", "mode=1777,size=134217728"},
	{"/var/cache", "mode=0755,size=134217728"},
}

// mountWritableTmpfs mounts tmpfs over each writable path, preserving
// the image's directory skeleton underneath (e.g. /var/log/nginx with
// its access.log -> /dev/stdout symlink, /var/cache/nginx). Without
// this, tmpfs hides those dirs and apps fail on read-only/missing
// paths even though the image shipped them.
func mountWritableTmpfs() {
	for _, d := range writableTmpfs {
		if err := mountTmpfsWithSkeleton(d.path, d.opts); err != nil {
			guestLogf("tmpfs %s: %v", d.path, err)
		}
	}
}

// skeletonEntry is one directory or symlink from the image tree.
type skeletonEntry struct {
	rel    string
	mode   os.FileMode
	uid    int
	gid    int
	link   string // symlink target; "" for directories
	isLink bool
}

// snapshotSkeleton records dirs and symlinks under root (not regular
// files). Missing root yields no entries.
func snapshotSkeleton(root string) []skeletonEntry {
	var out []skeletonEntry
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		e := skeletonEntry{rel: rel, mode: info.Mode().Perm()}
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			e.uid, e.gid = int(st.Uid), int(st.Gid)
		}
		switch {
		case d.IsDir():
			out = append(out, e)
		case d.Type()&os.ModeSymlink != 0:
			if target, err := os.Readlink(p); err == nil {
				e.isLink, e.link = true, target
				out = append(out, e)
			}
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return out
}

// restoreSkeleton recreates recorded dirs/symlinks under root.
func restoreSkeleton(root string, entries []skeletonEntry) {
	for _, e := range entries {
		target := filepath.Join(root, e.rel)
		if e.isLink {
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			_ = os.Remove(target)
			_ = os.Symlink(e.link, target)
			_ = os.Lchown(target, e.uid, e.gid)
			continue
		}
		mode := e.mode
		if mode == 0 {
			mode = 0o755
		}
		if err := os.MkdirAll(target, mode); err == nil {
			_ = os.Chmod(target, mode)
			_ = os.Chown(target, e.uid, e.gid)
		}
	}
}

// mountTmpfsWithSkeleton mounts tmpfs at path and restores the image
// skeleton that the mount would otherwise hide.
func mountTmpfsWithSkeleton(path, opts string) error {
	entries := snapshotSkeleton(path)
	if captured, ok := imageSkeletons[path]; ok && len(captured) > len(entries) {
		entries = captured
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		return err
	}
	if err := syscall.Mount("tmpfs", path, "tmpfs", 0, opts); err != nil {
		return err
	}
	restoreSkeleton(path, entries)
	return nil
}

// copyEtc copies the image /etc to a writable tmpfs and binds it over /etc.
func copyEtc() {
	if err := copyTree("/etc", "/run/etc"); err == nil {
		_ = syscall.Mount("/run/etc", "/etc", "", syscall.MS_BIND, "")
	}
}

// makeDevLinks creates the /dev links that shell scripts expect.
func makeDevLinks() {
	links := map[string]string{
		"/dev/fd":     "/proc/self/fd",
		"/dev/stdin":  "/proc/self/fd/0",
		"/dev/stdout": "/proc/self/fd/1",
		"/dev/stderr": "/proc/self/fd/2",
	}
	for name, target := range links {
		_ = os.Symlink(target, name)
	}
	_ = os.MkdirAll("/dev/pts", 0o755)
	_ = syscall.Mount("devpts", "/dev/pts", "devpts", 0, "")
}

// readJSONFile decodes a JSON file into v.
func readJSONFile(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// copyTree copies every regular file under src into dst.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			info, _ := d.Info()
			mode := os.FileMode(0o755)
			if info != nil {
				mode = info.Mode().Perm()
			}
			if err := os.MkdirAll(target, mode); err != nil {
				return err
			}
			_ = os.Chmod(target, mode)
			if info != nil {
				if st, ok := info.Sys().(*syscall.Stat_t); ok {
					_ = os.Chown(target, int(st.Uid), int(st.Gid))
				}
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			// Preserve symlinks (e.g. /etc/nginx/modules ->
			// /usr/lib/nginx/modules); dropping them breaks apps.
			link, err := os.Readlink(p)
			if err != nil {
				return nil
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			return os.Symlink(link, target)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if err := copyFile(p, target, info.Mode().Perm()); err != nil {
			return err
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			_ = os.Chown(target, int(st.Uid), int(st.Gid))
		}
		return nil
	})
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
