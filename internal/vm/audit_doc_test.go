package vm

import (
	"os"
	"strings"
	"testing"
)

// Audit matrix must cover every official swagger path.
func TestFirecrackerAuditDocCoversSwaggerPaths(t *testing.T) {
	b, err := os.ReadFile("../../docs/FIRECRACKER-AUDIT.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	for _, path := range []string{
		"`/`", "`/version`", "`/actions`", "`/vm`", "`/vm/config`",
		"`/machine-config`", "`/boot-source`", "`/cpu-config`",
		"`/drives/{drive_id}`", "`/network-interfaces/{iface_id}`",
		"`/vsock`", "`/balloon`", "`/balloon/statistics`",
		"`/balloon/hinting/{start,status,stop}`", "`/hotplug/memory`",
		"`/entropy`", "`/serial`", "`/logger`", "`/metrics`",
		"`/mmds/config`", "`/mmds`", "`/pmem/{id}`",
		"`/device-passthrough/{id}`", "`/enclave`",
		"`/snapshot/create`", "`/snapshot/load`",
		"IMAGE ID", "snapshot ls", "koto ps",
	} {
		if !strings.Contains(doc, path) {
			t.Fatalf("audit doc missing %s", path)
		}
	}
}
