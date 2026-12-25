package fc

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

type capturedRequest struct {
	Method string
	Path   string
	Body   map[string]any
}

func startMockFCServer(t *testing.T, handler func(req capturedRequest) (int, string)) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "fc.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			if len(raw) > 0 {
				_ = json.Unmarshal(raw, &body)
			}
			code, resp := handler(capturedRequest{
				Method: r.Method,
				Path:   r.URL.RequestURI(),
				Body:   body,
			})
			if code == 0 {
				code = http.StatusNoContent
			}
			w.WriteHeader(code)
			if resp != "" {
				_, _ = io.WriteString(w, resp)
			}
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sock
}

func TestClientFirecracker119Endpoints(t *testing.T) {
	var seen []capturedRequest
	sock := startMockFCServer(t, func(req capturedRequest) (int, string) {
		seen = append(seen, req)
		return http.StatusNoContent, ""
	})
	c := NewClient(sock)

	if err := c.PutMachineConfig(MachineConfiguration{
		VcpuCount:        2,
		MemSizeMiB:       512,
		SMT:              true,
		CPUTemplate:      "C3",
		HugePages:        "2M",
		TrackDirtyPages:  true,
		PCIeHotplugPorts: 4,
	}); err != nil {
		t.Fatalf("PutMachineConfig: %v", err)
	}

	if err := c.PutEnclave(Enclave{DebugMode: true}); err != nil {
		t.Fatalf("PutEnclave: %v", err)
	}

	if err := c.PutPmem(Pmem{ID: "pmem0", PathOnHost: "/tmp/pmem0.img", ReadOnly: true}); err != nil {
		t.Fatalf("PutPmem: %v", err)
	}
	if err := c.DeletePmem("pmem0", true); err != nil {
		t.Fatalf("DeletePmem: %v", err)
	}

	if err := c.PutDevicePassthrough(DevicePassthrough{ID: "gpu0", SBDF: "0000:03:00.0"}); err != nil {
		t.Fatalf("PutDevicePassthrough: %v", err)
	}

	if err := c.PatchHotplugMemory(HotplugMemoryUpdate{RequestedSizeMiB: 2048}); err != nil {
		t.Fatalf("PatchHotplugMemory: %v", err)
	}

	if err := c.LoadSnapshot(SnapshotLoadParams{
		SnapshotPath:    "/tmp/vm.snap",
		MemBackend:      &MemBackend{BackendType: "SharedMemfd", BackendPath: "/dev/shm/vm.mem"},
		ClockRealtime:   true,
		HugePages:       "2M",
		TrackDirtyPages: true,
		DriveOverrides:  []DriveOverride{{DriveID: "rootfs", PathOnHost: "/tmp/rootfs.sqfs"}},
		PmemOverrides:   []PmemOverride{{ID: "pmem0", PathOnHost: "/tmp/pmem0.img"}},
		VsockOverride:   &VsockOverride{UDSPath: "/tmp/vsock.sock"},
	}); err != nil {
		t.Fatalf("LoadSnapshot: %v", err)
	}

	if err := c.DeleteDrive("vol0", true); err != nil {
		t.Fatalf("DeleteDrive: %v", err)
	}

	if len(seen) != 8 {
		t.Fatalf("expected 8 requests, got %d", len(seen))
	}
	if seen[0].Path != "/machine-config" || seen[0].Body["cpu_template"] != "C3" {
		t.Fatalf("unexpected machine-config request: %+v", seen[0])
	}
	if seen[0].Body["pcie_hotplug_ports"] != float64(4) {
		t.Fatalf("expected pcie_hotplug_ports=4, got %v", seen[0].Body["pcie_hotplug_ports"])
	}
	if seen[1].Path != "/enclave" || seen[1].Body["debug_mode"] != true {
		t.Fatalf("unexpected enclave request: %+v", seen[1])
	}
	if seen[3].Method != "DELETE" || seen[3].Path != "/pmem/pmem0" || seen[3].Body["force"] != true {
		t.Fatalf("unexpected pmem delete request: %+v", seen[3])
	}
	if seen[4].Method != "PUT" || seen[4].Path != "/device-passthrough/gpu0" {
		t.Fatalf("unexpected passthrough request: %+v", seen[4])
	}
	if seen[5].Method != "PATCH" || seen[5].Path != "/hotplug/memory" || seen[5].Body["requested_size_mib"] != float64(2048) {
		t.Fatalf("unexpected hotplug memory request: %+v", seen[5])
	}
	if seen[6].Path != "/snapshot/load" || seen[6].Body["clock_realtime"] != true {
		t.Fatalf("unexpected snapshot/load request: %+v", seen[6])
	}
	if seen[7].Method != "DELETE" || seen[7].Path != "/drives/vol0" || seen[7].Body["force"] != true {
		t.Fatalf("unexpected delete drive request: %+v", seen[7])
	}
}

