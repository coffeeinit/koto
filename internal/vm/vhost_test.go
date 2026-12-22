package vm

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func listenSock(t *testing.T, path string) net.Listener {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

func TestValidateVhostSocket(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "vu.sock")
	listenSock(t, sock)
	if err := ValidateVhostSocket("vu0", sock, 0, 0); err != nil {
		t.Fatalf("good socket: %v", err)
	}
	if err := ValidateVhostSocket("vu0", "relative.sock", 0, 0); err == nil ||
		!strings.Contains(err.Error(), "absolute") {
		t.Fatalf("relative err=%v", err)
	}
	if err := ValidateVhostSocket("vu0", filepath.Join(dir, "missing.sock"), 0, 0); err == nil ||
		!strings.Contains(err.Error(), "start the backend") {
		t.Fatalf("missing err=%v", err)
	}
	plain := filepath.Join(dir, "disk.img")
	if err := os.WriteFile(plain, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateVhostSocket("vu0", plain, 0, 0); err == nil ||
		!strings.Contains(err.Error(), "not a Unix socket") {
		t.Fatalf("plain err=%v", err)
	}
	// Shape-only validation allows a not-yet-started backend but
	// still rejects a plain file and a relative path.
	if err := ValidateVhostSocketShape("vu0", filepath.Join(dir, "later.sock")); err != nil {
		t.Fatalf("shape later: %v", err)
	}
	if err := ValidateVhostSocketShape("vu0", plain); err == nil {
		t.Fatal("shape plain accepted")
	}
}

func TestValidateVhostDrivesDuplicateAndPerms(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "vu.sock")
	listenSock(t, sock)
	v := &KotoVM{Name: "web", Mounts: []VMMount{
		{DriveID: "vu0", Socket: sock},
		{DriveID: "vu1", Socket: sock},
	}}
	if err := ValidateVhostDrives(v, 0, 0); err == nil ||
		!strings.Contains(err.Error(), "own backend socket") {
		t.Fatalf("duplicate err=%v", err)
	}
	// Socket owned by root 0600 in a traversable dir: jailer uid
	// 100000 cannot connect.
	for _, d := range []string{dir, filepath.Dir(dir)} {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		t.Fatal(err)
	}
	v.Mounts = v.Mounts[:1]
	if os.Getuid() == 0 {
		if err := ValidateVhostDrives(v, 100000, 100000); err == nil ||
			!strings.Contains(err.Error(), "cannot connect") {
			t.Fatalf("perms err=%v", err)
		}
		if err := os.Chmod(sock, 0o666); err != nil {
			t.Fatal(err)
		}
		if err := ValidateVhostDrives(v, 100000, 100000); err != nil {
			t.Fatalf("world-writable socket for jailer uid: %v", err)
		}
	}
	if !HasVhostDrive(v) {
		t.Fatal("HasVhostDrive false")
	}
}
