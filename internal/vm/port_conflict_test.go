package vm

import (
	"testing"

	"github.com/coffeeinit/koto/internal/network"
)

func TestExitedVMDoesNotHoldPort(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	pm, err := network.ParsePort("127.0.0.1:18080:8080")
	if err != nil {
		t.Fatal(err)
	}
	writeRecord(t, &KotoVM{Name: "old", State: "exited", Ports: []network.PortMap{pm}})
	if err := checkPortConflict(pm, "", -1, true); err != nil {
		t.Fatalf("exited VM must not block port: %v", err)
	}
	writeRecord(t, &KotoVM{Name: "live", State: "starting", Ports: []network.PortMap{pm}})
	if err := checkPortConflict(pm, "", -1, true); err == nil {
		t.Fatal("running VM must block port")
	}
}
