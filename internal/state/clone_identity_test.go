package state

import (
	"bytes"
	"strings"
	"testing"
)

func TestNewCloneIdentityFresh(t *testing.T) {
	a, err := NewCloneIdentity("clone-a", map[int]bool{3: true, 4: true})
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewCloneIdentity("clone-b", map[int]bool{3: true, 4: true, a.VsockCID: true})
	if err != nil {
		t.Fatal(err)
	}
	if a.Hostname != "clone-a" || b.Hostname != "clone-b" {
		t.Errorf("hostnames = %q/%q", a.Hostname, b.Hostname)
	}
	if len(a.MachineID) != 32 || a.MachineID == b.MachineID {
		t.Errorf("machine-ids not fresh 32-hex: %q %q", a.MachineID, b.MachineID)
	}
	for _, c := range a.MachineID {
		if !strings.ContainsRune("0123456789abcdef", c) {
			t.Errorf("machine-id %q not lowercase hex", a.MachineID)
			break
		}
	}
	if a.VsockCID != 5 || b.VsockCID != 6 {
		t.Errorf("CIDs = %d/%d, want 5/6 (3,4 used)", a.VsockCID, b.VsockCID)
	}
	if a.MAC == b.MAC || !strings.HasPrefix(a.MAC, "AA:FC:00:") {
		t.Errorf("MACs = %q/%q", a.MAC, b.MAC)
	}
	if len(a.RandomSeed) != 32 || bytes.Equal(a.RandomSeed, b.RandomSeed) {
		t.Error("random seeds not fresh 32 bytes")
	}
	if got := NextVsockCID(nil); got != 3 {
		t.Errorf("NextVsockCID(nil) = %d, want 3", got)
	}
	if MACForInterface("clone-a", 1) == a.MAC {
		t.Error("extra-interface MAC equals eth0 MAC")
	}
}
