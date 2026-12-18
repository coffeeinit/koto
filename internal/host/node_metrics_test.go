package host

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
)

func TestParseMeminfoFixture(t *testing.T) {
	m := parseMeminfo("MemTotal:       16384000 kB\nMemFree:         1024000 kB\nMemAvailable:    8192000 kB\nBuffers:          512000 kB\nCached:          4096000 kB\nShmem:             64000 kB\nActive:          6000000 kB\nInactive:        3000000 kB\nDirty:              1000 kB\nWriteback:           500 kB\nSlab:             800000 kB\nSwapTotal:       2097152 kB\nSwapFree:        1048576 kB\nHugePages_Total:       0\n")
	if m.TotalBytes != 16384000*1024 || m.FreeBytes != 1024000*1024 || m.AvailableBytes != 8192000*1024 {
		t.Fatalf("bad totals: %+v", m)
	}
	if m.UsedBytes != m.TotalBytes-m.AvailableBytes || m.UsedPercent != 50 {
		t.Fatalf("used=%d percent=%v, want half", m.UsedBytes, m.UsedPercent)
	}
	if m.BuffersBytes != 512000*1024 || m.CachedBytes != 4096000*1024 || m.CachedPercent != 25 {
		t.Fatalf("buffers/cached wrong: %+v", m)
	}
	if m.SwapUsedBytes != 1048576*1024 || m.SwapUsedPercent != 50 || m.SwapFreePercent != 50 {
		t.Fatalf("swap wrong: %+v", m)
	}
	if m.MeminfoBytes["Slab"] != 800000*1024 {
		t.Fatalf("meminfo map missing slab: %v", m.MeminfoBytes)
	}
	if _, ok := m.MeminfoBytes["HugePages_Total"]; ok {
		t.Fatal("unitless counters must not enter the byte map")
	}
}

func TestParseLoadavgUptimeSysctlFixtures(t *testing.T) {
	l1, l5, l15, running, total, last := parseLoadavg("1.50 0.75 0.25 3/456 7890\n")
	if l1 != 1.5 || l5 != 0.75 || l15 != 0.25 || running != 3 || total != 456 || last != 7890 {
		t.Fatalf("loadavg: %v %v %v %d %d %d", l1, l5, l15, running, total, last)
	}
	up, idle := parseUptime("12345.67 89012.34\n")
	if up != 12345.67 || idle != 89012.34 {
		t.Fatalf("uptime: %v %v", up, idle)
	}
	if parseSysctlInt("1\n") != 1 || parseSysctlInt("0\n") != 0 || parseSysctlInt("") != 0 {
		t.Fatal("sysctl parse wrong")
	}
}

func TestParseProcStatFixture(t *testing.T) {
	agg, per, ctxt, intr, procs, running, blocked, boot := parseProcStat(
		"cpu  1000 100 500 8000 200 10 90 100 300 50\n" +
			"cpu0 600 60 300 4000 100 5 45 50 200 30\n" +
			"cpu1 400 40 200 4000 100 5 45 50 100 20\n" +
			"intr 123456 0 0\nctxt 654321\nbtime 1700000000\nprocesses 4242\nprocs_running 2\nprocs_blocked 1\n")
	// Total excludes guest/guest_nice (already inside user/nice).
	if agg.TotalTicks != 10000 || agg.UserTicks != 1000 || agg.GuestTicks != 300 {
		t.Fatalf("agg ticks: %+v", agg)
	}
	if agg.IdlePercent != 80 || agg.UserPercent != 10 || agg.BusyPercent != 18 {
		t.Fatalf("agg percents: %+v", agg)
	}
	if agg.TotalSeconds != 100 || agg.IdleSeconds != 80 {
		t.Fatalf("agg seconds: %+v", agg)
	}
	if len(per) != 2 || per[0].Name != "cpu0" || per[1].Index != 1 || per[0].Times.TotalTicks != 5160 {
		t.Fatalf("per-cpu: %+v", per)
	}
	if ctxt != 654321 || intr != 123456 || procs != 4242 || running != 2 || blocked != 1 || boot != 1700000000 {
		t.Fatalf("counters: %d %d %d %d %d %d", ctxt, intr, procs, running, blocked, boot)
	}
}

func TestParseNetDevFixture(t *testing.T) {
	ifaces := parseNetDev("Inter-|   Receive                                                |  Transmit\n" +
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n" +
		"    lo: 1000 10 1 2 0 0 0 0 2000 20 3 4 0 0 0 0\n" +
		"kotobr0: 5000 50 0 1 0 0 0 5 6000 60 0 2 0 0 0 0\n" +
		"  kt-abc: 700 7 0 0 0 0 0 0 800 8 0 0 0 0 0 0\n")
	if len(ifaces) != 3 || ifaces[0].Name != "kotobr0" {
		t.Fatalf("ifaces: %+v", ifaces)
	}
	br := ifaces[0]
	if !br.Present || br.RxBytes != 5000 || br.RxPackets != 50 || br.RxDrops != 1 || br.TxBytes != 6000 || br.TxDrops != 2 {
		t.Fatalf("bridge row: %+v", br)
	}
	tot := netTotals(ifaces)
	if tot.RxBytes != 6700 || tot.TxBytes != 8800 || tot.RxErrors != 1 || tot.TxErrors != 3 {
		t.Fatalf("totals: %+v", tot)
	}
}

