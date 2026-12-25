package supervisor

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/vm"
)

func TestRotateConsoleLogDefaultBound(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	v := &vm.KotoVM{Name: "web", State: "created"} // no LogMaxSize: 16MiB default
	if err := os.MkdirAll(vm.Dir("web"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := vm.ConsolePath("web")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(17 << 20); err != nil {
		t.Fatal(err)
	}
	f.Close()
	rotateConsoleLog(v)
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("console.log past default bound not rotated: %v", err)
	}
	// Small log stays.
	if err := os.WriteFile(path, []byte("hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rotateConsoleLog(v)
	if _, err := os.Stat(path); err != nil {
		t.Fatal("small console.log rotated away")
	}
}

// Logger/metrics are PUT before snapshot load, in that order.
func TestApplyLoggerMetricsBeforeLoad(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	v := &vm.KotoVM{Name: "web", Image: "alpine:3.20", State: "created", CPUs: 1, MemoryMiB: 256,
		Logger: &vm.LoggerConfig{Level: "Info"}}
	if err := vm.Save(v); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(t.TempDir(), "fc.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var seen []string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		seen = append(seen, r.Method+" "+r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	if err := applyLoggerMetrics(fc.NewClient(sock), "web", false); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(seen, ",")
	if joined != "PUT /logger,PUT /metrics" {
		t.Fatalf("seen = %s, want PUT /logger,PUT /metrics", joined)
	}
	// Jailed paths are chroot /run files.
	seen = nil
	var bodies []map[string]any
	srv2 := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		bodies = append(bodies, m)
		w.WriteHeader(http.StatusNoContent)
	})}
	sock2 := filepath.Join(t.TempDir(), "fc2.sock")
	ln2, err := net.Listen("unix", sock2)
	if err != nil {
		t.Fatal(err)
	}
	defer ln2.Close()
	go func() { _ = srv2.Serve(ln2) }()
	defer srv2.Close()
	if err := applyLoggerMetrics(fc.NewClient(sock2), "web", true); err != nil {
		t.Fatal(err)
	}
	if bodies[0]["log_path"] != "/run/firecracker.log" || bodies[1]["metrics_path"] != "/run/metrics.json" {
		t.Fatalf("jailed paths = %v", bodies)
	}
}
