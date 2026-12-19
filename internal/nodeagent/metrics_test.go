package nodeagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeProcFixture(t *testing.T, stat string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"loadavg":   "1.50 0.75 0.25 3/412 999\n",
		"stat":      stat,
		"meminfo":   "MemTotal:       16384000 kB\nMemFree:         1024000 kB\nMemAvailable:    8192000 kB\n",
		"diskstats": "   8       0 sda 100 0 2000 0 50 0 1000 0 0 0 0\n   8       1 sda1 999 0 9999 0 999 0 9999 0 0 0 0\n 259       0 nvme0n1 10 0 200 0 5 0 100 0 0 0 0\n 259       1 nvme0n1p1 777 0 7777 0 777 0 7777 0 0 0 0\n   7       0 loop0 5 0 50 0 5 0 50 0 0 0 0\n",
		"uptime":    "12345.67 40000.00\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	netDev := "Inter-|   Receive                                                |  Transmit\n" +
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n" +
		"    lo: 1000 10 0 0 0 0 0 0 1000 10 0 0 0 0 0 0\n" +
		"  eth0: 5000 50 0 0 0 0 0 0 3000 30 0 0 0 0 0 0\n" +
		"  tap0: 2000 20 0 0 0 0 0 0 4000 40 0 0 0 0 0 0\n"
	if err := os.WriteFile(filepath.Join(root, "net", "dev"), []byte(netDev), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestCollectNodeMetricsFromProc(t *testing.T) {
	// user=100 nice=0 system=100 idle=700 iowait=100: busy 200/1000.
	old := procRoot
	procRoot = writeProcFixture(t, "cpu  100 0 100 700 100 0 0 0 50 0\ncpu0 50 0 50 350 50 0 0 0 25 0\n")
	defer func() { procRoot = old }()
	cpuMu.Lock()
	cpuPrev = nil
	cpuMu.Unlock()

	m := CollectNodeMetrics()
	if m.Load1 != 1.5 || m.Load5 != 0.75 || m.Load15 != 0.25 || m.ProcsRunning != 3 || m.ProcsTotal != 412 {
		t.Fatalf("load %+v", m)
	}
	if m.CPUPercent != 20 {
		t.Fatalf("cpu percent %v want 20", m.CPUPercent)
	}
	if m.MemTotalBytes != 16384000*1024 || m.MemAvailBytes != 8192000*1024 || m.MemUsedBytes != (16384000-8192000)*1024 {
		t.Fatalf("mem %+v", m)
	}
	if m.MemUsedPercent != 50 {
		t.Fatalf("mem percent %v want 50", m.MemUsedPercent)
	}
	// sda + nvme0n1 only; partitions and loop stay out.
	if m.DiskReadOps != 110 || m.DiskWriteOps != 55 || m.DiskReadBytes != 2200*512 || m.DiskWriteBytes != 1100*512 {
		t.Fatalf("disk %+v", m)
	}
	// eth0 + tap0 only; loopback stays out.
	if m.NetRxBytes != 7000 || m.NetTxBytes != 7000 || m.NetRxPackets != 70 || m.NetTxPackets != 70 {
		t.Fatalf("net %+v", m)
	}
	if m.UptimeSeconds != 12345.67 {
		t.Fatalf("uptime %v", m.UptimeSeconds)
	}

	// Second sample: total +1000 ticks, idle+iowait +500: busy 50%.
	if err := os.WriteFile(filepath.Join(procRoot, "stat"), []byte("cpu  350 0 350 1200 100 0 0 0 50 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if m2 := CollectNodeMetrics(); m2.CPUPercent != 50 {
		t.Fatalf("cpu delta percent %v want 50", m2.CPUPercent)
	}
}

func TestCollectNodeMetricsDegrades(t *testing.T) {
	old := procRoot
	procRoot = t.TempDir() // empty: no /proc sources at all
	defer func() { procRoot = old }()
	m := CollectNodeMetrics()
	if m.Load1 != 0 || m.MemTotalBytes != 0 || m.NetRxBytes != 0 || m.DiskReadBytes != 0 {
		t.Fatalf("empty proc must yield zeros, got %+v", m)
	}
}

func writeVMRecord(t *testing.T, home, name string) {
	t.Helper()
	dir := filepath.Join(home, "vms", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	rec := map[string]any{
		"Name": name, "State": "created", "Image": "alpine:latest",
		"CPUs": 2, "MemoryMiB": 1024, "Network": "none", "IP": "10.0.0.5",
		"CreatedAt": "2026-12-19T00:00:00Z",
	}
	b, _ := json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(dir, "vm.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "supervisor.log"), []byte("sup line 1\nsup line 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestVMMetricsAndNodeLogLines(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	writeVMRecord(t, home, "app-01")
	if err := os.WriteFile(filepath.Join(home, "events.log"), []byte("event one\nevent two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	agentLog := filepath.Join(home, "agent.log")
	if err := os.WriteFile(agentLog, []byte("agent booted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KOTO_AGENT_LOG", agentLog)

	rows := CollectVMMetrics()
	if len(rows) != 1 || rows[0].Name != "app-01" || rows[0].VCPUs != 2 || rows[0].MemoryMiB != 1024 || rows[0].State != "created" {
		t.Fatalf("vm metrics %+v", rows)
	}
	lines := NodeLogLines(200)
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"[agent] agent booted", "[events] event two", "[vm:app-01 supervisor] sup line 2"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("log lines %q lack %q", joined, want)
		}
	}
	if got := NodeLogLines(2); len(got) != 2 {
		t.Fatalf("tail cap: %v", got)
	}
	if got := NodeLogLines(100000); len(got) > LogTailMaxLines {
		t.Fatalf("hard cap: %d lines", len(got))
	}
}

// TestHeartbeatCarriesMetricsAndLogs drives a mock Central and
// checks the additive heartbeat fields plus a data-carrying ack.
func TestHeartbeatCarriesMetricsAndLogs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	writeVMRecord(t, home, "app-01")
	if err := os.WriteFile(filepath.Join(home, "events.log"), []byte("event one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var heartbeat, result map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("/api/koto/v1/nodes/node-1/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&heartbeat)
		json.NewEncoder(w).Encode(map[string]any{"sync": map[string]any{"heartbeat_interval_seconds": 10}})
	})
	mux.HandleFunc("/api/koto/v1/agent/commands", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"commands": []map[string]any{{
			"id": "cmd-9", "action": "node.logs", "target_id": "node-1",
			"payload": map[string]any{"tail": 50},
		}}})
	})
	mux.HandleFunc("/api/koto/v1/agent/commands/cmd-9/result", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&result)
		json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	a := &Agent{
		Cfg:    Config{CentralURL: srv.URL, NodeID: "node-1", NodeToken: "node-secret", Region: "mumbai"},
		Client: &Client{Base: srv.URL, Token: "node-secret"},
		Exec: func(cmd Command) Result {
			if cmd.Action != "node.logs" {
				t.Fatalf("cmd %+v", cmd)
			}
			lines := NodeLogLines(50)
			return Result{OK: true, Detail: "logs", Logs: strings.Join(lines, "\n"),
				Data: map[string]any{"line_count": len(lines)}}
		},
	}
	if err := a.heartbeat(context.Background()); err != nil {
		t.Fatal(err)
	}
	metrics, ok := heartbeat["metrics"].(map[string]any)
	if !ok {
		t.Fatalf("heartbeat lacks metrics: %v", heartbeat)
	}
	for _, key := range []string{"load1", "load5", "load15", "cpu_percent", "mem_used_bytes", "mem_total_bytes",
		"disk_read_bytes", "disk_write_bytes", "net_rx_bytes", "net_tx_bytes"} {
		if _, ok := metrics[key]; !ok {
			t.Fatalf("metrics lack %s: %v", key, metrics)
		}
	}
	vmMetrics, ok := heartbeat["vm_metrics"].([]any)
	if !ok || len(vmMetrics) != 1 {
		t.Fatalf("vm_metrics %v", heartbeat["vm_metrics"])
	}
	if row := vmMetrics[0].(map[string]any); row["name"] != "app-01" || row["vcpus"] != float64(2) {
		t.Fatalf("vm metric row %v", row)
	}
	logLines, ok := heartbeat["log_lines"].([]any)
	if !ok || len(logLines) == 0 {
		t.Fatalf("log_lines %v", heartbeat["log_lines"])
	}
	// Backward compatibility: the old fields stay put.
	if heartbeat["arch"] == "" || heartbeat["capacity"] == nil || heartbeat["region"] != "mumbai" {
		t.Fatalf("heartbeat base fields %v", heartbeat)
	}

	n, err := a.PollOnce(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("poll n=%d err=%v", n, err)
	}
	if result["ok"] != true {
		t.Fatalf("result %v", result)
	}
	data, ok := result["data"].(map[string]any)
	if !ok || data["line_count"] == nil {
		t.Fatalf("result data %v", result)
	}
	if logs, _ := result["logs"].(string); !strings.Contains(logs, "[events] event one") {
		t.Fatalf("result logs %q", logs)
	}
}
