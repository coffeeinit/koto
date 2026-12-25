package vm

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func saveTestVM(t *testing.T, v *KotoVM) {
	t.Helper()
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := os.MkdirAll(Dir(v.Name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
}

func TestExecCpRemovedBareVM(t *testing.T) {
	saveTestVM(t, &KotoVM{Name: "web", State: "running", IP: "10.44.0.2", Network: "default", PID: fakeSupervisor(t, "web")})
	for verb, args := range map[string][]string{"exec": {"web", "true"}, "cp": {"./f", "web:/root/f"}} {
		err := RemovedSSHCmd(verb, args)
		if err == nil || !strings.Contains(err.Error(), "removed") || !strings.Contains(err.Error(), "root@10.44.0.2") {
			t.Fatalf("%s want removed ssh root@ip error, got %v", verb, err)
		}
	}
	if err := DebugCmd([]string{"web", "true"}); err == nil || !strings.Contains(err.Error(), "ssh root@10.44.0.2") {
		t.Fatalf("debug command want ssh error, got %v", err)
	}
}

func TestStatsHealthDebugHostSide(t *testing.T) {
	saveTestVM(t, &KotoVM{Name: "web", State: "exited", IP: "127.0.0.1", Network: "default",
		CPUs: 2, MemoryMiB: 512, InboundAllow: []string{"10.44.0.0/16:8080/tcp"}})
	if err := os.WriteFile(ConsolePath("web"), []byte("boot ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(MetricsPath("web"), []byte(`{"net":{"rx_bytes":10},"vcpu":{"exit_io_in":3}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := StatsCmd([]string{"--json", "web"}); err != nil {
		t.Fatal(err)
	}
	if err := DebugCmd([]string{"web"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	port := srv.Listener.Addr().String()
	port = port[strings.LastIndex(port, ":")+1:]
	if err := HealthCmd([]string{"web", "--port", port, "--http", "/"}); err != nil {
		t.Fatal(err)
	}
	if err := HealthCmd([]string{"web", "--port", "1"}); err == nil {
		t.Fatal("closed port healthy?")
	}
	_ = filepath.Join
}
