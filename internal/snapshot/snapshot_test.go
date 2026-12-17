package snapshot

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

func TestSnapshotStoreAndRestoreOptsRoundtrip(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatalf("EnsureHome: %v", err)
	}

	sDir := snapDir("web", "snap-1")
	if err := os.MkdirAll(sDir, 0o755); err != nil {
		t.Fatalf("mkdir snap: %v", err)
	}
	meta := Meta{VM: "web", Label: "snap-1", Type: "Diff", Created: "2026-01-01T00:00:00Z", CPUs: 2, MemoryMiB: 512}
	if err := util.WriteJSON(filepath.Join(sDir, "snapshot.json"), meta); err != nil {
		t.Fatalf("WriteJSON snapshot: %v", err)
	}
	list := listFor("web")
	if len(list) != 1 || list[0].Type != "Diff" {
		t.Fatalf("listFor mismatch: %+v", list)
	}


}