func TestParsePIDStatFixture(t *testing.T) {
	// comm with spaces and parens; utime=150 stime=50 ticks, rss=250 pages.
	stat := "1234 (firecracker (vm) x) S 1 1234 1234 0 -1 4194560 100 0 0 0 150 50 0 0 20 0 4 0 9999 50000000 250"
	rss, cpu, ok := parsePIDStat(stat, 4096)
	if !ok || rss != 250*4096 || cpu != 2.0 {
		t.Fatalf("rss=%d cpu=%v ok=%v", rss, cpu, ok)
	}
	if _, _, ok := parsePIDStat("garbage", 4096); ok {
		t.Fatal("garbage must not parse")
	}
	if _, _, present := processUsage(0); present {
		t.Fatal("pid 0 must be absent")
	}
	if rss, _, present := processUsage(os.Getpid()); !present || rss <= 0 {
		t.Fatalf("self process usage: rss=%d present=%v", rss, present)
	}
}

func writeVMFixture(t *testing.T, name, stateName string, fcPID int) {
	t.Helper()
	dir := state.StatePath("vms", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rec := fmt.Sprintf(`{"Name":%q,"State":%q,"Image":"alpine","CPUs":2,"MemoryMiB":512,"Network":"default","IP":"10.44.0.2","MAC":"AA:FC:00:00:00:01","PID":%d,"FCPID":%d,"Ports":[{"HostIP":"127.0.0.1","Host":8080,"Guest":80,"Proto":"tcp"}],"Jailer":{"Enabled":true,"UID":1000,"GID":1000,"ChrootBaseDir":"/tmp/jail","NewPidNS":true},"CreatedAt":"2026-01-01T00:00:00Z"}`,
		name, stateName, os.Getpid(), fcPID)
	if err := os.WriteFile(filepath.Join(dir, "vm.json"), []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "console.log"), []byte("boot line\nready line\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "metrics.json"), []byte("{}\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "firecracker.log"), []byte("fc log\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "supervisor.log"), []byte("sup log\n"), 0o600)
}

func TestNodeMetricsRichJSONAndVMs(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	writeVMFixture(t, "web", "exited", os.Getpid())
	writeVMFixture(t, "db", "created", 0)
	// A storage subdir with known content.
	if err := os.WriteFile(state.StatePath("images", "img.bin"), make([]byte, 8192), 0o600); err != nil {
		t.Fatal(err)
	}

	m := CollectNodeMetrics("mynode")
	if m.RequestedNode != "mynode" || m.Hostname == "" || m.Role != "standalone" {
		t.Fatalf("identity: %+v", m)
	}
	if m.Host.CPUs == 0 || m.Host.Memory.TotalBytes == 0 || m.Host.Disk.TotalBytes == 0 {
		t.Fatalf("host sections empty: %+v", m.Host)
	}
	if m.VMs.Total != 2 || m.VMs.Exited != 1 || m.VMs.Created != 1 || m.VMs.AllocatedVCPUs != 4 || m.VMs.AllocatedMemoryMiB != 1024 {
		t.Fatalf("vm aggregate: %+v", m.VMs)
	}
	if m.VMs.JailedCount != 2 || m.Jailer.JailedCount != 2 || m.VMs.PortsTotal != 2 {
		t.Fatalf("jailer/ports totals: %+v %+v", m.VMs, m.Jailer)
	}
	var web *VMNodeMetrics
	for i := range m.VMs.List {
		if m.VMs.List[i].Name == "web" {
			web = &m.VMs.List[i]
		}
	}
	if web == nil || web.GuestIP != "10.44.0.2" || web.FirecrackerPID != os.Getpid() ||
		!web.FirecrackerPresent || web.FirecrackerRSSBytes <= 0 || !web.JailerEnabled ||
		len(web.Ports) != 1 || web.Ports[0].Host != 8080 || web.MetricsBytes != 3 ||
		web.ConsoleLogBytes == 0 || web.LogBytesTotal != web.ConsoleLogBytes+web.FirecrackerLogBytes+web.SupervisorLogBytes {
		t.Fatalf("web vm metrics: %+v", web)
	}
	if m.Network.BridgeName != "kotobr0" || m.Storage.TotalBytes == 0 || len(m.Storage.Breakdown) == 0 {
		t.Fatalf("network/storage: %+v %+v", m.Network, m.Storage)
	}
	foundImages := false
	var breakdownSum int64
	for _, e := range m.Storage.Breakdown {
		breakdownSum += e.Bytes
		if e.Name == "images" && e.Bytes > 0 && e.Files >= 1 {
			foundImages = true
		}
	}
	if !foundImages || breakdownSum != m.Storage.TotalBytes {
		t.Fatalf("breakdown: %+v total=%d sum=%d", m.Storage.Breakdown, m.Storage.TotalBytes, breakdownSum)
	}

	// JSON: numeric everywhere, no subset of sections.
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(b, &root); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"hostname", "host", "vms", "jailer", "network", "storage", "images", "collected_at_unix"} {
		if _, ok := root[k]; !ok {
			t.Fatalf("metrics JSON missing %s", k)
		}
	}
	host := root["host"].(map[string]any)
	mem := host["memory"].(map[string]any)
	for _, k := range []string{"total_bytes", "free_bytes", "available_bytes", "used_bytes", "buffers_bytes", "cached_bytes", "swap_total_bytes", "used_percent", "swap_used_percent"} {
		if _, ok := mem[k].(float64); !ok {
			t.Fatalf("memory.%s is %T, want number", k, mem[k])
		}
	}
	cpu := host["cpu"].(map[string]any)
	for _, k := range []string{"count", "load1", "load5", "load15", "uptime_seconds"} {
		if _, ok := cpu[k].(float64); !ok {
			t.Fatalf("cpu.%s is %T, want number", k, cpu[k])
		}
	}
	disk := host["disk"].(map[string]any)
	for _, k := range []string{"total_bytes", "free_bytes", "used_bytes", "used_percent", "inodes_total", "inodes_free", "inodes_used_percent"} {
		if _, ok := disk[k].(float64); !ok {
			t.Fatalf("disk.%s is %T, want number", k, disk[k])
		}
	}
	netw := host["network"].(map[string]any)
	if _, ok := netw["interfaces"].([]any); !ok {
		t.Fatal("interfaces must be a JSON array")
	}
	totals := netw["totals"].(map[string]any)
	for _, k := range []string{"rx_bytes", "tx_bytes", "rx_packets", "tx_errors", "rx_drops"} {
		if _, ok := totals[k].(float64); !ok {
			t.Fatalf("totals.%s is %T, want number", k, totals[k])
		}
	}

	// Detail keeps legacy fields and embeds the same rich report.
	d := CollectNodeDetail()
	if d.VMsTotal != 2 || d.VMsExited != 2 || d.VMsCreated != 1 || d.Metrics.VMs.Total != 2 || d.StorageBytes != m.Storage.TotalBytes {
		t.Fatalf("detail legacy/expanded: %+v", d)
	}
	db, _ := json.Marshal(d)
	var dm map[string]any
	_ = json.Unmarshal(db, &dm)
	for _, k := range []string{"hostname", "cpus", "memory_bytes", "disk_free_bytes", "storage_bytes", "vms_total", "metrics", "storage_breakdown", "load1", "jailer_present", "ip_forward"} {
		if _, ok := dm[k]; !ok {
			t.Fatalf("detail JSON missing %s", k)
		}
	}
}

func TestNodeLogsPrefixedCapped(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	writeVMFixture(t, "web", "exited", 0)
	writeVMFixture(t, "db", "exited", 0)
	var sb strings.Builder
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&sb, "line-%02d\n", i)
	}
	if err := os.WriteFile(state.StatePath("vms", "web", "console.log"), []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	lines := nodeLogLines(3)
	// db sorts before web; 3 lines per VM max, each prefixed.
	if len(lines) != 5 {
		t.Fatalf("lines=%q", lines)
	}
	if lines[0] != "[db] boot line" || lines[2] != "[web] line-17" || lines[4] != "[web] line-19" {
		t.Fatalf("prefixed tail wrong: %q", lines)
	}
	if got := nodeLogLines(0); len(got) != 0 {
		t.Fatalf("tail 0: %q", got)
	}
	if got := readTailLines(state.StatePath("vms", "web", "console.log"), 5000); len(got) != 20 {
		t.Fatalf("readTailLines: %d lines", len(got))
	}
	if err := NodeCmd([]string{"logs", "--tail", "-1"}); err == nil {
		t.Fatal("negative tail must fail")
	}
	if err := NodeCmd([]string{"logs", "--tail", "2"}); err != nil {
		t.Fatal(err)
	}
	if err := NodeCmd([]string{"metrics", "--json"}); err != nil {
		t.Fatal(err)
	}
	if err := MetricsNodeCmd(nil); err != nil {
		t.Fatal(err)
	}
	if err := MetricsNodeCmd([]string{"somenode", "--json"}); err != nil {
		t.Fatal(err)
	}
	if err := MetricsHostCmd([]string{"--json"}); err != nil {
		t.Fatal(err)
	}
	if err := MetricsNodeCmd([]string{"a", "b"}); err == nil {
		t.Fatal("two node names must fail")
	}
}
