package network

import (
	"strings"
	"testing"
)

// DNAT creation is gone: legacy published ports fail plainly,
// empty is fine, legacy rule cleanup still parses handles.
func TestPortsUpRemoved(t *testing.T) {
	if _, err := PortsUp(nil, "10.44.0.2", nil); err != nil {
		t.Fatalf("empty ports: %v", err)
	}
	pm, err := ParsePort("127.0.0.1:8080:80/tcp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PortsUp([]PortMap{pm}, "10.44.0.2", &Network{}); err == nil ||
		!strings.Contains(err.Error(), "no host DNAT") || !strings.Contains(err.Error(), "rebuild") {
		t.Fatalf("PortsUp legacy err = %v", err)
	}
	if _, err := PortRulesUp([]PortMap{pm}, "10.44.0.2", nil); err == nil {
		t.Fatal("PortRulesUp must clear-error, never install DNAT")
	}
	down := PortsDown([]PortMap{{Host: 8080, Guest: 80, Proto: "tcp", Handles: []string{"bogus:1"}}})
	if len(down) != 1 || down[0].Handles != nil {
		t.Fatalf("PortsDown legacy cleanup: %+v", down)
	}
}
