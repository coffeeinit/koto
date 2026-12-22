package supervisor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coffeeinit/koto/internal/bootcfg"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/vm"
)

func TestRestartDecisionAndBackoff(t *testing.T) {
	cases := []struct {
		policy string
		code   int
		stop   bool
		want   bool
	}{
		{"always", 0, false, true},
		{"always", 1, false, true},
		{"always", 0, true, false},
		{"on-failure", 0, false, false},
		{"on-failure", 137, false, true},
		{"on-failure", 1, true, false},
		{"no", 1, false, false},
		{"", 1, false, false},
	}
	for _, tc := range cases {
		if got := restartDecision(tc.policy, tc.code, tc.stop); got != tc.want {
			t.Errorf("restartDecision(%q,%d,%v)=%v want %v", tc.policy, tc.code, tc.stop, got, tc.want)
		}
	}
	if restartBackoff(1) != time.Second || restartBackoff(2) != 2*time.Second ||
		restartBackoff(3) != 4*time.Second || restartBackoff(20) != 30*time.Second {
		t.Fatalf("backoff: %v %v %v %v", restartBackoff(1), restartBackoff(2), restartBackoff(3), restartBackoff(20))
	}
}

func TestResolveExitCode(t *testing.T) {
	if got := resolveExitCode(3, true, nil); got != 3 {
		t.Fatalf("marker wins: %d", got)
	}
	if got := resolveExitCode(0, false, nil); got != 0 {
		t.Fatalf("clean FC exit must be 0, not 137: %d", got)
	}
	cmd := exec.Command("sh", "-c", "exit 7")
	err := cmd.Run()
	if got := resolveExitCode(0, false, err); got != 7 {
		t.Fatalf("FC exit status: %d", got)
	}
	cmd = exec.Command("sh", "-c", "kill -TERM $$")
	err = cmd.Run()
	if got := resolveExitCode(0, false, err); got != 128+15 {
		t.Fatalf("FC signalled: %d", got)
	}
}

func TestTimestampCopyLongLine(t *testing.T) {
	long := strings.Repeat("x", 200*1024)
	var out bytes.Buffer
	timestampCopy(strings.NewReader(long+"\nafter\n"), &out)
	if !strings.Contains(out.String(), "[truncated]") || !strings.Contains(out.String(), "after") {
		t.Fatalf("long line must truncate and copying must continue; tail=%q",
			out.String()[max(0, out.Len()-200):])
	}
}

func TestRotatingWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.log")
	w, err := newRotatingWriter(path, 100, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		fmt.Fprintf(w, "line-%d %s\n", i, strings.Repeat("y", 40))
	}
	w.Close()
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("rotation did not happen: %v", err)
	}
	if st, _ := os.Stat(path); st.Size() > 200 {
		t.Fatalf("console log not bounded: %d bytes", st.Size())
	}
}

