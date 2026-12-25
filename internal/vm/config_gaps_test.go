package vm

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/util"
)

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	fnErr := fn()
	w.Close()
	os.Stdout = old
	data, _ := io.ReadAll(r)
	return string(data), fnErr
}

func showJSON(t *testing.T, fn func() error) map[string]any {
	t.Helper()
	out, err := captureStdout(t, fn)
	if err != nil {
		t.Fatalf("show: %v (out=%s)", err, out)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("show output not a JSON object: %v\n%s", err, out)
	}
	return m
}

func TestLoggerAllFieldsPersistAndShow(t *testing.T) {
	rollbackFixture(t)
	if err := LoggerCmd([]string{"set", "web", "--level", "Debug", "--log-path", "/tmp/fc.log",
		"--show-level", "--show-log-origin=false", "--module", "vmm"}); err != nil {
		t.Fatal(err)
	}
	v := readRecord(t, "web")
	if v.Logger == nil || v.Logger.Level != "Debug" || v.Logger.LogPath != "/tmp/fc.log" ||
		!v.Logger.ShowLevel || v.Logger.ShowLogOrigin || v.Logger.Module != "vmm" {
		t.Fatalf("logger not persisted: %+v", v.Logger)
	}
	// Partial set merges; unset bools stick.
	if err := LoggerCmd([]string{"set", "web", "--show-level=false"}); err != nil {
		t.Fatal(err)
	}
	m := showJSON(t, func() error { return LoggerCmd([]string{"show", "web"}) })
	if m["log_path"] != "/tmp/fc.log" || m["level"] != "Debug" || m["show_level"] != false ||
		m["show_log_origin"] != false || m["module"] != "vmm" {
		t.Fatalf("logger show = %v", m)
	}
}

func TestMetricsEmitIDPropertiesPersistAndShow(t *testing.T) {
	rollbackFixture(t)
	if err := MetricsCmd([]string{"set", "web", "--emit-id", "--property", "host=a", "--property", "dc=eu"}, false); err != nil {
		t.Fatal(err)
	}
	if err := MetricsCmd([]string{"set", "web", "--property", "host=b", "--emit-id=false"}, false); err != nil {
		t.Fatal(err)
	}
	v := readRecord(t, "web")
	if v.Metrics == nil || v.Metrics.EmitID || v.Metrics.Properties["host"] != "b" || v.Metrics.Properties["dc"] != "eu" {
		t.Fatalf("metrics not persisted: %+v", v.Metrics)
	}
	m := showJSON(t, func() error { return MetricsCmd([]string{"show", "web"}, false) })
	props, _ := m["properties"].(map[string]any)
	if m["emit_id"] != false || props["host"] != "b" || m["metrics_path"] != MetricsPath("web") {
		t.Fatalf("metrics show = %v", m)
	}
	if err := MetricsCmd([]string{"set", "web", "--clear-properties"}, false); err != nil {
		t.Fatal(err)
	}
	if readRecord(t, "web").Metrics.Properties != nil {
		t.Fatal("clear-properties did not clear")
	}
}

