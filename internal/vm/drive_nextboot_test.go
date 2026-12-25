package vm

import (
	"encoding/json"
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

func driveFixture(t *testing.T) *KotoVM {
	t.Helper()
	v := rollbackFixture(t)
	v.Mounts = append(v.Mounts,
		VMMount{DriveID: "data0", Volume: "data-vol", Dest: "/data"},
		VMMount{DriveID: "file0", Dest: "/file", PathOnHost: "/tmp/file.img"})
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	return v
}

// Alias references (volume name, 1-based index) resolve to the
// canonical drive_id in output and on the record.
func TestDriveAliasCanonicalStopped(t *testing.T) {
	driveFixture(t)
	out, err := captureStdout(t, func() error {
		return DriveCmd([]string{"cache", "set", "web", "data-vol", "Writeback"})
	})
	if err != nil || !strings.Contains(out, "web data0") {
		t.Fatalf("cache by volume alias: out=%q err=%v", out, err)
	}
	out, err = captureStdout(t, func() error {
		return DriveCmd([]string{"readonly", "set", "web", "2", "true"})
	})
	if err != nil || !strings.Contains(out, "web data0") {
		t.Fatalf("readonly by index alias: out=%q err=%v", out, err)
	}
	got := readRecord(t, "web")
	if got.Mounts[1].CacheType != "Writeback" || !got.Mounts[1].RO {
		t.Fatalf("alias attrs not persisted on canonical drive: %+v", got.Mounts[1])
	}
	if err := DriveCmd([]string{"detach", "web", "nope"}); err == nil {
		t.Fatal("detach unknown drive accepted")
	}
	out, err = captureStdout(t, func() error { return DriveCmd([]string{"detach", "web", "3"}) })
	if err != nil || !strings.Contains(out, "file0") {
		t.Fatalf("detach by index alias: out=%q err=%v", out, err)
	}
}

// Live VM: next-boot-only attrs stop-first (nothing recorded, no API
// call); path PATCHes live with the canonical drive_id even when
// addressed by alias; detach DELETEs the canonical ID.
func TestDriveNextBootAttrsLiveStopFirst(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	v := driveFixture(t)
	type req struct{ method, path string }
	var seen []req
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
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			seen = append(seen, req{r.Method, r.URL.Path})
			w.WriteHeader(http.StatusNoContent)
		}))
	}()
	cmd := exec.Command("bash", "-c", "sleep 30 & wait", "koto", "supervisor", "web")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	v.State, v.PID, v.PCIeHotplugPorts = "running", cmd.Process.Pid, 2
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50 && !util.PidMatches(v.PID, "supervisor", "web"); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if !util.PidMatches(v.PID, "supervisor", "web") {
		t.Skip("fake supervisor cmdline does not match")
	}

	for _, args := range [][]string{
		{"cache", "set", "web", "data-vol", "Writeback"},
		{"partuuid", "set", "web", "data0", "abc"},
		{"topology", "set", "web", "data0", "--min-io-size", "512"},
	} {
		err := DriveCmd(args)
		if err == nil || !strings.Contains(err.Error(), "next-boot-only") ||
			!strings.Contains(err.Error(), "stop the VM first") {
			t.Fatalf("live drive %v err = %v, want next-boot-only stop-first", args, err)
		}
	}
	if got := readRecord(t, "web"); got.Mounts[1].CacheType != "" || got.Mounts[1].PartUUID != "" {
		t.Fatalf("next-boot attr silently recorded live: %+v", got.Mounts[1])
	}
	if len(seen) != 0 {
		t.Fatalf("next-boot attr made API calls: %+v", seen)
	}

	// path is PATCH-able live; alias in, canonical drive_id on wire.
	out, err := captureStdout(t, func() error {
		return DriveCmd([]string{"path", "set", "web", "3", "/tmp/new.img"})
	})
	if err != nil || !strings.Contains(out, "web file0") {
		t.Fatalf("live path by alias: out=%q err=%v", out, err)
	}
	if len(seen) != 1 || seen[0] != (req{"PATCH", "/drives/file0"}) {
		t.Fatalf("live path PATCH = %+v, want PATCH /drives/file0", seen)
	}
	if got := readRecord(t, "web"); got.Mounts[2].PathOnHost != "/tmp/new.img" {
		t.Fatalf("live path not persisted: %+v", got.Mounts[1])
	}

	seen = nil
	out, err = captureStdout(t, func() error { return DriveCmd([]string{"detach", "web", "data-vol"}) })
	if err != nil || !strings.Contains(out, "data0") {
		t.Fatalf("live detach by alias: out=%q err=%v", out, err)
	}
	// DELETE canonical ID, then waitDeviceGone polls GET /vm/config.
	if len(seen) < 1 || seen[0].method != "DELETE" || seen[0].path != "/drives/data0" {
		t.Fatalf("live detach DELETE = %+v, want DELETE /drives/data0", seen)
	}
}
