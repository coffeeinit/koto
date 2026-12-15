package fc

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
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

	if err := c.PutEnclave(Enclave{Enabled: true}); err != nil {
		t.Fatalf("PutEnclave: %v", err)
	}

	if err := c.PutPmem(Pmem{ID: "pmem0", PathOnHost: "/tmp/pmem0.img", ReadOnly: true}); err != nil {
		t.Fatalf("PutPmem: %v", err)
	}
	if err := c.DeletePmem("pmem0", true); err != nil {
		t.Fatalf("DeletePmem: %v", err)
	}

	if err := c.PutDevicePassthrough(DevicePassthrough{
		ID:         "gpu0",
		Type:       "vfio-pci",
		PCIAddress: "0000:03:00.0",
		MSIVectors: 4,
	}); err != nil {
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
	if seen[1].Path != "/enclave" || seen[1].Body["enabled"] != true {
		t.Fatalf("unexpected enclave request: %+v", seen[1])
	}
	if seen[3].Method != "DELETE" || seen[3].Path != "/pmem/pmem0?force=true" {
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
	if seen[7].Method != "DELETE" || seen[7].Path != "/drives/vol0?force=true" {
		t.Fatalf("unexpected delete drive request: %+v", seen[7])
	}
}