func TestStoppedShowsSwaggerShape(t *testing.T) {
	v := rollbackFixture(t)
	v.Kernel, v.BootArgs, v.Initrd = "/tmp/vmlinux", "quiet", "/tmp/initrd"
	v.Balloon = &BalloonConfig{TargetMiB: 64, DeflateOnOOM: true, StatsPollingIntervalS: 5, FreePageReporting: true}
	v.Enclave = &EnclaveConfig{Enabled: true, Config: map[string]any{"cpu_ids": []any{float64(0)}, "debug_mode": true, "hotplug_mode": true}}
	v.CustomCPUConfig = &fc.CpuConfig{KvmCapabilities: []string{"cap"}}
	v.VsockID, v.VsockCID, v.VsockDmbMiB = "vsock9", 42, 8
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	bs := showJSON(t, func() error { return BootSourceCmd([]string{"show", "web"}) })
	if bs["kernel_image_path"] != "/tmp/vmlinux" || bs["boot_args"] != "quiet" || bs["initrd_path"] != "/tmp/initrd" {
		t.Fatalf("boot-source show = %v", bs)
	}
	cpu := showJSON(t, func() error { return CPUConfigCmd([]string{"show", "web"}) })
	for _, k := range []string{"kvm_capabilities", "cpuid_modifiers", "msr_modifiers", "reg_modifiers", "vcpu_features"} {
		if _, ok := cpu[k]; !ok {
			t.Fatalf("cpu-config show missing %s: %v", k, cpu)
		}
	}
	enc := showJSON(t, func() error { return EnclaveCmd([]string{"show", "web"}) })
	if enc["debug_mode"] != true || enc["hotplug_mode"] != true || enc["direct_mode"] != false {
		t.Fatalf("enclave show = %v", enc)
	}
	if _, ok := enc["numa_nodes"]; !ok {
		t.Fatalf("enclave show missing numa_nodes: %v", enc)
	}
	bal := showJSON(t, func() error { return BalloonCmd([]string{"show", "web"}) })
	if bal["amount_mib"] != float64(64) || bal["stats_polling_interval_s"] != float64(5) ||
		bal["free_page_reporting"] != true || bal["free_page_hinting"] != false {
		t.Fatalf("balloon show = %v", bal)
	}
	vs := showJSON(t, func() error { return VsockCmd([]string{"show", "web"}, Cmds{}) })
	if vs["vsock_id"] != "vsock9" || vs["guest_cid"] != float64(42) || vs["dmb_size_mib"] != float64(8) || vs["uds_path"] == "" {
		t.Fatalf("vsock show = %v", vs)
	}
	ser := showJSON(t, func() error { return SerialCmd([]string{"show", "web"}) })
	if ser["serial_out_path"] != ConsolePath("web") {
		t.Fatalf("serial show = %v", ser)
	}
	if _, ok := ser["rate_limiter"]; !ok {
		t.Fatalf("serial show missing rate_limiter: %v", ser)
	}
}

func TestVsockIDPersist(t *testing.T) {
	rollbackFixture(t)
	if err := VsockCmd([]string{"set", "web", "--vsock-id", "vsock7", "--cid", "9"}, Cmds{}); err != nil {
		t.Fatal(err)
	}
	v := readRecord(t, "web")
	if v.VsockID != "vsock7" || v.VsockCID != 9 {
		t.Fatalf("vsock not persisted: %+v", v)
	}
}

func TestBalloonStatsIntervalAndSetMergeStopped(t *testing.T) {
	rollbackFixture(t) // balloon target 128 deflate true
	if err := BalloonCmd([]string{"statistics", "web", "--interval", "7"}); err != nil {
		t.Fatal(err)
	}
	v := readRecord(t, "web")
	if v.Balloon.StatsPollingIntervalS != 7 || v.Balloon.TargetMiB != 128 {
		t.Fatalf("stats interval not persisted: %+v", v.Balloon)
	}
	if err := BalloonCmd([]string{"set", "web", "--free-page-reporting"}); err != nil {
		t.Fatal(err)
	}
	v = readRecord(t, "web")
	if v.Balloon.TargetMiB != 128 || v.Balloon.StatsPollingIntervalS != 7 || !v.Balloon.FreePageReporting {
		t.Fatalf("balloon set did not merge: %+v", v.Balloon)
	}
	if err := BalloonCmd([]string{"set", "web", "--deflate-on-oom=false"}); err != nil {
		t.Fatal(err)
	}
	if readRecord(t, "web").Balloon.DeflateOnOOM {
		t.Fatal("deflate-on-oom=false not persisted")
	}
}

func TestDriveSocketAndUpdatePersist(t *testing.T) {
	rollbackFixture(t)
	if err := DriveCmd([]string{"attach", "web", "--id", "vu0", "--socket", "/run/vu.sock", "--mount", "/data"}); err != nil {
		t.Fatal(err)
	}
	v := readRecord(t, "web")
	found := false
	for _, m := range v.Mounts {
		if m.DriveID == "vu0" {
			found = m.Socket == "/run/vu.sock" && m.PathOnHost == ""
		}
	}
	if !found {
		t.Fatalf("socket drive not persisted: %+v", v.Mounts)
	}
	if err := DriveCmd([]string{"attach", "web", "--id", "bad", "--path", "/tmp/x", "--socket", "/run/y"}); err == nil {
		t.Fatal("path+socket accepted")
	}
	if err := DriveCmd([]string{"update", "web", "vu0", "--path", "/tmp/new.img"}); err != nil {
		t.Fatal(err)
	}
	v = readRecord(t, "web")
	for _, m := range v.Mounts {
		if m.DriveID == "vu0" && (m.PathOnHost != "/tmp/new.img" || m.Socket != "") {
			t.Fatalf("drive update not persisted: %+v", m)
		}
	}
	if err := DriveCmd([]string{"update", "web", "vu0", "--socket", "/run/vu2.sock"}); err != nil {
		t.Fatal(err)
	}
	for _, m := range readRecord(t, "web").Mounts {
		if m.DriveID == "vu0" && m.Socket != "/run/vu2.sock" {
			t.Fatalf("drive socket update not persisted: %+v", m)
		}
	}
}

