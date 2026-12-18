package host

import (
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
)

func TestNodeDetailLocalOnly(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	d := CollectNodeDetail()
	if d.Role != "standalone" || d.CPUs == 0 || d.StateDir == "" {
		t.Fatalf("bad node detail: %+v", d)
	}
	if err := NodeCmd([]string{"detail", "--json"}); err != nil {
		t.Fatal(err)
	}
	if err := NodeCmd([]string{"join", "x"}); err == nil {
		t.Fatal("cluster join must not be faked in v1")
	}
}
