package snapshot

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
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

	opts := RestoreOptions{
		MemBackend:      "SharedMemfd",
		ClockRealtime:   true,
		HugePages:       "2M",
		TrackDirtyPages: true,
		PmemOverrides:   map[string]string{"pmem0": "/tmp/pmem0.img"},
		VsockOverride:   "/tmp/vsock.sock",
	}
	if err := util.WriteJSON(restoreOptsPath("web"), opts); err != nil {
		t.Fatalf("WriteJSON restore-opts: %v", err)
	}
	got, ok := ConsumeRestoreOptions("web")
	if !ok || got.MemBackend != "SharedMemfd" || !got.ClockRealtime || got.PmemOverrides["pmem0"] != "/tmp/pmem0.img" {
		t.Fatalf("ConsumeRestoreOptions mismatch: ok=%v got=%+v", ok, got)
	}
	if _, again := ConsumeRestoreOptions("web"); again {
		t.Fatalf("expected restore-opts to be consumed once")
	}
}
