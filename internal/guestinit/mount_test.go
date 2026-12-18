package guestinit

import (
	"os"
	"path/filepath"
	"testing"
)

// Nginx shape: tmpfs over /var/log must not hide /var/log/nginx and
// its access.log -> /dev/stdout symlink; same for /var/cache/nginx.
func TestSkeletonPreservesNginxDirs(t *testing.T) {
	src := t.TempDir()
	for _, d := range []string{"log/nginx", "cache/nginx/client_temp"} {
		if err := os.MkdirAll(filepath.Join(src, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/dev/stdout", filepath.Join(src, "log/nginx/access.log")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "log/nginx/regular.log"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	dst := t.TempDir()
	restoreSkeleton(dst, snapshotSkeleton(src))

	for _, d := range []string{"log/nginx", "cache/nginx/client_temp"} {
		if info, err := os.Stat(filepath.Join(dst, d)); err != nil || !info.IsDir() {
			t.Fatalf("missing skeleton dir %s: %v", d, err)
		}
	}
	target, err := os.Readlink(filepath.Join(dst, "log/nginx/access.log"))
	if err != nil || target != "/dev/stdout" {
		t.Fatalf("access.log symlink = %q, %v", target, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "log/nginx/regular.log")); !os.IsNotExist(err) {
		t.Fatalf("regular files should not be skeleton-copied: %v", err)
	}
	if got := snapshotSkeleton(filepath.Join(src, "does-not-exist")); len(got) != 0 {
		t.Fatalf("missing root skeleton = %+v", got)
	}
}
