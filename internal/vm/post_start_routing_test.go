package vm

import (
	"strings"
	"testing"
)

// Post-start routing: Firecracker PUT config is pre-boot only,
// PATCH/statistics are post-start only. Live commands must route
// to PATCH or fail plainly in koto, never send a doomed PUT.
func TestPostStartRoutingGuards(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	live := &KotoVM{
		Name: "live1", State: "running", CPUs: 2, MemoryMiB: 512, Network: "nat",
		PID:           fakeSupervisor(t, "live1"),
		Balloon:       &BalloonConfig{TargetMiB: 128, StatsPollingIntervalS: 5},
		MemoryHotplug: &MemoryHotplugConfig{TotalSizeMiB: 1024, SlotSizeMiB: 128, BlockSizeMiB: 2},
	}
	writeRecord(t, live)
	for name, tc := range map[string]struct {
		fn   func() error
		want string
	}{
		"hotplug set total live": {
			func() error { return HotplugCmd([]string{"set", "live1", "--total-size", "2048"}) },
			"pre-boot only",
		},
		"balloon reporting live": {
			func() error { return BalloonCmd([]string{"reporting", "enable", "live1"}) },
			"pre-boot only",
		},
		"balloon set hinting live": {
			func() error { return BalloonCmd([]string{"set", "live1", "--free-page-hinting"}) },
			"pre-boot only",
		},
	} {
		err := tc.fn()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want containing %q", name, err, tc.want)
		}
	}
	// Record unchanged by the rejected live sets.
	got, err := Load("live1")
	if err != nil {
		t.Fatal(err)
	}
	if got.MemoryHotplug.TotalSizeMiB != 1024 || got.Balloon.FreePageReporting || got.Balloon.FreePageHinting {
		t.Fatalf("live pre-boot set mutated record: hotplug %+v balloon %+v", got.MemoryHotplug, got.Balloon)
	}

	// Balloon statistics on a stopped VM: plain post-start error,
	// not a raw socket failure.
	stopped := &KotoVM{Name: "stop1", State: "exited", CPUs: 1, MemoryMiB: 256,
		Balloon: &BalloonConfig{TargetMiB: 64}}
	writeRecord(t, stopped)
	if err := BalloonCmd([]string{"statistics", "stop1"}); err == nil ||
		!strings.Contains(err.Error(), "post-start only") {
		t.Fatalf("balloon statistics stopped err = %v", err)
	}
	// Stopped hotplug set stays record-only (boot PUT + post-start PATCH).
	if err := HotplugCmd([]string{"set", "stop1", "--total-size", "1024", "--requested-size", "512"}); err != nil {
		t.Fatalf("stopped hotplug set: %v", err)
	}
	got, err = Load("stop1")
	if err != nil {
		t.Fatal(err)
	}
	if got.MemoryHotplug == nil || got.MemoryHotplug.TotalSizeMiB != 1024 || got.MemoryHotplug.RequestedSizeMiB != 512 {
		t.Fatalf("stopped hotplug set not persisted: %+v", got.MemoryHotplug)
	}
}
