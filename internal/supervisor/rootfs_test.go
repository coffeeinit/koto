package supervisor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/vm"
)

// ext4 image: each VM gets its own writable copy; the shared image
// file is never handed to a VM. Squashfs stays shared read-only.
func TestVMRootfsPathExt4Copy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	img := &image.Image{Name: "postgres", Tag: "16", RootfsFormat: "ext4"}
	if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(img.Rootfs(), []byte("rootfs-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	v := &vm.KotoVM{Name: "db1"}
	got, err := vmRootfsPath(v, img)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(vm.Dir("db1"), "rootfs.ext4")
	if got != want {
		t.Fatalf("path = %s want per-VM copy %s", got, want)
	}
	// Second call (restart) reuses the same copy, preserving writes.
	if err := os.WriteFile(got, []byte("db-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := vmRootfsPath(v, img)
	if err != nil || again != want {
		t.Fatalf("restart path = %s err=%v", again, err)
	}
	b, _ := os.ReadFile(again)
	if string(b) != "db-data" {
		t.Fatalf("per-VM copy overwritten on restart: %q", b)
	}
	// Shared image untouched.
	b, _ = os.ReadFile(img.Rootfs())
	if string(b) != "rootfs-bytes" {
		t.Fatalf("shared image polluted: %q", b)
	}
	sq := &image.Image{Name: "postgres", Tag: "16", RootfsFormat: "squashfs"}
	got, err = vmRootfsPath(v, sq)
	if err != nil || got != sq.Rootfs() {
		t.Fatalf("squashfs path = %s err=%v want shared %s", got, err, sq.Rootfs())
	}
}
