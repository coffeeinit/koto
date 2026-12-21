package network

import (
	"fmt"
	"testing"
)

func BenchmarkBuildVMFirewallScript(b *testing.B) {
	p := VMFirewallPolicy{VMName: "agent-001", GuestIP: "172.31.0.10", Gateway: "172.31.0.1", Bridge: "koto0",
		Outbound: "restricted", AllowOut: []string{"pypi.org:443", "files.pythonhosted.org:443"},
		InboundDefault: "deny", IsolateLocalhost: true}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := BuildVMFirewallScript(p); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDNSDecision1000(b *testing.B) {
	configs := make([]VMFirewallConfig, 1000)
	for i := range configs {
		configs[i] = VMFirewallConfig{VMName: fmt.Sprintf("agent-%03d", i),
			GuestIP:  fmt.Sprintf("172.31.%d.%d", i/250, i%250+2),
			AllowOut: []string{"pypi.org:443", "files.pythonhosted.org:443"}}
	}
	last := configs[999].GuestIP
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = DNSDecision(last, "pypi.org", configs)
		_, _ = DNSDecision(last, "crates.io", configs)
	}
}
