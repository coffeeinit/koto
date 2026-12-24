package fc

import (
	"encoding/json"
	"strings"
	"testing"
)

// Explicit false/0 config values must reach the Firecracker wire;
// omitempty silently dropped them (PUT could not turn a setting off).
func TestExplicitFalseFieldsOnWire(t *testing.T) {
	cases := []struct {
		name string
		v    any
		keys []string
	}{
		{"machine", MachineConfiguration{VcpuCount: 1, MemSizeMiB: 128}, []string{`"smt":false`, `"track_dirty_pages":false`, `"pcie_hotplug_ports":0`}},
		{"balloon hinting", BalloonHintingStart{AcknowledgeOnStop: false}, []string{`"acknowledge_on_stop":false`}},
		{"pmem", Pmem{ID: "p0", PathOnHost: "/p.img"}, []string{`"root_device":false`, `"read_only":false`}},
		{"snapshot load", SnapshotLoadParams{SnapshotPath: "/s"}, []string{`"resume_vm":false`, `"clock_realtime":false`, `"enable_diff_snapshots":false`, `"track_dirty_pages":false`}},
	}
	for _, tc := range cases {
		b, err := json.Marshal(tc.v)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range tc.keys {
			if !strings.Contains(string(b), k) {
				t.Errorf("%s: wire JSON %s missing %s", tc.name, b, k)
			}
		}
	}
	// Socket (vhost-user) drives must omit path_on_host/is_read_only.
	b, _ := json.Marshal(Drive{DriveID: "d0", Socket: "/run/v.sock"})
	if strings.Contains(string(b), "path_on_host") || strings.Contains(string(b), "is_read_only") {
		t.Errorf("socket drive must omit path_on_host/is_read_only: %s", b)
	}
}
