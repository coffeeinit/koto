package vm

import (
	"strings"
	"testing"
)

func TestPSStateTruncatesReason(t *testing.T) {
	v := &KotoVM{Name: "shop-api", State: "exited",
		ExitReason: "boot failed: drive api-data id invalid and a very long firecracker error follows here"}
	got := psState(v)
	if len(got) > 60 || !strings.HasSuffix(got, "...)") {
		t.Fatalf("ps state must truncate: %q", got)
	}
	if !strings.Contains(v.ExitReason, "very long") {
		t.Fatal("full reason must stay on record for inspect")
	}
}

func TestReserveStaticIPsSkippedByAllocator(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	ReserveStaticIPs(map[string][]string{"back": {"10.20.0.12"}})
	defer ReserveStaticIPs(nil)
	found := false
	for _, ip := range usedIPs("back") {
		if ip == "10.20.0.12" {
			found = true
		}
	}
	if !found {
		t.Fatal("reserved static IP must be in usedIPs so auto-IP skips it")
	}
}