func TestNetEth0AndExtraLimiters(t *testing.T) {
	rollbackFixture(t) // balloon: dmb needs enclave, enclave+balloon invalid; dmb split below
	if err := NetworkInterfaceCmd([]string{"set", "web", "eth0", "--mtu", "9000"}); err != nil {
		t.Fatal(err)
	}
	if err := NetworkInterfaceCmd([]string{"set", "web", "eth0", "--dmb-size-mib", "4"}); err == nil {
		t.Fatal("eth0 dmb without enclave accepted")
	}
	if err := NetworkInterfaceCmd([]string{"add", "web", "--id", "eth1", "--host-dev", "tap1",
		"--mtu", "1400", "--rx-bw", "1M", "--tx-bw", "2M"}); err != nil {
		t.Fatal(err)
	}
	if err := NetworkInterfaceCmd([]string{"rate-limit", "set", "web", "eth1", "--rx-bw", "3M"}); err != nil {
		t.Fatal(err)
	}
	v := readRecord(t, "web")
	if v.Eth0MTU != 9000 || v.Eth0DmbSizeMiB != 0 {
		t.Fatalf("eth0 mtu not persisted / rejected dmb leaked: %d %d", v.Eth0MTU, v.Eth0DmbSizeMiB)
	}
	if len(v.ExtraInterfaces) != 1 {
		t.Fatalf("extra interfaces = %+v", v.ExtraInterfaces)
	}
	e := v.ExtraInterfaces[0]
	if e.RxRateLimiter == nil || e.RxRateLimiter.Bandwidth.Size != 3<<20 ||
		e.TxRateLimiter == nil || e.TxRateLimiter.Bandwidth.Size != 2<<20 {
		t.Fatalf("extra limiters not persisted: rx=%+v tx=%+v", e.RxRateLimiter, e.TxRateLimiter)
	}
	out, err := captureStdout(t, func() error { return NetworkInterfaceCmd([]string{"ls", "web"}) })
	if err != nil || !strings.Contains(out, "mtu=9000") ||
		!strings.Contains(out, "rx_rate_limiter=") || !strings.Contains(out, "mtu=1400") {
		t.Fatalf("net ls not full: err=%v out=%s", err, out)
	}
	// Confidential-enclave VM (no balloon): eth0 dmb persists + lists.
	enc := &KotoVM{Name: "enc", Image: "alpine:3.20", State: "created", CPUs: 2, MemoryMiB: 512,
		Network: "default", Restart: "no", Enclave: &EnclaveConfig{Enabled: true}}
	if err := Save(enc); err != nil {
		t.Fatal(err)
	}
	if err := NetworkInterfaceCmd([]string{"set", "enc", "eth0", "--mtu", "9000", "--dmb-size-mib", "4"}); err != nil {
		t.Fatal(err)
	}
	if got := readRecord(t, "enc"); got.Eth0MTU != 9000 || got.Eth0DmbSizeMiB != 4 {
		t.Fatalf("enclave eth0 mtu/dmb not persisted: %d %d", got.Eth0MTU, got.Eth0DmbSizeMiB)
	}
	out, err = captureStdout(t, func() error { return NetworkInterfaceCmd([]string{"ls", "enc"}) })
	if err != nil || !strings.Contains(out, "dmb_size_mib=4") {
		t.Fatalf("enclave net ls missing dmb: err=%v out=%s", err, out)
	}
}

