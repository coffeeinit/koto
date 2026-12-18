package guestinit

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// mountBase mounts proc, sys, dev, run and tmp. The rootfs is read-only.
func mountBase() {
	_ = syscall.Mount("proc", "/proc", "proc", 0, "")
	_ = syscall.Mount("sysfs", "/sys", "sysfs", 0, "")
	_ = syscall.Mount("devtmpfs", "/dev", "devtmpfs", 0, "")
	_ = syscall.Mount("tmpfs", "/run", "tmpfs", 0, "mode=0755,size=67108864")
	_ = syscall.Mount("tmpfs", "/tmp", "tmpfs", 0, "mode=1777,size=268435456")
	for _, d := range []struct{ path, opts string }{
		{"/var/log", "mode=0755,size=67108864"},
		{"/var/tmp", "mode=1777,size=134217728"},
	} {
		_ = os.MkdirAll(d.path, 0o755)
		_ = syscall.Mount("tmpfs", d.path, "tmpfs", 0, d.opts)
	}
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
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		return copyFile(p, target, info.Mode().Perm())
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
