package util

import (
	"os"
	"path/filepath"
	"testing"
)

func writeSparse(t *testing.T, path string, size int64) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("koto"), 0); err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func TestLinkOrCloneOnePhysicalFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "vmlinux")
	writeSparse(t, src, 8<<20)
	for _, name := range []string{"a/vmlinux", "b/vmlinux", "c/vmlinux"} {
		if err := LinkOrClone(src, filepath.Join(dir, name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// 4 names, 1 inode, charged once by DirSize.
	if !SameFile(src, filepath.Join(dir, "a/vmlinux")) {
		t.Fatal("hardlink dedup failed: different inodes")
	}
	if got := LinkCount(src); got != 4 {
		t.Fatalf("nlink = %d, want 4", got)
	}
	alloc := AllocatedBytes(src)
	if got := DirSize(dir); got > alloc+64<<10 {
		t.Fatalf("DirSize = %d, want ~one file (%d)", got, alloc)
	}
	// Cloning over one name must not truncate the shared file.
	other := filepath.Join(dir, "other")
	os.WriteFile(other, []byte("x"), 0o600)
	if err := CloneFile(other, filepath.Join(dir, "a/vmlinux"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(src); st.Size() != 8<<20 {
		t.Fatalf("shared kernel truncated to %d", st.Size())
	}
}

func TestCloneFileSparse(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "rootfs.ext4")
	writeSparse(t, src, 64<<20)
	dst := filepath.Join(dir, "copy.ext4")
	if err := CloneFile(src, dst, 0o600); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(dst); st.Size() != 64<<20 {
		t.Fatalf("size = %d", st.Size())
	}
	if alloc := AllocatedBytes(dst); alloc > 4<<20 {
		t.Fatalf("sparse clone allocated %d bytes for mostly-hole file", alloc)
	}
}
