package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeVM(t *testing.T, name string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	v := &KotoVM{Name: name, State: "stopped", CPUs: 2, MemoryMiB: 512, IP: "10.44.0.2", MAC: "AA:FC:00:00:00:01", Network: "default"}
	if err := os.MkdirAll(filepath.Dir(JSONPath(name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
}

// Spec §10/§15: mmds disable persists Enabled=false; version validates V1|V2.
func TestMMDSDisableAndVersionValidation(t *testing.T) {
	writeVM(t, "web")
	if err := MMDSCmd([]string{"enable", "web"}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if err := MMDSCmd([]string{"version", "set", "web", "v9"}); err == nil {
		t.Fatalf("invalid MMDS version accepted")
	}
	if err := MMDSCmd([]string{"version", "set", "web", "v1"}); err != nil {
		t.Fatalf("version v1: %v", err)
	}
	if err := MMDSCmd([]string{"disable", "web"}); err != nil {
		t.Fatalf("disable: %v", err)
	}
	v, err := Load("web")
	if err != nil {
		t.Fatal(err)
	}
	if v.MMDS == nil || v.MMDS.Enabled || v.MMDS.Version != "V1" {
		t.Fatalf("unexpected MMDS record %+v", v.MMDS)
	}
}

// Spec §9: vm network-interface mac set VM IFACE MAC.
func TestNetworkInterfaceMacSpecForm(t *testing.T) {
	writeVM(t, "web")
	if err := NetworkInterfaceCmd([]string{"mac", "set", "web", "eth0", "AA:FC:00:00:00:99"}); err != nil {
		t.Fatalf("mac set spec form: %v", err)
	}
	v, _ := Load("web")
	if v.MAC != "AA:FC:00:00:00:99" {
		t.Fatalf("MAC not persisted: %s", v.MAC)
	}
}

// Spec §14/§15: vm metrics export NAME -o FILE exports the latest
// Firecracker metrics record from the VM metrics file.
func TestMetricsExportSpecForm(t *testing.T) {
	writeVM(t, "web")
	if err := os.MkdirAll(Dir("web"), 0o755); err != nil {
		t.Fatal(err)
	}
	record := "{\"api_server\":{\"process_startup_time_us\":42}}"
	if err := os.WriteFile(MetricsPath("web"), []byte(record+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "metrics.txt")
	if err := MetricsCmd([]string{"web", "-o", out}, true); err != nil {
		t.Fatalf("metrics export: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(data), "process_startup_time_us") {
		t.Fatalf("metrics file = %q err=%v", data, err)
	}
}

// Spec §15: vm logger set VM LEVEL validates the level before any API call.
func TestLoggerPositionalLevelValidation(t *testing.T) {
	writeVM(t, "web")
	err := LoggerCmd([]string{"set", "web", "Loud"})
	if err == nil || !strings.Contains(err.Error(), "invalid logger level") {
		t.Fatalf("expected level validation error, got %v", err)
	}
}
