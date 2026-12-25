package supervisor

import (
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/bootcfg"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/vm"
)

// bootFresh must send every persisted field: logger, metrics
// emit_id/properties, eth0 mtu, extra rx/tx limiters, vsock_id,
// hotplug requested (PATCH after PUT), socket drives and mount IsRoot.
func TestBootFreshAppliesPersistedFields(t *testing.T) {
	type req struct {
		method, path string
		body         map[string]any
	}
	var seen []req
	sock := filepath.Join(t.TempDir(), "api.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			seen = append(seen, req{r.Method, r.URL.Path, body})
			w.WriteHeader(http.StatusNoContent)
		}))
	}()
	rl := &fc.RateLimiter{Bandwidth: &fc.TokenBucket{Size: 1024, RefillTime: 1000}}
	v := &vm.KotoVM{
		Name: "web", CPUs: 2, MemoryMiB: 512, Network: "default", MAC: "AA:FC:00:00:00:01",
		Eth0MTU: 9000,
		VsockID: "vsock7", VsockCID: 9,
		Logger:  &vm.LoggerConfig{LogPath: "/tmp/fc.log", Level: "Debug", ShowLevel: true, Module: "vmm"},
		Metrics: &vm.MetricsConfig{EmitID: true, Properties: map[string]string{"host": "a"}},
		ExtraInterfaces: []vm.VMInterface{
			{ID: "eth1", HostDev: "tap1", MTU: 1400, RxRateLimiter: rl, TxRateLimiter: rl},
		},
		MemoryHotplug: &vm.MemoryHotplugConfig{TotalSizeMiB: 1024, RequestedSizeMiB: 512},
	}
	drives := []bootcfg.FCDrive{
		{ID: "rootfs", Path: "/tmp/rootfs.img", IsRoot: true},
		{ID: "vu0", Socket: "/run/vu.sock", IsRoot: false},
		{ID: "data", Path: "/tmp/data.img", IsRoot: true},
	}
	img := &image.Image{}
	if err := bootFresh(fc.NewClient(sock), v, img, drives, nil); err != nil {
		t.Fatal(err)
	}
	find := func(method, path string) map[string]any {
		for _, r := range seen {
			if r.method == method && r.path == path {
				return r.body
			}
		}
		return nil
	}
	if b := find("PUT", "/logger"); b == nil || b["level"] != "Debug" || b["show_level"] != true ||
		b["show_log_origin"] != false || b["module"] != "vmm" || b["log_path"] != "/tmp/fc.log" {
		t.Fatalf("logger boot = %v (all: %+v)", b, seen)
	}
	if b := find("PUT", "/metrics"); b == nil || b["emit_id"] != true {
		t.Fatalf("metrics boot = %v", b)
	} else if props, _ := b["properties"].(map[string]any); props["host"] != "a" {
		t.Fatalf("metrics properties boot = %v", b)
	}
	if b := find("PUT", "/network-interfaces/eth0"); b == nil || b["mtu"] != float64(9000) {
		t.Fatalf("eth0 boot = %v", b)
	}
	if b := find("PUT", "/network-interfaces/eth1"); b == nil || b["rx_rate_limiter"] == nil || b["tx_rate_limiter"] == nil {
		t.Fatalf("eth1 boot = %v", b)
	}
	if b := find("PUT", "/vsock"); b == nil || b["vsock_id"] != nil || b["guest_cid"] != float64(9) { // vsock_id deprecated: never sent
		t.Fatalf("vsock boot = %v", b)
	}
	if b := find("PATCH", "/hotplug/memory"); b == nil || b["requested_size_mib"] != float64(512) {
		t.Fatalf("hotplug boot patch = %v", b)
	}
	if b := find("PUT", "/drives/vu0"); b == nil || b["socket"] != "/run/vu.sock" {
		t.Fatalf("socket drive boot = %v", b)
	} else if _, bad := b["path_on_host"]; bad {
		t.Fatalf("socket drive must omit path_on_host: %v", b)
	}
	if b := find("PUT", "/drives/data"); b == nil || b["is_root_device"] != true {
		t.Fatalf("mount IsRoot boot = %v", b)
	}
	// Hotplug routing order (Firecracker): PUT config pre-boot,
	// InstanceStart, then PATCH requested_size post-start.
	// PATCH before start is rejected: "requested operation not
	// supported before starting microVM".
	putIdx, patchIdx, startIdx := -1, -1, -1
	for i, r := range seen {
		if r.method == "PUT" && r.path == "/hotplug/memory" {
			putIdx = i
		}
		if r.method == "PATCH" && r.path == "/hotplug/memory" {
			patchIdx = i
		}
		if r.method == "PUT" && r.path == "/actions" {
			startIdx = i
		}
	}
	if putIdx < 0 || startIdx < putIdx || patchIdx < startIdx {
		t.Fatalf("hotplug order put=%d start=%d patch=%d (want put < start < patch)", putIdx, startIdx, patchIdx)
	}
	// dmb_size_mib is confidential-enclave only, and enclave is
	// incompatible with hotplug/socket drives above: separate VM.
	seen = nil
	enc := &vm.KotoVM{
		Name: "enc", CPUs: 2, MemoryMiB: 512, Network: "default", MAC: "AA:FC:00:00:00:02",
		Eth0MTU: 9000, Eth0DmbSizeMiB: 4,
		Enclave: &vm.EnclaveConfig{Enabled: true},
	}
	if err := bootFresh(fc.NewClient(sock), enc, img, drives[:1], nil); err != nil {
		t.Fatal(err)
	}
	if b := find("PUT", "/network-interfaces/eth0"); b == nil || b["dmb_size_mib"] != float64(4) {
		t.Fatalf("enclave eth0 dmb boot = %v", b)
	}
}