func TestPmemPassthroughDupAndSBDF(t *testing.T) {
	rollbackFixture(t)
	if err := PmemCmd([]string{"add", "web", "--id", "pm0", "--path", "/tmp/pm.img", "--read-only"}); err != nil {
		t.Fatal(err)
	}
	if err := PmemCmd([]string{"add", "web", "--id", "pm0", "--path", "/tmp/other.img"}); err == nil {
		t.Fatal("duplicate pmem id accepted")
	}
	// Passthrough is incompatible with pmem and balloon (web has
	// both): separate VM. id+sbdf only; removed flags clear-error.
	pt := &KotoVM{Name: "pt", Image: "alpine:3.20", State: "created", CPUs: 2, MemoryMiB: 512,
		Network: "default", Restart: "no"}
	if err := Save(pt); err != nil {
		t.Fatal(err)
	}
	if err := DevicePassthroughCmd([]string{"add", "pt", "--id", "gpu0"}); err == nil {
		t.Fatal("passthrough without sbdf accepted")
	}
	for _, flag := range []string{"--type", "--host-device", "--iommu-group", "--msi-vectors", "--bar-size-mib"} {
		err := DevicePassthroughCmd([]string{"add", "pt", "--id", "gpu0", "--sbdf", "0000:01:00.0", flag, "4"})
		if err == nil || !strings.Contains(err.Error(), "id+sbdf only") || !strings.Contains(err.Error(), flag) {
			t.Fatalf("passthrough %s err = %v, want id+sbdf clear error", flag, err)
		}
	}
	if err := DevicePassthroughCmd([]string{"add", "web", "--id", "gpu0", "--sbdf", "0000:01:00.0"}); err == nil {
		t.Fatal("passthrough+pmem/balloon combo accepted")
	}
	if err := DevicePassthroughCmd([]string{"add", "pt", "--id", "gpu0", "--sbdf", "0000:01:00.0"}); err != nil {
		t.Fatal(err)
	}
	if err := DevicePassthroughCmd([]string{"add", "pt", "--id", "gpu0", "--sbdf", "0000:02:00.0"}); err == nil {
		t.Fatal("duplicate passthrough id accepted")
	}
	out, err := captureStdout(t, func() error { return PmemCmd([]string{"ls", "web"}) })
	if err != nil || !strings.Contains(out, "rate_limiter=") || !strings.Contains(out, "root_device=") {
		t.Fatalf("pmem ls not full: %v %s", err, out)
	}
	out, err = captureStdout(t, func() error { return DevicePassthroughCmd([]string{"ls", "pt"}) })
	if err != nil || !strings.Contains(out, "gpu0\tsbdf=0000:01:00.0") || strings.Contains(out, "msi_vectors") {
		t.Fatalf("passthrough ls not id+sbdf only: %v %s", err, out)
	}
}

func TestMachineSetUnsetAndRejectFile(t *testing.T) {
	v := rollbackFixture(t)
	v.SMT, v.TrackDirtyPages = true, true
	v.MemBackendType, v.MemBackendPath = "SharedMemfd", "/tmp/memfd"
	v.CPUs = 2
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	if err := MachineConfigCmd([]string{"set", "web", "--smt=false", "--track-dirty-pages=false", "--mem-backend="}); err != nil {
		t.Fatal(err)
	}
	got := readRecord(t, "web")
	if got.SMT || got.TrackDirtyPages || got.MemBackendType != "" || got.MemBackendPath != "" {
		t.Fatalf("machine unset not persisted: %+v", got)
	}
	if err := MachineConfigCmd([]string{"set", "web", "--mem-backend", "File:/tmp/mem"}); err == nil {
		t.Fatal("mem-backend File accepted in machine-config set")
	}
	if err := MachineConfigCmd([]string{"set", "web", "--mem-backend", "SharedMemfd:/tmp/memfd"}); err != nil {
		t.Fatal(err)
	}
	if readRecord(t, "web").MemBackendType != "SharedMemfd" {
		t.Fatal("SharedMemfd not persisted")
	}
}

func TestMMDSUnsetBools(t *testing.T) {
	rollbackFixture(t)
	if err := MMDSCmd([]string{"config", "set", "web", "--imds-compat", "--disable-host-get"}); err != nil {
		t.Fatal(err)
	}
	if err := MMDSCmd([]string{"config", "set", "web", "--imds-compat=false", "--disable-host-get=false"}); err != nil {
		t.Fatal(err)
	}
	v := readRecord(t, "web")
	if v.MMDS == nil || v.MMDS.ImdsCompat || v.MMDS.DisableHostGet {
		t.Fatalf("mmds bools not unset: %+v", v.MMDS)
	}
}