// TestWaitFCExitJailerParent simulates --new-pid-ns: the spawned
// jailer parent exits at once, Firecracker (a script named
// firecracker carrying the VM name) lives on. waitFCExit must wait
// for the real process, not the parent.
func TestWaitFCExitJailerParent(t *testing.T) {
	dir := t.TempDir()
	fakeFC := filepath.Join(dir, "firecracker")
	if err := os.WriteFile(fakeFC, []byte("#!/bin/sh\nsleep 0.6\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	real := exec.Command(fakeFC, "web")
	if err := real.Start(); err != nil {
		t.Fatal(err)
	}
	go real.Wait()
	chroot := filepath.Join(dir, "root")
	if err := os.MkdirAll(chroot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chroot, "firecracker.pid"),
		[]byte(fmt.Sprint(real.Process.Pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	parent := exec.Command("true")
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	spec := jailer.DefaultSpec() // NewPidNS=true
	start := time.Now()
	realPID := discoverFCPID(parent, spec, chroot)
	if realPID != real.Process.Pid {
		t.Fatalf("discoverFCPID = %d want %d", realPID, real.Process.Pid)
	}
	res := waitFCExit(parent, spec, chroot, "web", realPID)
	if time.Since(start) < 400*time.Millisecond {
		t.Fatalf("waitFCExit returned after %v; it waited for the jailer parent, not Firecracker", time.Since(start))
	}
	if res.RealPID != real.Process.Pid {
		t.Fatalf("res = %+v", res)
	}
}

func TestValidateJailerForVMFSize(t *testing.T) {
	v := &vm.KotoVM{Name: "web", MemoryMiB: 1024}
	spec := jailer.DefaultSpec()
	spec.FSizeMiB = 512
	if err := validateJailerForVM(v, spec); err == nil ||
		!strings.Contains(err.Error(), "fsize") {
		t.Fatalf("small fsize err=%v", err)
	}
	spec.FSizeMiB = 2048
	if err := validateJailerForVM(v, spec); err != nil {
		t.Fatalf("adequate fsize: %v", err)
	}
	spec.ID = "bad_id"
	if err := validateJailerForVM(v, spec); err == nil {
		t.Fatal("bad jailer id accepted")
	}
}

// TestBootFreshJailedVhostAndMemBackend: socket drive and SharedMemfd
// backend paths are translated into the chroot, never host paths.
func TestBootFreshJailedVhostAndMemBackend(t *testing.T) {
	var seen []map[string]any
	var paths []string
	sock := filepath.Join(t.TempDir(), "api.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, body)
		paths = append(paths, r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Setenv("KOTO_HOME", t.TempDir())
	v := &vm.KotoVM{Name: "web", CPUs: 1, MemoryMiB: 256, Network: "none",
		MemBackendType: "SharedMemfd", MemBackendPath: "/host/backend.sock"}
	drives := []bootcfg.FCDrive{{ID: "vu0", Socket: "/host/vu.sock"}}
	chrootMap := map[string]string{
		"/host/vu.sock":      "/run/vu.sock",
		"/host/backend.sock": "/run/backend.sock",
	}
	if err := bootFresh(fc.NewClient(sock), v, &image.Image{}, drives, chrootMap); err != nil {
		t.Fatal(err)
	}
	for i, p := range paths {
		if p == "/drives/vu0" && seen[i]["socket"] != "/run/vu.sock" {
			t.Fatalf("jailed vhost socket = %v", seen[i])
		}
		if p == "/machine-config" {
			mb, _ := seen[i]["mem_backend"].(map[string]any)
			if mb["backend_path"] != "/run/backend.sock" {
				t.Fatalf("jailed mem backend = %v", mb)
			}
		}
	}
}

// TestLoadSnapshotJailedTranslation: vmstate/mem paths staged and
// translated; managed UFFD handler bound inside the chroot.
func TestLoadSnapshotJailedTranslation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	snap := vm.SnapDir("web", "snap-1")
	if err := os.MkdirAll(snap, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"vmstate", "mem"} {
		if err := os.WriteFile(filepath.Join(snap, n), []byte("payload-"+n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// restore-opts: managed Uffd (no mem-path recorded as managed socket)
	opts := fmt.Sprintf(`{"snapshot_path":%q,"mem_backend":{"backend_type":"Uffd","backend_path":%q},"resume_vm":true}`,
		filepath.Join(snap, "vmstate"), filepath.Join(vm.Dir("web"), "uffd.sock"))
	if err := os.WriteFile(filepath.Join(vm.Dir("web"), "restore-opts.json"), []byte(opts), 0o600); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	sock := filepath.Join(t.TempDir(), "api.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusNoContent)
	}))
	spec := jailer.DefaultSpec()
	spec.ChrootBaseDir = filepath.Join(home, "jailer")
	chroot := jailer.ChrootRoot(spec, "web")
	if err := os.MkdirAll(filepath.Join(chroot, "run"), 0o700); err != nil {
		t.Fatal(err)
	}
	handler, err := loadSnapshotWithOpts(fc.NewClient(sock), "web", "snap-1", spec, chroot, nil)
	if err != nil {
		t.Fatal(err)
	}
	if handler == nil {
		t.Fatal("managed UFFD handler not started")
	}
	defer handler.Close()
	if got["snapshot_path"] != "/vmstate" {
		t.Fatalf("jailed snapshot_path = %v", got["snapshot_path"])
	}
	mb, _ := got["mem_backend"].(map[string]any)
	if mb["backend_type"] != "Uffd" || mb["backend_path"] != "/run/uffd.sock" {
		t.Fatalf("jailed uffd backend = %v", mb)
	}
	if st, err := os.Stat(filepath.Join(chroot, "run", "uffd.sock")); err != nil || st.Mode()&os.ModeSocket == 0 {
		t.Fatalf("handler socket inside chroot: %v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(chroot, "vmstate")); err != nil {
		t.Fatalf("vmstate not staged: %v", err)
	}
	_ = syscall.SIGTERM
}

func TestEffectiveFCOptsAutoEnablePCI(t *testing.T) {
	// shop-db shape: vm pcie_hotplug_ports, no firecracker block.
	v := &vm.KotoVM{Name: "shop-db", PCIeHotplugPorts: 4}
	if o := effectiveFCOpts(v); !o.EnablePCI {
		t.Fatal("pcie_hotplug_ports > 0 must auto-enable --enable-pci")
	}
	if v.Firecracker != nil {
		t.Fatal("effectiveFCOpts must not mutate the stored record")
	}
	plain := &vm.KotoVM{Name: "plain"}
	if o := effectiveFCOpts(plain); o.EnablePCI {
		t.Fatal("no ports/passthrough must not enable PCI")
	}
	stored := &vm.KotoVM{Name: "api", PCIeHotplugPorts: 8,
		Firecracker: &fc.StartOptions{EnablePCI: true, BootTimer: true}}
	if o := effectiveFCOpts(stored); !o.EnablePCI || !o.BootTimer {
		t.Fatalf("stored options must carry over: %+v", o)
	}
}
