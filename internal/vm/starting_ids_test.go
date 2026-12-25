package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Hyphenated Firecracker device ids (api-vsock, api-data, net-1)
// sanitize to the legal id everywhere instead of failing
// validation: Jana's shop-migrate record carried vsock_id
// "api-vsock" from an older apply and every re-apply failed.
func TestHyphenDeviceIDsSanitizedNotRejected(t *testing.T) {
	v := validBootRecord()
	v.VsockID = "api-vsock"
	v.Mounts[0].DriveID = "api-data"
	v.Mounts[1].Volume = "other-data" // effective api_data would dup
	v.Pmem[0].ID = "pmem-0"
	v.ExtraInterfaces[0].ID = "eth-1"
	v.MMDS.Interfaces = []string{"eth0", "eth-1"}
	if err := ValidateRecordForBoot(v); err != nil {
		t.Fatalf("hyphen ids rejected: %v", err)
	}
	// Passthrough is incompatible with the fixture's balloon/pmem/
	// hotplug, so it is added only for the canonicalize check.
	v.Passthrough = []VMPassthroughConfig{{ID: "gpu-0", PCIAddress: "0000:01:00.0"}}
	v.CanonicalizeIDs()
	if v.VsockID != "api_vsock" || VsockIDOf(v) != "api_vsock" ||
		v.Mounts[0].DriveID != "api_data" || v.Pmem[0].ID != "pmem_0" ||
		v.Passthrough[0].ID != "gpu_0" || v.ExtraInterfaces[0].ID != "eth_1" ||
		v.MMDS.Interfaces[1] != "eth_1" {
		t.Fatalf("ids not canonicalized: vsock=%q drive=%q pmem=%q pt=%q iface=%q mmds=%v",
			v.VsockID, v.Mounts[0].DriveID, v.Pmem[0].ID, v.Passthrough[0].ID,
			v.ExtraInterfaces[0].ID, v.MMDS.Interfaces)
	}
}

// An existing on-disk record with hyphen ids heals on Load (before
// StartVM validation) and persists canonical on Save.
func TestLoadHealsHyphenIDs(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	v := &KotoVM{Name: "shop-migrate", State: "exited", Network: "none",
		VsockID: "api-vsock",
		Mounts:  []VMMount{{DriveID: "api-data", Volume: "api-data", Dest: "/api"}}}
	if err := os.MkdirAll(Dir(v.Name), 0o700); err != nil {
		t.Fatal(err)
	}
	// Write raw JSON bypassing Save's canonicalization, like an
	// older koto wrote it.
	raw := `{"Name":"shop-migrate","State":"exited","Network":"none","VsockID":"api-vsock",` +
		`"Mounts":[{"DriveID":"api-data","Volume":"api-data","Dest":"/api"}]}`
	if err := os.WriteFile(filepath.Join(Dir(v.Name), "vm.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load("shop-migrate")
	if err != nil {
		t.Fatal(err)
	}
	if got.VsockID != "api_vsock" || got.Mounts[0].DriveID != "api_data" {
		t.Fatalf("load did not heal ids: %+v", got)
	}
	if err := ValidateRecordForBoot(got); err != nil {
		t.Fatalf("healed record rejected: %v", err)
	}
}

// A VM saved as "starting" (StartVM saves before spawning the
// supervisor) appears in default ps immediately; "created" stays
// hidden. A starting VM whose supervisor died flips to exited.
func TestStartingVisibleInPSAndRefresh(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	writeRecord(t, &KotoVM{Name: "shop-db", State: "starting", Image: "db:latest", Network: "none"})
	writeRecord(t, &KotoVM{Name: "never-started", State: "created", Image: "db:latest", Network: "none"})

	out, err := captureStdout(t, func() error { return PSCmd(nil) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "shop-db") || !strings.Contains(out, "starting") {
		t.Fatalf("starting vm missing from ps:\n%s", out)
	}
	if strings.Contains(out, "never-started") {
		t.Fatalf("created vm must stay hidden from default ps:\n%s", out)
	}

	// Dead supervisor during start -> exited with reason, not stuck.
	dead := &KotoVM{Name: "shop-queue", State: "starting", Image: "queue:latest",
		Network: "none", PID: 2147483646}
	writeRecord(t, dead)
	got, err := Load("shop-queue")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "exited" || !strings.Contains(got.ExitReason, "supervisor died during start") {
		t.Fatalf("dead starting vm: state=%q reason=%q", got.State, got.ExitReason)
	}
	// Live supervisor (this test process) stays starting.
	live := &KotoVM{Name: "shop-api", State: "starting", Image: "app:latest",
		Network: "none", PID: os.Getpid()}
	writeRecord(t, live)
	got, err = Load("shop-api")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "starting" {
		t.Fatalf("live starting vm flipped to %q", got.State)
	}
}
