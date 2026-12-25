package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func liveRecord(t *testing.T, name, state string) *KotoVM {
	t.Helper()
	v := &KotoVM{Name: name, Image: "alpine:3.20", State: state, CPUs: 2, MemoryMiB: 512, Network: "default",
		MMDS: &MMDSConfig{Enabled: true, Version: "V2", IPv4Address: "169.254.169.254", Interfaces: []string{"eth0"}, DisableHostGet: true}}
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	// Load() Refresh() flips running->exited without a live
	// supervisor PID; write state back and use ReadRecord-based
	// commands only where Load keeps it. Commands under test call
	// Load, so give the record this test process as PID only if it
	// matches; otherwise state becomes exited and guards still
	// error (wrong-state / pre-boot messages differ). To keep the
	// guard paths deterministic, tests below assert on the guard
	// helpers directly plus stopped-record command behaviour.
	return v
}

func TestRequireStoppedAndLiveStateGuards(t *testing.T) {
	running := &KotoVM{Name: "web", State: "running"}
	paused := &KotoVM{Name: "web", State: "paused"}
	created := &KotoVM{Name: "web", State: "created"}
	if err := requireStopped(running, "machine-config"); err == nil || !strings.Contains(err.Error(), "stop the VM first") || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("requireStopped running = %v", err)
	}
	if err := requireStopped(paused, "machine-config"); err == nil {
		t.Fatal("requireStopped paused accepted")
	}
	if err := requireStopped(created, "machine-config"); err != nil {
		t.Fatalf("requireStopped created = %v", err)
	}
	if err := requireLiveState(paused, "action SendCtrlAltDel", "running"); err == nil || !strings.Contains(err.Error(), "requires running") {
		t.Fatalf("requireLiveState = %v", err)
	}
	if err := requireLiveState(paused, "action FlushMetrics", "running", "paused"); err != nil {
		t.Fatal(err)
	}
}

func TestActionStateGuards(t *testing.T) {
	rollbackFixture(t) // web, created
	for _, action := range []string{"FlushMetrics", "SendCtrlAltDel", "InstanceStart"} {
		err := ActionCmd([]string{"web", action})
		if err == nil {
			t.Fatalf("action %s on created VM accepted", action)
		}
		if action == "InstanceStart" && !strings.Contains(err.Error(), "supervisor-owned") {
			t.Fatalf("InstanceStart err = %v", err)
		}
		if action != "InstanceStart" && !strings.Contains(err.Error(), "requires") {
			t.Fatalf("action %s err = %v", action, err)
		}
	}
	if err := ActionCmd([]string{"web", "Bogus"}); err == nil || !strings.Contains(err.Error(), "invalid action") {
		t.Fatalf("bogus action err = %v", err)
	}
}

func TestMMDSShowDisableHostGetClear(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	liveRecord(t, "web", "created")
	err := MMDSCmd([]string{"show", "web"})
	if err == nil || !strings.Contains(err.Error(), "disable_host_get=true") {
		t.Fatalf("mmds show with disable_host_get err = %v", err)
	}
}

func TestSerialShowDefaultBoundAndSetPersists(t *testing.T) {
	rollbackFixture(t)
	m := showJSON(t, func() error { return SerialCmd([]string{"show", "web"}) })
	rl, _ := m["rate_limiter"].(map[string]any)
	if rl == nil || rl["size"] != float64(256*1024) {
		t.Fatalf("serial show default bucket = %v", m["rate_limiter"])
	}
	if err := SerialCmd([]string{"set", "web", "--out-path", "/tmp/s.log"}); err != nil {
		t.Fatal(err)
	}
	v := readRecord(t, "web")
	if v.Serial == nil || v.Serial.RateLimiter == nil || v.Serial.RateLimiter.Bandwidth == nil ||
		v.Serial.RateLimiter.Bandwidth.Size != 256*1024 {
		t.Fatalf("serial set did not persist default bound: %+v", v.Serial)
	}
}

func TestPrebootSettersOnStoppedStillWork(t *testing.T) {
	rollbackFixture(t)
	if err := MachineConfigCmd([]string{"set", "web", "--vcpus", "4"}); err != nil {
		t.Fatalf("stopped machine-config set: %v", err)
	}
	if err := BootSourceCmd([]string{"set", "web", "--kernel", "/tmp/vmlinux"}); err != nil {
		t.Fatalf("stopped boot-source set: %v", err)
	}
}

func TestConsoleBoundedLinesAndCanonicalLogs(t *testing.T) {
	rollbackFixture(t)
	// Over-long line then a normal line: tail must show both
	// (truncated), not stop at the long line.
	path := ConsolePath("web")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 2<<20)
	if err := os.WriteFile(path, []byte(long+"\nhello-tail\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "out.log")
	if err := exportLog(path, dst, "", ""); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	out := string(data)
	if !strings.Contains(out, "hello-tail") || !strings.Contains(out, "[truncated]") {
		t.Fatalf("export missing lines (len=%d)", len(out))
	}
	if len(out) > (1<<20)+4096 {
		t.Fatalf("export unbounded: %d bytes", len(out))
	}
}

func TestPmemCanonicalAlias(t *testing.T) {
	rollbackFixture(t)
	out, err := captureStdout(t, func() error {
		return PmemCmd([]string{"add", "web", "--id", "api-data", "--path", "/srv/p.img"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "api_data") {
		t.Fatalf("pmem add output = %q, want canonical api_data", out)
	}
	// Inspect/rm by alias resolve to the canonical id.
	if _, err := captureStdout(t, func() error { return PmemCmd([]string{"inspect", "web", "api-data"}) }); err != nil {
		t.Fatalf("pmem inspect by alias: %v", err)
	}
	if err := PmemCmd([]string{"rm", "web", "api-data"}); err != nil {
		t.Fatalf("pmem rm by alias: %v", err)
	}
	if len(readRecord(t, "web").Pmem) != 0 {
		t.Fatal("pmem not removed")
	}
}