// Typed wire shapes must match the Firecracker v1.19.0 swagger exactly.
func TestTypedWireShapes(t *testing.T) {
	marshal := func(v any) map[string]any {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %T: %v", v, err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("unmarshal %s: %v", b, err)
		}
		return m
	}

	// Enclave hotplug_mode is a bool.
	if m := marshal(EnclaveConfig{HotplugMode: true}); m["hotplug_mode"] != true {
		t.Fatalf("hotplug_mode = %v, want true", m["hotplug_mode"])
	}
	var enc EnclaveConfig
	if err := json.Unmarshal([]byte(`{"hotplug_mode":true}`), &enc); err != nil || !enc.HotplugMode {
		t.Fatalf("decode enclave: %+v err=%v", enc, err)
	}

	// Balloon hinting status commands are ints.
	var hint BalloonHintingStatus
	if err := json.Unmarshal([]byte(`{"host_cmd":1,"guest_cmd":2}`), &hint); err != nil || hint.HostCmd != 1 || hint.GuestCmd != 2 {
		t.Fatalf("decode hinting status: %+v err=%v", hint, err)
	}

	// Serial rate_limiter is a bare TokenBucket, not bandwidth/ops.
	m := marshal(SerialConfig{RateLimiter: &TokenBucket{Size: 1024, RefillTime: 1000}})
	rl, ok := m["rate_limiter"].(map[string]any)
	if !ok || rl["size"] != float64(1024) || rl["refill_time"] != float64(1000) {
		t.Fatalf("serial rate_limiter = %v, want token bucket", m["rate_limiter"])
	}
	if _, bad := rl["bandwidth"]; bad {
		t.Fatalf("serial rate_limiter must not nest bandwidth: %v", rl)
	}

	// NetworkInterface has no queues wire field.
	if m := marshal(NetworkInterface{IfaceID: "eth0", HostDevName: "tap0"}); m["queues"] != nil {
		t.Fatalf("network interface must not send queues: %v", m)
	}

	// Socket (vhost-user) drives omit path_on_host and is_read_only.
	m = marshal(Drive{DriveID: "d0", Socket: "/run/vu.sock"})
	if m["socket"] != "/run/vu.sock" {
		t.Fatalf("drive socket = %v", m["socket"])
	}
	if _, bad := m["path_on_host"]; bad {
		t.Fatalf("socket drive must omit path_on_host: %v", m)
	}
	if _, bad := m["is_read_only"]; bad {
		t.Fatalf("socket drive must omit is_read_only: %v", m)
	}
	if m := marshal(Drive{DriveID: "d0", PathOnHost: "/tmp/d.img", IsReadOnly: true}); m["path_on_host"] != "/tmp/d.img" || m["is_read_only"] != true {
		t.Fatalf("file drive = %v", m)
	}

	// sync_snapshot_files is *bool: explicit false is sent, nil omitted.
	no := false
	if m := marshal(SnapshotCreateParams{SyncSnapshotFiles: &no}); m["sync_snapshot_files"] != false {
		t.Fatalf("sync_snapshot_files = %v, want explicit false", m["sync_snapshot_files"])
	}
	if m := marshal(SnapshotCreateParams{}); m["sync_snapshot_files"] != nil {
		t.Fatalf("sync_snapshot_files must be omitted when nil: %v", m)
	}
}

// All hot-unplug DELETEs send an UnplugParams JSON body, no ?force= query.
func TestUnplugParamsBodyOnDeletes(t *testing.T) {
	var seen []capturedRequest
	sock := startMockFCServer(t, func(req capturedRequest) (int, string) {
		seen = append(seen, req)
		return http.StatusNoContent, ""
	})
	c := NewClient(sock)
	for _, del := range []func() error{
		func() error { return c.DeleteDrive("d0", false) },
		func() error { return c.DeletePmem("p0", true) },
		func() error { return c.DeleteNetworkInterface("eth0", false) },
		func() error { return c.DeleteDevicePassthrough("g0", true) },
	} {
		if err := del(); err != nil {
			t.Fatalf("delete: %v", err)
		}
	}
	want := []struct {
		path  string
		force bool
	}{
		{"/drives/d0", false},
		{"/pmem/p0", true},
		{"/network-interfaces/eth0", false},
		{"/device-passthrough/g0", true},
	}
	// Graceful deletes also poll GET /vm/config until gone; filter
	// to the DELETEs for the wire-shape assertion.
	var deletes []capturedRequest
	for _, req := range seen {
		if req.Method == "DELETE" {
			deletes = append(deletes, req)
		}
	}
	if len(deletes) != len(want) {
		t.Fatalf("expected %d deletes, got %d (%+v)", len(want), len(deletes), seen)
	}
	for i, w := range want {
		if deletes[i].Path != w.path || deletes[i].Body["force"] != w.force {
			t.Fatalf("delete %d = %+v, want DELETE %s force=%v", i, deletes[i], w.path, w.force)
		}
	}
}

// Non-2xx bodies decode fault_message instead of dumping raw JSON.
func TestErrorFaultMessageDecoded(t *testing.T) {
	sock := startMockFCServer(t, func(req capturedRequest) (int, string) {
		return http.StatusBadRequest, `{"fault_message":"drive is root device"}`
	})
	c := NewClient(sock)
	if err := c.DeleteDrive("rootfs", true); err == nil ||
		!strings.Contains(err.Error(), "drive is root device") ||
		strings.Contains(err.Error(), "fault_message") {
		t.Fatalf("Do error = %v, want decoded fault_message", err)
	}
	if _, err := c.Get("/machine-config"); err == nil ||
		!strings.Contains(err.Error(), "drive is root device") ||
		strings.Contains(err.Error(), "fault_message") {
		t.Fatalf("Get error = %v, want decoded fault_message", err)
	}
}
