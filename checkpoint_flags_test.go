package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/vm"
)

// Checkpoint is a snapshot alias: create/restore/ls flags must pass
// through instead of being dropped.
func TestCheckpointFlagsPassthrough(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	v := &vm.KotoVM{Name: "web", Hostname: "web", State: "created", CPUs: 1, MemoryMiB: 256, Network: "default", Restart: "no"}
	if err := vm.Save(v); err != nil {
		t.Fatal(err)
	}
	// Unknown create flag reaches the snapshot flag parser.
	err := checkpointGroup([]string{"create", "web", "--bogus-flag"})
	if err == nil || !strings.Contains(err.Error(), "bogus-flag") {
		t.Fatalf("checkpoint create flag not passed through: %v", err)
	}
	// Known create flags parse; failure is the stopped VM, not usage.
	err = checkpointGroup([]string{"create", "web", "--label", "cp1", "--diff", "--sync-files"})
	if err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("checkpoint create flags: %v", err)
	}
	// ls takes the VM positional and list flags.
	if err := checkpointGroup([]string{"ls", "web", "--json"}); err != nil {
		t.Fatalf("checkpoint ls passthrough: %v", err)
	}
	// Restore by bare ID forwards restore flags to validation: an
	// unknown flag errors, a known one gets past flag parsing.
	snapDir := filepath.Join(vm.Dir("web"), "snapshots", "cp1")
	if err := os.MkdirAll(snapDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(snapDir, "snapshot.json"), []byte(`{"VM":"web","Label":"cp1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	err = checkpointGroup([]string{"restore", "cp1", "--bogus-flag"})
	if err == nil || !strings.Contains(err.Error(), "bogus-flag") {
		t.Fatalf("checkpoint restore flag not passed through: %v", err)
	}
	err = checkpointGroup([]string{"restore", "web", "--label", "cp1", "--bogus-flag"})
	if err == nil || !strings.Contains(err.Error(), "bogus-flag") {
		t.Fatalf("checkpoint restore VM --label flag not passed through: %v", err)
	}
}
