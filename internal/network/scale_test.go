package network

import (
	"fmt"
	"testing"
	"time"
)

// 1000 VMs on one /16: IPAM allocation and per-VM nft script
// generation must stay cheap (docs/SCALE.md ceilings).
func TestScale1000IPAMAndFirewallScripts(t *testing.T) {
	n := &Network{Name: "big", Subnet: "172.31.0.0/16", Gateway: "172.31.0.1"}
	start := time.Now()
	used := make([]string, 0, 1000)
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		ip, err := NextFreeIP(n, used)
		if err != nil {
			t.Fatalf("alloc %d: %v", i, err)
		}
		if seen[ip] {
			t.Fatalf("duplicate IP %s", ip)
		}
		seen[ip] = true
		used = append(used, ip)
	}
	ipam := time.Since(start)
	t.Logf("1000 IP allocations on /16: %v", ipam)
	if ipam > 5*time.Second {
		t.Fatalf("IPAM too slow: %v", ipam)
	}

	start = time.Now()
	total := 0
	for i := 0; i < 1000; i++ {
		script, err := BuildVMFirewallScript(VMFirewallPolicy{
			VMName: fmt.Sprintf("agent-%03d", i+1), GuestIP: used[i],
			Outbound: "restricted", AllowOut: []string{"api.openai.com:443"},
		})
		if err != nil {
			t.Fatal(err)
		}
		total += len(script)
	}
	elapsed := time.Since(start)
	t.Logf("1000 nft scripts: %v, %d bytes total", elapsed, total)
	if elapsed > 5*time.Second {
		t.Fatalf("nft script generation too slow: %v", elapsed)
	}
}
