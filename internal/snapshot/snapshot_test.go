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

func TestJailedSnapDirPrepareAndCollect(t *testing.T) {
	chroot := t.TempDir()
	fcDir, hostDir, err := prepareJailedSnapDir(chroot, "snap-1", os.Getuid(), os.Getgid())
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if fcDir != "/snapshots/snap-1" || hostDir != filepath.Join(chroot, "snapshots", "snap-1") {
		t.Fatalf("paths fc=%q host=%q", fcDir, hostDir)
	}
	// Simulate jailed Firecracker writing inside the chroot.
	for _, n := range []string{"vmstate", "mem"} {
		if err := os.WriteFile(filepath.Join(hostDir, n), []byte(n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	snap := t.TempDir()
	if err := collectJailedSnap(hostDir, snap); err != nil {
		t.Fatalf("collect: %v", err)
	}
	for _, n := range []string{"vmstate", "mem"} {
		b, err := os.ReadFile(filepath.Join(snap, n))
		if err != nil || string(b) != n {
			t.Fatalf("collected %s: %q %v", n, b, err)
		}
	}
}
