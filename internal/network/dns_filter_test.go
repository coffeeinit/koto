package network

import "testing"

func TestDNSFilterNeededFor(t *testing.T) {
	cases := []struct {
		name string
		cfgs []VMFirewallConfig
		want bool
	}{
		{"none", nil, false},
		{"deny", []VMFirewallConfig{{VMName: "a", Outbound: "none"}}, false},
		{"ip-only allowlist", []VMFirewallConfig{{VMName: "a", Outbound: "restricted",
			AllowOut: []string{"1.1.1.1/32:443/tcp", "10.0.0.0/8"}}}, false},
		{"domain allowlist", []VMFirewallConfig{{VMName: "a", Outbound: "restricted",
			AllowOut: []string{"pypi.org:443/tcp"}}}, true},
		{"wildcard domain", []VMFirewallConfig{{VMName: "a", Outbound: "restricted",
			AllowOut: []string{"*.python.org"}}}, true},
		{"allow-all", []VMFirewallConfig{{VMName: "a", Outbound: "nat"}}, true},
		{"sibling needs it", []VMFirewallConfig{
			{VMName: "a", Outbound: "none"},
			{VMName: "b", Outbound: "restricted", AllowOut: []string{"github.com:443/tcp"}},
		}, true},
		{"invalid entry ignored", []VMFirewallConfig{{VMName: "a", Outbound: "restricted",
			AllowOut: []string{"!!bad!!"}}}, false},
	}
	for _, c := range cases {
		if got := DNSFilterNeededFor(c.cfgs); got != c.want {
			t.Errorf("%s: DNSFilterNeededFor=%v want %v", c.name, got, c.want)
		}
	}
}

func TestDNSDecisionDomainAllowlist(t *testing.T) {
	cfgs := []VMFirewallConfig{{VMName: "a", GuestIP: "10.0.0.2", Outbound: "restricted",
		AllowOut: []string{"pypi.org:443/tcp", "1.1.1.1/32:443/tcp"}}}
	if _, ok := DNSDecision("10.0.0.2", "pypi.org", cfgs); !ok {
		t.Error("allowlisted domain must be answered")
	}
	if _, ok := DNSDecision("10.0.0.2", "evil.com", cfgs); ok {
		t.Error("non-allowlisted domain must be refused")
	}
	if cfg, ok := DNSDecision("10.0.0.9", "pypi.org", cfgs); ok || cfg != nil {
		t.Error("unknown client must be refused")
	}
}
