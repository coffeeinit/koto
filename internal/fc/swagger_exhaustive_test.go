package fc

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Exhaustive one-by-one verification of all 45 Firecracker v1.19.0
// swagger operations: populated request bodies asserted on the wire,
// realistic responses decoded. Complements TestSwagger119AllEndpoints
// (method/path presence) with body/response shape per operation.
func TestSwagger119ExhaustiveBodiesAndResponses(t *testing.T) {
	responses := map[string]string{
		"GET /":                       `{"id":"vm1","state":"Running","vmm_version":"1.19.0","app_name":"Firecracker"}`,
		"GET /balloon":                `{"amount_mib":64,"deflate_on_oom":true,"stats_polling_interval_s":1,"free_page_reporting":true,"free_page_hinting":true}`,
		"GET /balloon/statistics":     `{"target_pages":16384,"actual_pages":16000,"target_mib":64,"actual_mib":62,"free_memory":1000,"total_memory":2000}`,
		"GET /balloon/hinting/status": `{"host_cmd":1,"guest_cmd":2}`,
		"GET /enclave":                `{"cpu_ids":[0,1],"debug_mode":true,"hotplug_mode":true,"numa_nodes":[{"parent_numa":0,"vcpu_count":2,"mem_size_mib":512}]}`,
		"GET /machine-config":         `{"vcpu_count":2,"mem_size_mib":512,"smt":true,"cpu_template":"C3","huge_pages":"2M","track_dirty_pages":true,"pcie_hotplug_ports":4}`,
		"GET /mmds":                   `{"latest":{"meta-data":{"instance-id":"i-1"}}}`,
		"GET /hotplug/memory":         `{"total_size_mib":2048,"slot_size_mib":128,"block_size_mib":2,"plugged_size_mib":512,"requested_size_mib":1024}`,
		"GET /version":                `{"firecracker_version":"1.19.0"}`,
		"GET /vm/config":              `{"machine-config":{"vcpu_count":2,"mem_size_mib":512},"drives":[{"drive_id":"rootfs","path_on_host":"/r.img","is_root_device":true}],"network-interfaces":[{"iface_id":"eth0","host_dev_name":"tap0"}],"vsock":{"guest_cid":3,"uds_path":"/v.sock"}}`,
	}
	var seen []capturedRequest
	sock := startMockFCServer(t, func(req capturedRequest) (int, string) {
		seen = append(seen, req)
		if resp, ok := responses[req.Method+" "+req.Path]; ok {
			return http.StatusOK, resp
		}
		return http.StatusNoContent, ""
	})
	c := NewClient(sock)
	rl := &RateLimiter{Bandwidth: &TokenBucket{Size: 1000, OneTimeBurst: 500, RefillTime: 100}, Ops: &TokenBucket{Size: 10, RefillTime: 100}}
	no := false
	two, mem := 2, 512

	type step struct {
		op   string
		key  string // request body key that must be present ("" = GET/no body)
		call func() error
	}
	steps := []step{
		{"GET /", "", func() error {
			v, e := c.GetInstanceInfo()
			if e == nil && (v.ID != "vm1" || v.State != "Running" || v.VmmVersion != "1.19.0") {
				e = errBad(v)
			}
			return e
		}},
		{"PUT /actions", "action_type", func() error { return c.PutAction("FlushMetrics") }},
		{"GET /balloon", "", func() error { b, e := c.GetBalloon(); return checkJSON(b, e, "amount_mib", 64) }},
		{"PUT /balloon", "amount_mib", func() error {
			return c.PutBalloon(Balloon{AmountMiB: 64, DeflateOnOOM: true, StatsPollingIntervalS: 1, FreePageReporting: true, FreePageHinting: true})
		}},
		{"PATCH /balloon", "amount_mib", func() error { return c.PatchBalloon(BalloonUpdate{AmountMiB: 32}) }},
		{"GET /balloon/statistics", "", func() error { b, e := c.GetBalloonStats(); return checkJSON(b, e, "target_mib", 64) }},
		{"PATCH /balloon/statistics", "stats_polling_interval_s", func() error { return c.PatchBalloonStats(BalloonStatsUpdate{StatsPollingIntervalS: 5}) }},
		{"PATCH /balloon/hinting/start", "acknowledge_on_stop", func() error { return c.StartBalloonHinting(&BalloonHintingStart{AcknowledgeOnStop: true}) }},
		{"GET /balloon/hinting/status", "", func() error { b, e := c.GetBalloonHintingStatus(); return checkJSON(b, e, "host_cmd", 1) }},
		{"PATCH /balloon/hinting/stop", "", func() error { return c.StopBalloonHinting() }},
		{"PUT /boot-source", "kernel_image_path", func() error {
			return c.PutBootSource(BootSource{KernelImagePath: "/vmlinux", BootArgs: "console=ttyS0", InitrdPath: "/initrd"})
		}},
		{"PUT /cpu-config", "kvm_capabilities", func() error {
			return c.PutCpuConfig(CpuConfig{KvmCapabilities: []string{"121"}, CpuidModifiers: []CpuidLeafModifier{{Leaf: "0x0", Subleaf: "0x0", Flags: 0, Modifiers: []CpuidRegisterModifier{{Register: "eax", Bitmap: "0b00000000000000000000000000000001"}}}}})
		}},
		{"GET /enclave", "", func() error {
			v, e := c.GetEnclave()
			if e == nil && (!v.DebugMode || len(v.CPUIDs) != 2 || len(v.NumaNodes) != 1) {
				e = errBad(v)
			}
			return e
		}},
		{"PUT /enclave", "cpu_ids", func() error {
			return c.PutEnclave(EnclaveConfig{CPUIDs: []int{0, 1}, DebugMode: true, HotplugMode: true})
		}},
		{"PUT /drives/d0", "drive_id", func() error {
			return c.PutDrive(Drive{DriveID: "d0", PathOnHost: "/d.img", IsRoot: true, CacheType: "Writeback", IOEngine: "Async", NumQueues: 2, BlkSize: 512, Discard: true, ImageFormat: "Raw", Topology: &DriveTopology{MinIOSize: 8, OptIOSize: 8}, RateLimiter: rl})
		}},
		{"PATCH /drives/d0", "path_on_host", func() error { return c.PatchDrive(DrivePatch{DriveID: "d0", PathOnHost: "/d2.img", RateLimiter: rl}) }},
		{"DELETE /drives/d0", "force", func() error { return c.DeleteDrive("d0", true) }},
		{"PUT /device-passthrough/g0", "sbdf", func() error { return c.PutDevicePassthrough(DevicePassthrough{ID: "g0", SBDF: "0000:03:00.0"}) }},
		{"DELETE /device-passthrough/g0", "force", func() error { return c.DeleteDevicePassthrough("g0", false) }},
		{"PUT /pmem/p0", "path_on_host", func() error { return c.PutPmem(Pmem{ID: "p0", PathOnHost: "/p.img", ReadOnly: true, RateLimiter: rl}) }},
		{"PATCH /pmem/p0", "rate_limiter", func() error { return c.PatchPmem(PmemPatch{ID: "p0", RateLimiter: rl}) }},
		{"DELETE /pmem/p0", "force", func() error { return c.DeletePmem("p0", true) }},
		{"PUT /logger", "log_path", func() error {
			return c.PutLogger(Logger{LogPath: "/log", Level: "Info", ShowLevel: true, ShowLogOrigin: true, Module: "api_server"})
		}},
		{"GET /machine-config", "", func() error {
			v, e := c.GetMachineConfig()
			if e == nil && (v.VcpuCount != 2 || v.PCIeHotplugPorts != 4 || v.CPUTemplate != "C3") {
				e = errBad(v)
			}
			return e
		}},
		{"PUT /machine-config", "vcpu_count", func() error {
			return c.PutMachineConfig(MachineConfiguration{VcpuCount: 2, MemSizeMiB: 512, SMT: true, HugePages: "2M", TrackDirtyPages: true, PCIeHotplugPorts: 4})
		}},
		{"PATCH /machine-config", "vcpu_count", func() error { return c.PatchMachineConfig(MachineConfigPatch{VcpuCount: &two, MemSizeMiB: &mem}) }},
		{"PUT /metrics", "metrics_path", func() error {
			return c.PutMetrics(Metrics{MetricsPath: "/m.json", EmitID: true, Properties: map[string]string{"vm": "vm1"}})
		}},
		{"PUT /mmds", "latest", func() error { return c.PutMMDS(map[string]any{"latest": map[string]any{"x": "y"}}) }},
		{"PATCH /mmds", "latest", func() error { return c.PatchMMDS(map[string]any{"latest": map[string]any{"x": "z"}}) }},
		{"GET /mmds", "", func() error {
			b, e := c.GetMMDS()
			if e == nil && !strings.Contains(string(b), "instance-id") {
				e = errBad(string(b))
			}
			return e
		}},
		{"PUT /mmds/config", "network_interfaces", func() error {
			return c.PutMMDSConfig(MmdsConfig{Version: "V2", IPv4Address: "169.254.169.254", NetworkInterfaces: []string{"eth0"}, DisableHostGet: true})
		}},
		{"PUT /entropy", "rate_limiter", func() error { return c.PutEntropy(EntropyDevice{RateLimiter: rl}) }},
		{"PUT /serial", "serial_out_path", func() error {
			return c.PutSerial(SerialConfig{SerialOutPath: "/serial.log", RateLimiter: &TokenBucket{Size: 1024, RefillTime: 1000}})
		}},
		{"PUT /hotplug/memory", "total_size_mib", func() error {
			return c.PutHotplugMemory(HotplugMemory{TotalSizeMiB: 2048, SlotSizeMiB: 128, BlockSizeMiB: 2})
		}},
		{"PATCH /hotplug/memory", "requested_size_mib", func() error { return c.PatchHotplugMemory(HotplugMemoryUpdate{RequestedSizeMiB: 1024}) }},
		{"GET /hotplug/memory", "", func() error { b, e := c.GetHotplugMemory(); return checkJSON(b, e, "plugged_size_mib", 512) }},
		{"PUT /network-interfaces/eth0", "host_dev_name", func() error {
			return c.PutNetworkInterface(NetworkInterface{IfaceID: "eth0", HostDevName: "tap0", GuestMAC: "AA:FC:00:00:00:01", MTU: 9000, RxRateLimiter: rl, TxRateLimiter: rl})
		}},
		{"PATCH /network-interfaces/eth0", "rx_rate_limiter", func() error {
			return c.PatchNetworkInterface(NetworkInterfacePatch{IfaceID: "eth0", RxRateLimiter: rl})
		}},
		{"DELETE /network-interfaces/eth0", "force", func() error { return c.DeleteNetworkInterface("eth0", true) }},
		{"PUT /snapshot/create", "snapshot_path", func() error {
			return c.CreateSnapshot(SnapshotCreateParams{SnapshotType: "Diff", SnapshotPath: "/s.snap", MemFilePath: "/s.mem", SyncSnapshotFiles: &no})
		}},
		{"PUT /snapshot/load", "snapshot_path", func() error {
			return c.LoadSnapshot(SnapshotLoadParams{SnapshotPath: "/s.snap", MemBackend: &MemBackend{BackendType: "File", BackendPath: "/s.mem"}, ResumeVM: true, ClockRealtime: true, HugePages: "Snapshot", NetworkOverrides: []NetworkOverride{{IfaceID: "eth0", HostDevName: "tap1"}}, VsockOverride: &VsockOverride{UDSPath: "/v2.sock"}})
		}},
		{"GET /version", "", func() error {
			v, e := c.GetVersion()
			if e == nil && v.FirecrackerVersion != "1.19.0" {
				e = errBad(v)
			}
			return e
		}},
		{"PATCH /vm", "state", func() error { return c.SetState("Paused") }},
		{"GET /vm/config", "", func() error {
			v, e := c.GetVmConfig()
			if e == nil && (v.MachineConfig == nil || len(v.Drives) != 1 || len(v.NetworkInterfaces) != 1 || v.Vsock == nil) {
				e = errBad(v)
			}
			return e
		}},
		{"PUT /vsock", "guest_cid", func() error { return c.PutVsock(Vsock{GuestCID: 3, UDSPath: "/v.sock"}) }},
	}
	if len(steps) != 45 {
		t.Fatalf("steps = %d, want 45 swagger operations", len(steps))
	}
	for i, s := range steps {
		before := len(seen)
		if err := s.call(); err != nil {
			t.Fatalf("step %d %s: %v", i, s.op, err)
		}
		if len(seen) == before {
			t.Fatalf("step %d %s: no request sent", i, s.op)
		}
		// The step's own operation is its first request; graceful
		// hot-unplug deletes may follow it with GET /vm/config polls
		// until the device is gone.
		got := seen[before]
		if got.Method+" "+got.Path != s.op {
			t.Fatalf("step %d wire = %s %s, want %s", i, got.Method, got.Path, s.op)
		}
		for _, extra := range seen[before+1:] {
			if extra.Method+" "+extra.Path != "GET /vm/config" {
				t.Fatalf("step %d %s: unexpected extra request %s %s", i, s.op, extra.Method, extra.Path)
			}
		}
		if s.key != "" {
			if _, ok := got.Body[s.key]; !ok {
				t.Fatalf("step %d %s body missing %q: %v", i, s.op, s.key, got.Body)
			}
		}
	}
}

type badErr struct{ v any }

func (e badErr) Error() string {
	b, _ := json.Marshal(e.v)
	return "unexpected decoded response: " + string(b)
}
func errBad(v any) error { return badErr{v} }

func checkJSON(b []byte, err error, key string, want float64) error {
	if err != nil {
		return err
	}
	var m map[string]any
	if e := json.Unmarshal(b, &m); e != nil {
		return e
	}
	if m[key] != want {
		return errBad(m)
	}
	return nil
}
