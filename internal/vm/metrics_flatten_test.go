package vm

import (
	"encoding/json"
	"strings"
	"testing"
)

// Realistic Firecracker metrics.json record: every section family,
// per-device dynamic keys, a future unknown field, and a counter
// above float64 integer precision. Nothing may be hidden or rounded.
const mockMetricsRecord = `{"utc_timestamp_ms":1797600000000,"id":"web","properties":{"host":"a"},` +
	`"api_server":{"process_startup_time_us":12345,"sync_response_fails":0},` +
	`"balloon":{"activate_fails":0,"inflate_count":3,"stats_update_fails":0,"deflate_count":1},` +
	`"block":{"activate_fails":0,"read_bytes":409600,"write_bytes":819200,"read_count":100,"write_count":50,"rate_limiter_throttled_events":2},` +
	`"block_rootfs":{"read_bytes":409600,"write_bytes":819200},` +
	`"deprecated_api":{"deprecated_http_api_calls":0},` +
	`"entropy":{"activate_fails":0,"entropy_bytes":64,"rate_limiter_throttled_events":0},` +
	`"get_api_requests":{"instance_info_count":7,"machine_cfg_count":2,"mmds_count":0,"balloon_stats_count":1,"full_cfg_count":1},` +
	`"i8042":{"error_count":0,"reset_count":1},` +
	`"latencies_us":{"full_create_snapshot":0,"diff_create_snapshot":0,"load_snapshot":0,"pause_vm":10,"resume_vm":12,"vsock_conn_time":30},` +
	`"logger":{"missed_log_count":0,"metrics_fails":0,"rate_limiter_dropped_bytes":0},` +
	`"mmds":{"rx_accepted":0,"rx_accepted_err":0,"rx_bad_eth":0,"rx_count":0,"tx_bytes":0,"tx_count":0,"tx_errors":0},` +
	`"net":{"activate_fails":0,"rx_bytes":1000000,"rx_count":900,"rx_fails":0,"rx_packets_count":900,"tx_bytes":2000000,"tx_count":800,"tx_fails":0,"tx_packets_count":800},` +
	`"net_eth0":{"rx_bytes":1000000,"tx_bytes":2000000},` +
	`"patch_api_requests":{"balloon_count":1,"drive_count":0,"machine_cfg_count":1,"mmds_count":0,"network_count":0,"vm_count":2},` +
	`"put_api_requests":{"actions_count":3,"balloon_count":1,"boot_source_count":1,"cpu_cfg_count":0,"drive_count":2,"logger_count":1,"machine_cfg_count":1,"metrics_count":1,"mmds_count":0,"network_count":1,"snapshot_create_count":0,"snapshot_load_count":0,"vsock_count":1},` +
	`"rtc":{"error_count":0},` +
	`"seccomp":{"num_faults":0},` +
	`"signals":{"sigbus":0,"sigsegv":0,"sigxfsz":0},` +
	`"uart":{"error_count":0,"missed_write_count":0,"rate_limiter_dropped_bytes":0,"tx_bytes":54321},` +
	`"vcpu":{"exit_io_in":111,"exit_io_out":222,"exit_mmio_read":333,"exit_mmio_write":444,"failures":0,"filter_cpuid":0},` +
	`"vhost_user_block":{"activate_fails":0,"read_bytes":0,"write_bytes":0},` +
	`"vmm":{"device_events":5,"panic_count":0},` +
	`"vsock":{"activate_fails":0,"cfg_fails":0,"conn_reset_count":0,"conn_timeout_count":0,"rx_bytes":777,"rx_count":9,"tx_bytes":888,"tx_count":9},` +
	`"future_section":{"brand_new_counter":9007199254740993}}`

func TestMetricsFlattenAllFields(t *testing.T) {
	rec, err := ParseMetricsRecord(mockMetricsRecord)
	if err != nil {
		t.Fatal(err)
	}
	flat := FlattenMetrics(rec)
	for _, k := range []string{
		"utc_timestamp_ms", "api_server.process_startup_time_us",
		"balloon.inflate_count", "block.read_bytes", "block_rootfs.write_bytes",
		"net.rx_bytes", "net_eth0.tx_bytes", "vsock.rx_bytes",
		"vcpu.exit_mmio_read", "uart.tx_bytes", "entropy.entropy_bytes",
		"get_api_requests.instance_info_count", "put_api_requests.vsock_count",
		"latencies_us.vsock_conn_time", "future_section.brand_new_counter",
	} {
		if _, ok := flat[k]; !ok {
			t.Errorf("missing flattened field %s", k)
		}
	}
	if got := flat["future_section.brand_new_counter"].(json.Number).String(); got != "9007199254740993" {
		t.Errorf("big counter rounded: %s", got)
	}
	human, err := FormatMetricsHuman("web", mockMetricsRecord)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[api_server]", "[block_rootfs]", "[net_eth0]", "[vsock]", "[vcpu]", "read_bytes", "9007199254740993", "fields)"} {
		if !strings.Contains(human, want) {
			t.Errorf("human output missing %q", want)
		}
	}
	// Every flattened field appears in human output (no subset hiding).
	for k := range flat {
		_, field, _ := strings.Cut(k, ".")
		if field == "" {
			field = k
		}
		if !strings.Contains(human, field) {
			t.Errorf("human output hides field %s", k)
		}
	}
	js, err := MetricsJSON(mockMetricsRecord)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(js, `"read_bytes": "`) || !strings.Contains(js, `"read_bytes": 409600`) {
		t.Errorf("json numbers must stay numeric:\n%s", js)
	}
	var round map[string]any
	dec := json.NewDecoder(strings.NewReader(js))
	dec.UseNumber()
	if err := dec.Decode(&round); err != nil {
		t.Fatal(err)
	}
	if len(FlattenMetrics(round)) != len(flat) {
		t.Errorf("json round-trip field count %d != %d", len(FlattenMetrics(round)), len(flat))
	}
}
