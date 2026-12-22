package jailer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStageIntoChrootMakes0600FileJailerReadable(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "vmlinux")
	if err := os.WriteFile(src, []byte("kernel"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "root")
	mapped, err := StageIntoChrootFor(root, []string{src}, os.Getuid(), os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	if mapped[src] != "/vmlinux" {
		t.Fatalf("mapped = %v", mapped)
	}
	st, err := os.Stat(filepath.Join(root, "vmlinux"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm()&0o004 == 0 {
		t.Fatalf("mode %v has no other-read", st.Mode())
	}
	if st.Mode().Perm()&0o200 == 0 {
		t.Fatalf("mode %v has no owner-write for drives", st.Mode())
	}
}

func TestRemoveStaleExec(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "firecracker"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RemoveStaleExec(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "firecracker")); !os.IsNotExist(err) {
		t.Fatal("stale exec still present")
	}
	if err := RemoveStaleExec(root); err != nil {
		t.Fatal(err)
	}
}

func TestCleanStaleChroot(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"dev/net", "run"} {
		if err := os.MkdirAll(filepath.Join(root, rel), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{"dev/net/tun", "run/api.sock", "firecracker", "firecracker.pid", "vmlinux"} {
		if err := os.WriteFile(filepath.Join(root, rel), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := CleanStaleChroot(root); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"dev", "run/api.sock", "firecracker", "firecracker.pid"} {
		if _, err := os.Stat(filepath.Join(root, rel)); !os.IsNotExist(err) {
			t.Fatalf("stale %s still present", rel)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "vmlinux")); err != nil {
		t.Fatal("staged kernel must stay")
	}
	// Idempotent: second clean passes.
	if err := CleanStaleChroot(root); err != nil {
		t.Fatal(err)
	}
}
