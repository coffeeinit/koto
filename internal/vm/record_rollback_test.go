package vm

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/util"
)

func rollbackFixture(t *testing.T) *KotoVM {
	t.Helper()
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	v := &KotoVM{
		Name: "web", Hostname: "web", Image: "alpine:3.20", State: "created",
		CPUs: 2, MemoryMiB: 512, Network: "default", Restart: "no",
		Labels:  map[string]string{"app": "web"},
		Mounts:  []VMMount{{DriveID: "rootfs", Dest: "/", IsRoot: true}},
		Balloon: &BalloonConfig{TargetMiB: 128, DeflateOnOOM: true},
	}
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	return v
}

func readRecord(t *testing.T, name string) *KotoVM {
	t.Helper()
	v, err := ReadRecord(name)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestCloneVMIsDeep(t *testing.T) {
	v := rollbackFixture(t)
	clone, err := cloneVM(v)
	if err != nil {
		t.Fatal(err)
	}
	clone.Labels["app"] = "changed"
	clone.Mounts[0].DriveID = "changed"
	clone.Balloon.TargetMiB = 999
	if v.Labels["app"] != "web" || v.Mounts[0].DriveID != "rootfs" || v.Balloon.TargetMiB != 128 {
		t.Fatalf("clone shares state with original: %+v", v)
	}
}

// The record must already hold the new value when the API call runs, and a
// successful call leaves it there.
func TestRecordBeforeAPISavesBeforeAPI(t *testing.T) {
	v := rollbackFixture(t)
	v.State = "running"
	orig, err := cloneVM(v)
	if err != nil {
		t.Fatal(err)
	}
	v.CPUs = 4
	seenByAPI := 0
	err = recordBeforeAPI(v, orig, isLive(v), func() error {
		seenByAPI = readRecord(t, "web").CPUs
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seenByAPI != 4 {
		t.Fatalf("record during API call had CPUs=%d, want 4 (record-before-API)", seenByAPI)
	}
	if got := readRecord(t, "web").CPUs; got != 4 {
		t.Fatalf("record after success CPUs=%d, want 4", got)
	}
}

// A rejected API call rolls the record back on disk and in memory.
func TestRecordBeforeAPIRollsBackOnAPIError(t *testing.T) {
	v := rollbackFixture(t)
	v.State = "running"
	orig, err := cloneVM(v)
	if err != nil {
		t.Fatal(err)
	}
	v.CPUs = 4
	v.Labels["app"] = "changed"
	apiErr := errors.New("firecracker rejected it")
	err = recordBeforeAPI(v, orig, isLive(v), func() error { return apiErr })
	if !errors.Is(err, apiErr) && (err == nil || !strings.Contains(err.Error(), apiErr.Error())) {
		t.Fatalf("err = %v, want the API error", err)
	}
	disk := readRecord(t, "web")
	if disk.CPUs != 2 || disk.Labels["app"] != "web" {
		t.Fatalf("disk record not rolled back: %+v labels=%v", disk, disk.Labels)
	}
	if v.CPUs != 2 || v.Labels["app"] != "web" {
		t.Fatalf("in-memory record not rolled back: %+v labels=%v", v, v.Labels)
	}
}

// Stopped VM: record only, API never runs.
func TestRecordBeforeAPIStoppedSkipsAPI(t *testing.T) {
	v := rollbackFixture(t)
	orig, err := cloneVM(v)
	if err != nil {
		t.Fatal(err)
	}
	v.CPUs = 4
	called := false
	err = recordBeforeAPI(v, orig, isLive(v), func() error { called = true; return errors.New("must not run") })
	if err != nil || called {
		t.Fatalf("err=%v called=%v, want record-only success", err, called)
	}
	if got := readRecord(t, "web").CPUs; got != 4 {
		t.Fatalf("record CPUs=%d, want 4", got)
	}
}

// Nil orig: no record change, API still runs, nothing is written.
func TestRecordBeforeAPINilOrig(t *testing.T) {
	v := rollbackFixture(t)
	v.CPUs = 4 // unrecorded in-memory change must not be persisted
	called := false
	err := recordBeforeAPI(v, nil, true, func() error { called = true; return nil })
	if err != nil || !called {
		t.Fatalf("err=%v called=%v", err, called)
	}
	if got := readRecord(t, "web").CPUs; got != 2 {
		t.Fatalf("record CPUs=%d, want untouched 2", got)
	}
}

// A failed save must not reach the API, and memory is restored to orig.
func TestRecordBeforeAPISaveFailure(t *testing.T) {
	v := rollbackFixture(t)
	orig, err := cloneVM(v)
	if err != nil {
		t.Fatal(err)
	}
	// Replace the VM dir with a regular file so WriteJSON cannot proceed.
	if err := os.RemoveAll(Dir("web")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Dir("web"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	v.CPUs = 4
	called := false
	err = recordBeforeAPI(v, orig, true, func() error { called = true; return nil })
	if err == nil || called {
		t.Fatalf("err=%v called=%v, want save failure before API", err, called)
	}
	if v.CPUs != 2 {
		t.Fatalf("in-memory CPUs=%d, want restored 2", v.CPUs)
	}
}

// If the rollback save itself fails, both errors are reported.
func TestRecordBeforeAPIRollbackFailure(t *testing.T) {
	v := rollbackFixture(t)
	v.State = "running"
	orig, err := cloneVM(v)
	if err != nil {
		t.Fatal(err)
	}
	v.CPUs = 4
	err = recordBeforeAPI(v, orig, true, func() error {
		// Sabotage the record dir, then fail like a rejected API call.
		_ = os.RemoveAll(Dir("web"))
		_ = os.WriteFile(Dir("web"), []byte("x"), 0o600)
		return errors.New("api boom")
	})
	if err == nil || !strings.Contains(err.Error(), "api boom") || !strings.Contains(err.Error(), "rollback") {
		t.Fatalf("err = %v, want API error plus rollback failure", err)
	}
}

// fakeLiveVM writes a running record whose supervisor PID matches a real
// process, so Load keeps it running while the Firecracker API socket is
// absent and every live API call fails. That exercises the real config
// commands' rollback end to end.
func fakeLiveVM(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available for fake supervisor")
	}
	cmd := exec.Command("bash", "-c", "sleep 30 & wait", "koto", "supervisor", "web")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	v := rollbackFixture(t)
	v.State = "running"
	v.PID = cmd.Process.Pid
	v.PCIeHotplugPorts = 4              // live hotplug commands require ports (device matrix)
	v.MMDS = &MMDSConfig{Version: "V2"} // mmds commands require configured MMDS
	v.ExtraInterfaces = []VMInterface{{ID: "eth1", HostDev: "tap1"}}
	v.Pmem = []VMPmemConfig{{ID: "pmem0", PathOnHost: "/tmp/pmem.img"}}
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	if !util.PidMatches(v.PID, "supervisor", "web") {
		t.Skip("fake supervisor cmdline does not match")
	}
}

func TestConfigCommandsRollBackOnAPIError(t *testing.T) {
	cases := []struct {
		name string
		run  func() error
		// check asserts the disk record still holds the original value.
		check func(t *testing.T, disk *KotoVM)
	}{
		{
			name: "machine-config set",
			run:  func() error { return MachineConfigCmd([]string{"set", "web", "--vcpus", "4"}) },
			check: func(t *testing.T, disk *KotoVM) {
				if disk.CPUs != 2 {
					t.Fatalf("CPUs=%d, want rolled back 2", disk.CPUs)
				}
			},
		},
		{
			name: "boot-source set",
			run:  func() error { return BootSourceCmd([]string{"set", "web", "--kernel", "/tmp/vmlinux"}) },
			check: func(t *testing.T, disk *KotoVM) {
				if disk.Kernel != "" {
					t.Fatalf("Kernel=%q, want rolled back empty", disk.Kernel)
				}
			},
		},
		{
			name: "balloon set",
			run:  func() error { return BalloonCmd([]string{"set", "web", "--target", "256"}) },
			check: func(t *testing.T, disk *KotoVM) {
				if disk.Balloon == nil || disk.Balloon.TargetMiB != 128 {
					t.Fatalf("Balloon=%+v, want rolled back target 128", disk.Balloon)
				}
			},
		},
		{
			name: "network-interface add",
			run:  func() error { return NetworkInterfaceCmd([]string{"add", "web", "--id", "eth2", "--host-dev", "tap2"}) },
			check: func(t *testing.T, disk *KotoVM) {
				if len(disk.ExtraInterfaces) != 1 || disk.ExtraInterfaces[0].ID != "eth1" {
					t.Fatalf("ExtraInterfaces=%+v, want only eth1", disk.ExtraInterfaces)
				}
			},
		},
		{
			name: "network-interface rm",
			run:  func() error { return NetworkInterfaceCmd([]string{"rm", "web", "eth1"}) },
			check: func(t *testing.T, disk *KotoVM) {
				if len(disk.ExtraInterfaces) != 1 || disk.ExtraInterfaces[0].ID != "eth1" {
					t.Fatalf("ExtraInterfaces=%+v, want eth1 restored", disk.ExtraInterfaces)
				}
			},
		},
		{
			name: "pmem rm",
			run:  func() error { return PmemCmd([]string{"rm", "web", "pmem0"}) },
			check: func(t *testing.T, disk *KotoVM) {
				if len(disk.Pmem) != 1 || disk.Pmem[0].ID != "pmem0" {
					t.Fatalf("Pmem=%+v, want pmem0 restored", disk.Pmem)
				}
			},
		},
		{
			name: "mmds disable",
			run: func() error {
				// Seed an enabled MMDS first; the clear-data API call fails.
				disk := readRecord(t, "web")
				disk.MMDS = &MMDSConfig{Enabled: true, Version: "V2", IPv4Address: "169.254.169.254", Interfaces: []string{"eth0"}}
				if err := Save(disk); err != nil {
					return err
				}
				return MMDSCmd([]string{"disable", "web"})
			},
			check: func(t *testing.T, disk *KotoVM) {
				if disk.MMDS == nil || !disk.MMDS.Enabled {
					t.Fatalf("MMDS=%+v, want rolled back Enabled=true", disk.MMDS)
				}
			},
		},
		{
			name: "net rate-limit set",
			run: func() error {
				v, err := Load("web")
				if err != nil {
					return err
				}
				rl := &fc.RateLimiter{Bandwidth: &fc.TokenBucket{Size: 1024, RefillTime: 1000}}
				return applyNetRateLimit(v, "eth0", rl, nil, false)
			},
			check: func(t *testing.T, disk *KotoVM) {
				if disk.RxRateLimiter != nil {
					t.Fatalf("RxRateLimiter=%+v, want rolled back nil", disk.RxRateLimiter)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fakeLiveVM(t)
			if err := tc.run(); err == nil {
				t.Fatal("expected API failure (no firecracker socket)")
			}
			tc.check(t, readRecord(t, "web"))
		})
	}
}

func TestMachineConfigPatchPersists(t *testing.T) {
	rollbackFixture(t)
	f := filepath.Join(t.TempDir(), "mc.json")
	os.WriteFile(f, []byte(`{"vcpu_count":4,"mem_size_mib":1024,"smt":true,"cpu_template":"T2","huge_pages":"Transparent","track_dirty_pages":true,"pcie_hotplug_ports":2}`), 0o600)
	if err := MachineConfigCmd([]string{"patch", "web", "-f", f}); err != nil {
		t.Fatal(err)
	}
	v := readRecord(t, "web")
	if v.CPUs != 4 || v.MemoryMiB != 1024 || !v.SMT || v.CPUTemplate != "T2" || v.HugePages != "Transparent" || !v.TrackDirtyPages || v.PCIeHotplugPorts != 2 {
		t.Fatalf("patch not persisted: %+v", v)
	}
	os.WriteFile(f, []byte(`{"vcpu_count":99}`), 0o600)
	if err := MachineConfigCmd([]string{"patch", "web", "-f", f}); err == nil {
		t.Fatal("invalid vcpu accepted")
	}
	if readRecord(t, "web").CPUs != 4 {
		t.Fatal("invalid patch mutated record")
	}
}