func TestHotplugRequestedPersist(t *testing.T) {
	rollbackFixture(t)
	if err := HotplugCmd([]string{"set", "web", "--total-size", "1024", "--slot-size", "128"}); err != nil {
		t.Fatal(err)
	}
	if err := HotplugCmd([]string{"resize", "web", "--requested-size", "512"}); err != nil {
		t.Fatal(err)
	}
	v := readRecord(t, "web")
	if v.MemoryHotplug.RequestedSizeMiB != 512 || v.MemoryHotplug.TotalSizeMiB != 1024 {
		t.Fatalf("hotplug requested not persisted: %+v", v.MemoryHotplug)
	}
	m := showJSON(t, func() error { return HotplugCmd([]string{"show", "web"}) })
	if m["requested_size_mib"] != float64(512) || m["total_size_mib"] != float64(1024) {
		t.Fatalf("hotplug show = %v", m)
	}
}

func TestEntropyBurstRefillAndSerialRejectOps(t *testing.T) {
	rollbackFixture(t)
	if err := EntropyCmd([]string{"set", "web", "--bw-bytes", "1M", "--bw-burst", "512k", "--bw-refill", "500",
		"--ops-per-sec", "100", "--ops-burst", "10", "--ops-refill", "250"}); err != nil {
		t.Fatal(err)
	}
	v := readRecord(t, "web")
	rl := v.Entropy.RateLimiter
	if rl == nil || rl.Bandwidth.Size != 1<<20 || rl.Bandwidth.OneTimeBurst != 512<<10 || rl.Bandwidth.RefillTime != 500 ||
		rl.Ops.Size != 100 || rl.Ops.OneTimeBurst != 10 || rl.Ops.RefillTime != 250 {
		t.Fatalf("entropy limiter = %+v", rl)
	}
	// Lone refill updates the stored bucket.
	if err := EntropyCmd([]string{"set", "web", "--bw-refill", "100"}); err != nil {
		t.Fatal(err)
	}
	if readRecord(t, "web").Entropy.RateLimiter.Bandwidth.RefillTime != 100 {
		t.Fatal("entropy refill-only update dropped")
	}
	if err := SerialCmd([]string{"set", "web", "--ops-size", "10"}); err == nil {
		t.Fatal("serial ops flag accepted")
	}
	if err := SerialCmd([]string{"set", "web", "--bw-bytes", "64k", "--bw-burst", "1k", "--bw-refill", "200"}); err != nil {
		t.Fatal(err)
	}
	m := showJSON(t, func() error { return SerialCmd([]string{"show", "web"}) })
	bucket, _ := m["rate_limiter"].(map[string]any)
	if bucket["size"] != float64(64<<10) || bucket["one_time_burst"] != float64(1<<10) || bucket["refill_time"] != float64(200) {
		t.Fatalf("serial show = %v", m)
	}
}

// Live balloon: statistics --interval PATCHes, set PATCHes
// amount+interval (PUT /balloon fails after startup);
// pre-boot fields are a plain error live.
func TestBalloonLiveStatsPatchAndSetPutAll(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	v := rollbackFixture(t)
	type req struct {
		method, path string
		body         map[string]any
	}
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
			seen = append(seen, req{r.Method, r.URL.Path, body})
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"target_mib":128}`))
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
	if !util.PidMatches(v.PID, "supervisor", "web") {
		t.Skip("fake supervisor cmdline does not match")
	}
	if _, err := captureStdout(t, func() error {
		return BalloonCmd([]string{"statistics", "web", "--interval", "9"})
	}); err != nil {
		t.Fatal(err)
	}
	if err := BalloonCmd([]string{"set", "web", "--target", "256", "--stats-polling", "9"}); err != nil {
		t.Fatal(err)
	}
	if err := BalloonCmd([]string{"set", "web", "--free-page-hinting"}); err == nil {
		t.Fatal("live free-page-hinting set accepted; PUT /balloon is pre-boot only")
	}
	var patched, amountPatched, put bool
	for _, r := range seen {
		if r.method == "PATCH" && r.path == "/balloon/statistics" && r.body["stats_polling_interval_s"] == float64(9) {
			patched = true
		}
		if r.method == "PATCH" && r.path == "/balloon" && r.body["amount_mib"] == float64(256) {
			amountPatched = true
		}
		if r.method == "PUT" && r.path == "/balloon" {
			put = true
		}
	}
	if !patched || !amountPatched || put {
		t.Fatalf("live balloon requests = %+v (statsPatch=%v amountPatch=%v put=%v)", seen, patched, amountPatched, put)
	}
	if readRecord(t, "web").Balloon.StatsPollingIntervalS != 9 {
		t.Fatal("stats interval not persisted live")
	}
}
