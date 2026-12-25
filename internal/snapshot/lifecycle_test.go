package snapshot

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
)

// mockFC serves the Firecracker API socket for one VM and records
// "METHOD path" lines; handler decides status/body per request.
func mockFC(t *testing.T, vmName string, handler func(method, path string, body map[string]any) (int, string)) *[]string {
	t.Helper()
	dir := vmDir(vmName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", apiSock(vmName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var mu sync.Mutex
	var seen []string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/version" {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"firecracker_version":"1.19.0"}`)
			return
		}
		code, resp := handler(r.Method, r.URL.Path, body)
		if code == 0 {
			code = http.StatusNoContent
		}
		w.WriteHeader(code)
		if resp != "" {
			_, _ = io.WriteString(w, resp)
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return &seen
}

func snapHooks(state string) Hooks {
	return Hooks{
		Load: func(name string) (*VMInfo, error) {
			return &VMInfo{Name: name, State: state, Image: "img", CPUs: 2, MemoryMiB: 512}, nil
		},
		Names: func() []string { return []string{"web"} },
	}
}

func writeVMJSON(t *testing.T, name, state string, trackDirty bool) {
	t.Helper()
	dir := vmDir(name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rec := map[string]any{"Name": name, "State": state, "TrackDirtyPages": trackDirty}
	data, _ := json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(dir, "vm.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCreatePausedAllowedAndSyncDefault(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	writeVMJSON(t, "web", "paused", false)
	var createBody map[string]any
	seen := mockFC(t, "web", func(method, path string, body map[string]any) (int, string) {
		if path == "/snapshot/create" {
			createBody = body
			// Firecracker writes the files; simulate.
			_ = os.WriteFile(body["snapshot_path"].(string), []byte("s"), 0o600)
			_ = os.WriteFile(body["mem_file_path"].(string), []byte("m"), 0o600)
		}
		return 0, ""
	})
	if err := create([]string{"web", "--label", "s1"}, snapHooks("paused")); err != nil {
		t.Fatalf("paused create: %v", err)
	}
	if createBody["sync_snapshot_files"] != true {
		t.Fatalf("sync default = %v, want true", createBody["sync_snapshot_files"])
	}
	for _, req := range *seen {
		if strings.Contains(req, "/vm") {
			t.Fatalf("paused VM must not be paused/resumed, saw %v", *seen)
		}
	}
	if _, err := os.Stat(filepath.Join(snapDir("web", "s1"), "snapshot.json")); err != nil {
		t.Fatalf("meta missing: %v", err)
	}
}

func TestCreateDiffPrecheck(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	writeVMJSON(t, "web", "running", false)
	seen := mockFC(t, "web", func(method, path string, body map[string]any) (int, string) {
		if path == "/vm/config" {
			return http.StatusOK, `{"machine-config":{"vcpu_count":2,"mem_size_mib":512,"track_dirty_pages":false}}`
		}
		return 0, ""
	})
	err := create([]string{"web", "--label", "d1", "--diff"}, snapHooks("running"))
	if err == nil || !strings.Contains(err.Error(), "track_dirty_pages") {
		t.Fatalf("diff without tracking err = %v", err)
	}
	for _, req := range *seen {
		if strings.Contains(req, "PATCH") || strings.Contains(req, "snapshot/create") {
			t.Fatalf("precheck must fail before pause/create, saw %v", *seen)
		}
	}
}

func TestCreateResumeFailureRecordsPaused(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	writeVMJSON(t, "web", "running", false)
	mockFC(t, "web", func(method, path string, body map[string]any) (int, string) {
		switch {
		case path == "/snapshot/create":
			_ = os.WriteFile(body["snapshot_path"].(string), []byte("s"), 0o600)
			_ = os.WriteFile(body["mem_file_path"].(string), []byte("m"), 0o600)
			return 0, ""
		case path == "/vm" && body["state"] == "Resumed":
			return http.StatusBadRequest, `{"fault_message":"resume boom"}`
		}
		return 0, ""
	})
	err := create([]string{"web", "--label", "s1"}, snapHooks("running"))
	if err == nil || !strings.Contains(err.Error(), "left paused") {
		t.Fatalf("resume failure err = %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(vmDir("web"), "vm.json"))
	var rec map[string]any
	_ = json.Unmarshal(data, &rec)
	if rec["State"] != "paused" {
		t.Fatalf("recorded state = %v, want paused (not running)", rec["State"])
	}
	if _, err := os.Stat(filepath.Join(snapDir("web", "s1"), "snapshot.json")); err != nil {
		t.Fatalf("snapshot meta should be saved despite resume failure: %v", err)
	}
}

func TestCreateStoppedClearError(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	err := create([]string{"web"}, snapHooks("exited"))
	if err == nil || !strings.Contains(err.Error(), "not running or paused") {
		t.Fatalf("stopped create err = %v", err)
	}
}
