package image

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeRootfsFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReseedRootfsIdentity(t *testing.T) {
	root := t.TempDir()
	writeRootfsFile(t, filepath.Join(root, "etc/machine-id"), "0123456789abcdef0123456789abcdef\n")
	writeRootfsFile(t, filepath.Join(root, "etc/hostname"), "buildhost\n")
	writeRootfsFile(t, filepath.Join(root, "etc/ssh/ssh_host_rsa_key"), "PRIVATE")
	writeRootfsFile(t, filepath.Join(root, "etc/ssh/ssh_host_rsa_key.pub"), "ssh-rsa AAAA")
	writeRootfsFile(t, filepath.Join(root, "etc/ssh/ssh_host_ed25519_key"), "PRIVATE")
	writeRootfsFile(t, filepath.Join(root, "etc/ssh/sshd_config"), "Port 22\n")
	writeRootfsFile(t, filepath.Join(root, "var/lib/systemd/random-seed"), "seed")
	writeRootfsFile(t, filepath.Join(root, "var/lib/dbus/machine-id"), "0123456789abcdef0123456789abcdef\n")
	writeRootfsFile(t, filepath.Join(root, "root/.ssh/authorized_keys"), "ssh-ed25519 AAAA user")

	changed, err := ReseedRootfsIdentity(root)
	if err != nil {
		t.Fatalf("ReseedRootfsIdentity: %v", err)
	}
	for _, want := range []string{"etc/machine-id", "etc/hostname", "etc/ssh/ssh_host_rsa_key", "var/lib/systemd/random-seed"} {
		found := false
		for _, c := range changed {
			if c == want {
				found = true
			}
		}
		if !found {
			t.Errorf("changed %v missing %q", changed, want)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(root, "etc/machine-id")); len(data) != 0 {
		t.Errorf("machine-id not emptied: %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "var/lib/dbus/machine-id")); len(data) != 0 {
		t.Errorf("dbus machine-id not emptied: %q", data)
	}
	for _, gone := range []string{"etc/hostname", "etc/ssh/ssh_host_rsa_key", "etc/ssh/ssh_host_rsa_key.pub", "etc/ssh/ssh_host_ed25519_key", "var/lib/systemd/random-seed"} {
		if _, err := os.Lstat(filepath.Join(root, gone)); !os.IsNotExist(err) {
			t.Errorf("%s still present (err=%v)", gone, err)
		}
	}
	for _, kept := range []string{"etc/ssh/sshd_config", "root/.ssh/authorized_keys"} {
		if _, err := os.Lstat(filepath.Join(root, kept)); err != nil {
			t.Errorf("%s must be kept: %v", kept, err)
		}
	}
	// Idempotent: a second pass changes nothing.
	again, err := ReseedRootfsIdentity(root)
	if err != nil || len(again) != 0 {
		t.Errorf("second reseed changed %v err=%v, want no-op", again, err)
	}
}

func TestReseedRootfsIdentitySymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeRootfsFile(t, filepath.Join(outside, "ssh_host_rsa_key"), "HOST KEY")
	writeRootfsFile(t, filepath.Join(root, "etc/machine-id"), "abc\n")
	if err := os.Symlink(outside, filepath.Join(root, "etc/ssh")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReseedRootfsIdentity(root); err != nil {
		t.Fatalf("ReseedRootfsIdentity: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(outside, "ssh_host_rsa_key")); err != nil || string(data) != "HOST KEY" {
		t.Fatalf("symlinked etc/ssh escaped rootfs: data=%q err=%v", data, err)
	}
}

func TestSquashfsArgsDeterministic(t *testing.T) {
	args := squashfsArgs("/root", "/out.squashfs", "zstd", "0")
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"/root /out.squashfs -comp zstd -Xcompression-level 3",
		"-b 131072", "-noappend", "-mkfs-time 0", "-all-time 0",
		"-no-xattrs", "-processors 1",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("args %q missing %q", joined, want)
		}
	}
	if got := strings.Join(squashfsArgs("/r", "/o", "lz4", "42"), " "); strings.Contains(got, "-Xcompression-level") || !strings.Contains(got, "-all-time 42") {
		t.Errorf("lz4 args wrong: %q", got)
	}
	// Old tool without -all-time/-no-xattrs: drop flag and value,
	// keep the rest (including the valueless-flag neighbour).
	old := filterSquashfsArgs(args, "-mkfs-time -processors -Xcompression-level")
	joined = strings.Join(old, " ")
	if strings.Contains(joined, "-all-time") || strings.Contains(joined, "-no-xattrs") {
		t.Errorf("unsupported flags not filtered: %q", joined)
	}
	if !strings.Contains(joined, "-mkfs-time 0") || !strings.Contains(joined, "-processors 1") {
		t.Errorf("supported flags lost: %q", joined)
	}
}

func TestSquashfsEpoch(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "")
	if epoch, err := squashfsEpoch(); err != nil || epoch != "0" {
		t.Errorf("default epoch = %q, %v", epoch, err)
	}
	t.Setenv("SOURCE_DATE_EPOCH", "1700000000")
	if epoch, err := squashfsEpoch(); err != nil || epoch != "1700000000" {
		t.Errorf("env epoch = %q, %v", epoch, err)
	}
	t.Setenv("SOURCE_DATE_EPOCH", "not-a-number")
	if _, err := squashfsEpoch(); err == nil {
		t.Error("invalid SOURCE_DATE_EPOCH accepted")
	}
}

// TestSquashfsRebuildDigestStable packs the same tree twice with
// different file mtimes and requires identical digests. Needs the
// real mksquashfs; skipped where it is not installed.
func TestSquashfsRebuildDigestStable(t *testing.T) {
	if _, err := exec.LookPath("mksquashfs"); err != nil {
		t.Skip("mksquashfs not installed")
	}
	root := t.TempDir()
	writeRootfsFile(t, filepath.Join(root, "etc/machine-id"), "shared-id\n")
	writeRootfsFile(t, filepath.Join(root, "app/hello.txt"), "hello\n")
	out1 := filepath.Join(t.TempDir(), "a.squashfs")
	d1, _, err := PackRootfs(root, out1)
	if err != nil {
		t.Fatalf("pack 1: %v", err)
	}
	// Simulate a later rebuild: different mtimes everywhere.
	later := time.Now().Add(72 * time.Hour)
	_ = filepath.Walk(root, func(p string, _ os.FileInfo, err error) error {
		if err == nil {
			_ = os.Chtimes(p, later, later)
		}
		return nil
	})
	out2 := filepath.Join(t.TempDir(), "b.squashfs")
	d2, _, err := PackRootfs(root, out2)
	if err != nil {
		t.Fatalf("pack 2: %v", err)
	}
	if d1 != d2 {
		t.Errorf("rebuild digest changed: %s -> %s", d1, d2)
	}
}
