package util

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// Storage optimisation: one physical file per artifact.
//
// CloneFile creates dst as a reflink (FICLONE, copy-on-write) when the
// filesystem supports it, else a sparse copy that skips holes. The
// destination is unlinked first, so cloning over a hardlinked file
// never truncates the shared inode other names point at.
//
// LinkOrClone hardlinks dst to src when possible (same filesystem):
// many names, exactly one physical file. It falls back to CloneFile
// across filesystems. Use it for immutable artifacts only (kernels,
// image rootfs): writing through one name would write through all.

const ficlone = 0x40049409 // FICLONE ioctl

// CloneFile reflink/sparse-copies src to dst with the given mode.
func CloneFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	_ = os.Remove(dst) // never truncate a possibly-hardlinked inode
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, out.Fd(), ficlone, in.Fd()); errno == 0 {
		return out.Chmod(mode)
	}
	// Sparse copy: copy data extents, seek over holes.
	if err := sparseCopy(in, out, info.Size()); err != nil {
		return err
	}
	return out.Chmod(mode)
}

func sparseCopy(in, out *os.File, size int64) error {
	const (
		seekData = 3 // SEEK_DATA
		seekHole = 4 // SEEK_HOLE
	)
	pos := int64(0)
	for pos < size {
		data, err := in.Seek(pos, seekData)
		if err != nil { // ENXIO: rest is a hole
			break
		}
		hole, err := in.Seek(data, seekHole)
		if err != nil {
			hole = size
		}
		if _, err := in.Seek(data, io.SeekStart); err != nil {
			return err
		}
		if _, err := out.Seek(data, io.SeekStart); err != nil {
			return err
		}
		if _, err := io.CopyN(out, in, hole-data); err != nil {
			return err
		}
		pos = hole
	}
	return out.Truncate(size)
}

// LinkOrClone makes dst another name for src's single physical file
// (hardlink), falling back to a reflink/sparse clone.
func LinkOrClone(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	_ = os.Remove(dst)
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	return CloneFile(src, dst, mode)
}

// SameFile reports whether two paths are the same physical file.
func SameFile(a, b string) bool {
	ia, err1 := os.Stat(a)
	ib, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(ia, ib)
}

// LinkCount returns the hardlink count of path (1 when unknown).
func LinkCount(path string) uint64 {
	info, err := os.Stat(path)
	if err != nil {
		return 1
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink > 0 {
		return uint64(st.Nlink)
	}
	return 1
}

// AllocatedBytes returns bytes actually allocated on disk (sparse-aware).
func AllocatedBytes(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Blocks * 512
	}
	return info.Size()
}
