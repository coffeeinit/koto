package vm

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coffeeinit/koto/internal/util"
)

// ps/inspect reconcile a recorded running VM against Firecracker:
// GET / says Paused, GET /vm/config is inspect's effective_config,
// and the record itself is not rewritten by display commands.
func TestPSInspectLiveReconcile(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	v := rollbackFixture(t)
	sock := APIPath("web")
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/":
				_, _ = w.Write([]byte(`{"id":"web","state":"Paused","vmm_version":"1.19.0","app_name":"Firecracker"}`))
			case "/vm/config":
				_, _ = w.Write([]byte(`{"machine-config":{"vcpu_count":2,"mem_size_mib":512}}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
	}()
	cmd := exec.Command("bash", "-c", "sleep 30 & wait", "koto", "supervisor", "web")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	v.State, v.PID = "running", cmd.Process.Pid
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50 && !util.PidMatches(v.PID, "supervisor", "web"); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if !util.PidMatches(v.PID, "supervisor", "web") {
		t.Skip("fake supervisor cmdline does not match")
	}

	out, err := captureStdout(t, func() error { return PSCmd(nil) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "web") || !strings.Contains(out, "paused") || strings.Contains(out, "running") {
		t.Fatalf("ps must show live paused, not recorded running:\n%s", out)
	}
	out, err = captureStdout(t, func() error { return PSCmd([]string{"--json"}) })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"RecordedState": "running"`, `"LiveState": "paused"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("ps --json missing %s:\n%s", want, out)
		}
	}

	out, err = captureStdout(t, func() error { return InspectCmd([]string{"web"}) })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"recorded_state": "running"`, `"live_state": "paused"`,
		`"effective_config"`, `"vcpu_count": 2`} {
		if !strings.Contains(out, want) {
			t.Fatalf("inspect missing %s:\n%s", want, out)
		}
	}
	if got := readRecord(t, "web"); got.State != "running" {
		t.Fatalf("display reconcile rewrote record state to %q", got.State)
	}
}

// Recorded running but API unreachable: ps labels it, inspect
// carries live_error and no effective_config (never fake live truth).
func TestPSInspectAPIUnreachable(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	v := rollbackFixture(t)
	cmd := exec.Command("bash", "-c", "sleep 30 & wait", "koto", "supervisor", "web")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	v.State, v.PID = "running", cmd.Process.Pid
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50 && !util.PidMatches(v.PID, "supervisor", "web"); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if !util.PidMatches(v.PID, "supervisor", "web") {
		t.Skip("fake supervisor cmdline does not match")
	}
	out, err := captureStdout(t, func() error { return PSCmd(nil) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "running (api unreachable)") {
		t.Fatalf("ps must label unreachable API:\n%s", out)
	}
	out, err = captureStdout(t, func() error { return InspectCmd([]string{"web"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"live_error"`) || strings.Contains(out, `"effective_config"`) {
		t.Fatalf("inspect unreachable shape wrong:\n%s", out)
	}
}
