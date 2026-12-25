package kernel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// writeKernelRecord lays down a kernel record the way install.sh
// registers the shared vmlinux (kernel CRUD is removed).
func writeKernelRecord(t *testing.T, name, version string) *Kernel {
	t.Helper()
	dst := filepath.Join(dirOf(name), "vmlinux")
	if err := os.MkdirAll(dirOf(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("\x7fELFdummy-kernel-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	digest, err := util.SHA256File(dst)
	if err != nil {
		t.Fatal(err)
	}
	k := &Kernel{ID: util.NewID(), Name: name, Version: version, Path: dst, Digest: digest, Created: util.NowStamp()}
	if err := util.WriteJSON(filepath.Join(dirOf(name), "kernel.json"), k); err != nil {
		t.Fatal(err)
	}
	return k
}

func TestKernelVerifyAndCRUDRemoved(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatalf("EnsureHome: %v", err)
	}
	writeKernelRecord(t, "fc-6.1", "6.1")
	if err := Group([]string{"verify", "fc-6.1"}); err != nil {
		t.Fatalf("kernel verify: %v", err)
	}
	if err := Group([]string{"ls"}); err != nil {
		t.Fatalf("kernel ls: %v", err)
	}
	if err := Group([]string{"inspect", "fc-6.1"}); err != nil {
		t.Fatalf("kernel inspect: %v", err)
	}
	for _, verb := range []string{"add", "install", "use", "rm", "remove"} {
		err := Group([]string{verb, "fc-6.1"})
		if err == nil || !strings.Contains(err.Error(), "kernel CRUD removed") {
			t.Fatalf("kernel %s err = %v, want CRUD-removed clear error", verb, err)
		}
	}
}
