package kernel

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Same vmlinux installed under two names = one physical file.
func TestKernelDedupOneFile(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "vmlinux")
	data := append([]byte("\x7fELF"), make([]byte, 1<<20)...)
	os.WriteFile(src, data, 0o644)
	for _, name := range []string{"fc-a", "fc-b"} {
		if err := Group([]string{"install", name, "--file", src}); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := Load("fc-a")
	b, _ := Load("fc-b")
	if !util.SameFile(a.Path, b.Path) {
		t.Fatal("duplicate kernel stored as two physical files")
	}
	if got := util.LinkCount(a.Path); got != 2 {
		t.Fatalf("nlink=%d want 2", got)
	}
	// Removing one name leaves the shared kernel intact.
	if err := Group([]string{"remove", "-f", "fc-a"}); err != nil {
		t.Fatal(err)
	}
	if err := Group([]string{"verify", "fc-b"}); err != nil {
		t.Fatalf("surviving kernel broken: %v", err)
	}
}
