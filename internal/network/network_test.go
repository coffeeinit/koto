package network

import (
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
)

func TestNetworkStorePortsAndIPAllocator(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatalf("EnsureHome: %v", err)
	}

	def, err := EnsureDefault()
	if err != nil {
		t.Fatalf("EnsureDefault: %v", err)
	}
	if !EffectiveIsolateLocalhost(def) {
		t.Fatalf("expected default network to isolate host localhost")
	}
	if EffectiveInboundDefault(def) != "deny" {
		t.Fatalf("expected inbound default=deny, got %q", EffectiveInboundDefault(def))
	}

	ip1, err := NextFreeIP(def, nil)
	if err != nil || ip1 == def.Gateway || ip1 == "" {
		t.Fatalf("NextFreeIP 1 = %q, err=%v", ip1, err)
	}
	ip2, err := NextFreeIP(def, []string{ip1})
	if err != nil || ip2 == ip1 {
		t.Fatalf("NextFreeIP 2 = %q, err=%v", ip2, err)
	}

	pm, err := ParsePort("127.0.0.1:8080:80/tcp")
	if err != nil || pm.HostIP != "127.0.0.1" || pm.Host != 8080 || pm.Guest != 80 || pm.Proto != "tcp" {
		t.Fatalf("ParsePort unexpected: %+v err=%v", pm, err)
	}
	if _, err := ParsePort("99999:80"); err == nil {
		t.Fatalf("expected out-of-range port failure")
	}
	if BridgeNameFor("default") != "kotobr0" {
		t.Fatalf("unexpected default bridge: %s", BridgeNameFor("default"))
	}
}
