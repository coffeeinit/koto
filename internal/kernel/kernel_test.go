package kernel

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
)

func TestKernelInstallVerifyAndUse(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatalf("EnsureHome: %v", err)
	}

	elfStub := filepath.Join(t.TempDir(), "vmlinux-6.1")
	if err := os.WriteFile(elfStub, []byte("\x7fELFdummy-kernel-bytes"), 0o644); err != nil {
		t.Fatalf("write stub kernel: %v", err)
	}
	if err := Group([]string{"install", "fc-6.1", "--file", elfStub, "--version", "6.1"}); err != nil {
		t.Fatalf("kernel install: %v", err)
	}
	if err := Group([]string{"verify", "fc-6.1"}); err != nil {
		t.Fatalf("kernel verify: %v", err)
	}
	if err := Group([]string{"use", "fc-6.1"}); err != nil {
		t.Fatalf("kernel use: %v", err)
	}
	// Cannot remove default kernel without -f; with -f succeeds
	if err := Group([]string{"rm", "fc-6.1"}); err != nil {
		t.Fatalf("kernel rm -f (force=true): %v", err)
	}
}

func TestKernelInstallModeJailerReadable(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "vmlinux")
	if err := os.WriteFile(src, []byte("\x7fELFdummy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := install("fc-test", src, "6.1"); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dirOf("fc-test"), "vmlinux"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o644 {
		t.Fatalf("kernel mode = %v, want 0644", st.Mode())
	}
}
