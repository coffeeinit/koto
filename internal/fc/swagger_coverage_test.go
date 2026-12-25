package fc

import (
	"net/http"
	"sort"
	"testing"
)

// Every operation in the official Firecracker v1.19.0 swagger
// (src/firecracker/swagger/firecracker.yaml, tag v1.19.0) must be
// reachable through a typed client method. 45 operations, 28 paths.
func TestSwagger119AllEndpoints(t *testing.T) {
	seen := map[string]bool{}
	sock := startMockFCServer(t, func(req capturedRequest) (int, string) {
		seen[req.Method+" "+req.Path] = true
		return http.StatusOK, `{}`
	})
	c := NewClient(sock)
	calls := []func() error{
		func() error { _, e := c.GetInstanceInfo(); return e },
		func() error { return c.PutAction("InstanceStart") },
		func() error { _, e := c.GetBalloon(); return e },
		func() error { return c.PutBalloon(Balloon{}) },
		func() error { return c.PatchBalloon(BalloonUpdate{}) },
		func() error { _, e := c.GetBalloonStats(); return e },
		func() error { return c.PatchBalloonStats(BalloonStatsUpdate{}) },
		func() error { return c.StartBalloonHinting(&BalloonHintingStart{AcknowledgeOnStop: true}) },
		func() error { _, e := c.GetBalloonHintingStatus(); return e },
		func() error { return c.StopBalloonHinting() },
		func() error { return c.PutBootSource(BootSource{}) },
		func() error { return c.PutCpuConfig(CpuConfig{}) },
		func() error { _, e := c.GetEnclave(); return e },
		func() error { return c.PutEnclave(EnclaveConfig{}) },
		func() error { return c.PutDrive(Drive{DriveID: "d0"}) },
		func() error { return c.PatchDrive(DrivePatch{DriveID: "d0"}) },
		func() error { return c.DeleteDrive("d0", true) },
		func() error { return c.PutDevicePassthrough(DevicePassthrough{ID: "g0", SBDF: "0000:03:00.0"}) },
		func() error { return c.DeleteDevicePassthrough("g0", true) },
		func() error { return c.PutPmem(Pmem{ID: "p0"}) },
		func() error { return c.PatchPmem(PmemPatch{ID: "p0"}) },
		func() error { return c.DeletePmem("p0", true) },
		func() error { return c.PutLogger(Logger{}) },
		func() error { _, e := c.GetMachineConfig(); return e },
		func() error { return c.PutMachineConfig(MachineConfiguration{}) },
		func() error { return c.PatchMachineConfig(MachineConfigPatch{}) },
		func() error { return c.PutMetrics(Metrics{}) },
		func() error { return c.PutMMDS(map[string]any{}) },
		func() error { return c.PatchMMDS(map[string]any{}) },
		func() error { _, e := c.GetMMDS(); return e },
		func() error { return c.PutMMDSConfig(MmdsConfig{}) },
		func() error { return c.PutEntropy(EntropyDevice{}) },
		func() error { return c.PutSerial(SerialConfig{}) },
		func() error { return c.PutHotplugMemory(HotplugMemory{}) },
		func() error { return c.PatchHotplugMemory(HotplugMemoryUpdate{}) },
		func() error { _, e := c.GetHotplugMemory(); return e },
		func() error { return c.PutNetworkInterface(NetworkInterface{IfaceID: "eth0"}) },
		func() error { return c.PatchNetworkInterface(NetworkInterfacePatch{IfaceID: "eth0"}) },
		func() error { return c.DeleteNetworkInterface("eth0", true) },
		func() error { return c.CreateSnapshot(SnapshotCreateParams{}) },
		func() error { return c.LoadSnapshot(SnapshotLoadParams{}) },
		func() error { _, e := c.GetVersion(); return e },
		func() error { return c.SetState("Paused") },
		func() error { _, e := c.GetVmConfig(); return e },
		func() error { return c.PutVsock(Vsock{}) },
		// PUT-only reads via GET /vm/config (no invented GET endpoints):
		func() error { _, e := c.GetBootSource(); return e },
		func() error { _, e := c.GetCpuConfig(); return e },
		func() error { _, e := c.GetEntropy(); return e },
	}
	for i, call := range calls {
		if err := call(); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	want := []string{
		"GET /", "PUT /actions", "GET /balloon", "PUT /balloon", "PATCH /balloon",
		"GET /balloon/statistics", "PATCH /balloon/statistics", "PATCH /balloon/hinting/start",
		"GET /balloon/hinting/status", "PATCH /balloon/hinting/stop", "PUT /boot-source",
		"PUT /cpu-config", "GET /enclave", "PUT /enclave", "PUT /drives/d0", "PATCH /drives/d0",
		"DELETE /drives/d0", "PUT /device-passthrough/g0", "DELETE /device-passthrough/g0",
		"PUT /pmem/p0", "PATCH /pmem/p0", "DELETE /pmem/p0", "PUT /logger",
		"GET /machine-config", "PUT /machine-config", "PATCH /machine-config", "PUT /metrics",
		"PUT /mmds", "PATCH /mmds", "GET /mmds", "PUT /mmds/config", "PUT /entropy", "PUT /serial",
		"PUT /hotplug/memory", "PATCH /hotplug/memory", "GET /hotplug/memory",
		"PUT /network-interfaces/eth0", "PATCH /network-interfaces/eth0", "DELETE /network-interfaces/eth0",
		"PUT /snapshot/create", "PUT /snapshot/load", "GET /version", "PATCH /vm", "GET /vm/config", "PUT /vsock",
	}
	if len(want) != 45 {
		t.Fatalf("swagger ops = %d, want 45", len(want))
	}
	var missing []string
	for _, w := range want {
		if !seen[w] {
			missing = append(missing, w)
		}
	}
	for _, bad := range []string{"GET /boot-source", "GET /cpu-config", "GET /entropy"} {
		if seen[bad] {
			t.Fatalf("invented endpoint used: %s (official PUT-only, read via /vm/config)", bad)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("swagger endpoints not covered: %v", missing)
	}
}
