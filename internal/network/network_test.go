package network

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

func TestLocalhostIsolationAndOutboundInboundPolicies(t *testing.T) {
	if os.Getenv("KOTO_E2E_HOST") != "1" {
		data, _ := os.ReadFile("/proc/self/status")
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "CapEff:") {
				var capEff uint64
				if _, err := fmt.Sscanf(strings.TrimSpace(line[7:]), "%x", &capEff); err == nil && capEff&(1<<12) == 0 {
					t.Skip("host-network test skipped: no CAP_NET_ADMIN (set KOTO_E2E_HOST=1 on a KVM host to run)")
				}
			}
		}
	}
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatalf("EnsureHome: %v", err)
	}

	if err := createNetwork([]string{
		"--subnet", "10.66.0.0/24",
		"--driver", "nat",
		"--outbound", "restricted",
		"--outbound-allow", "1.1.1.1/32:53/udp",
		"--outbound-allow", "0.0.0.0/0:443/tcp",
		"--outbound-deny", "169.254.169.254/32",
		"--inbound", "deny",
		"--inbound-allow", "10.0.0.0/8:8080/tcp",
		"sandbox-net",
	}); err != nil {
		t.Fatalf("createNetwork: %v", err)
	}

	n, err := Load("sandbox-net")
	if err != nil {
		t.Fatalf("Load sandbox-net: %v", err)
	}
	script, err := BuildNetPolicyScript(n)
	if err != nil {
		t.Fatalf("BuildNetPolicyScript: %v", err)
	}
	for _, want := range []string{
		"ip daddr 127.0.0.0/8 drop",
		"fib daddr type local drop",
		"ip daddr 169.254.169.254/32 drop",
		"ip daddr 1.1.1.1/32 udp dport 53 accept",
		"ip daddr 0.0.0.0/0 tcp dport 443 accept",
		"koto-egress-restricted-drop",
		"ip saddr 10.0.0.0/8 ip daddr 10.66.0.0/24 tcp dport 8080 accept",
		"koto-inbound-deny",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("expected %q in nft policy script:\n%s", want, script)
		}
	}
}
