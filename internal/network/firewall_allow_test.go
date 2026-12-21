package network

import (
	"encoding/binary"
	"net"
	"strings"
	"testing"
)

func TestParseAllowEntryForms(t *testing.T) {
	cases := []struct {
		spec, host, cidr string
		port             int
		domain, wildcard bool
	}{
		{"api.openai.com:443", "api.openai.com", "", 443, true, false},
		{"*.example.com:443", "*.example.com", "", 443, true, true},
		{"https://api.openai.com/v1/chat", "api.openai.com", "", 443, true, false},
		{"http://example.com/path", "example.com", "", 80, true, false},
		{"https://example.com:8443/x", "example.com", "", 8443, true, false},
		{"1.1.1.1/32:443/tcp", "1.1.1.1/32", "1.1.1.1/32", 443, false, false},
		{"10.0.0.0/8:8080", "10.0.0.0/8", "10.0.0.0/8", 8080, false, false},
		{"example.com", "example.com", "", 0, true, false},
	}
	for _, c := range cases {
		e, err := ParseAllowEntry(c.spec)
		if err != nil {
			t.Fatalf("%s: %v", c.spec, err)
		}
		if e.Host != c.host || e.CIDR != c.cidr || e.Port != c.port || e.Domain != c.domain || e.Wildcard != c.wildcard {
			t.Fatalf("%s: %+v", c.spec, e)
		}
	}
	for _, bad := range []string{"", "not a domain", "-bad.com:443", "example.com:99999", "ftp://example.com", "999.1.1.1/32:443", "*.com:443"} {
		if _, err := ParseAllowEntry(bad); err == nil {
			t.Fatalf("bad entry %q accepted", bad)
		}
	}
}

func TestDomainAllowedWildcard(t *testing.T) {
	entries, _ := ValidateAllowEntries([]string{"api.openai.com:443", "*.example.com:443"})
	for name, want := range map[string]bool{
		"api.openai.com": true, "evil-api.openai.com": false,
		"a.example.com": true, "a.b.example.com": true,
		"example.com": false, "example.com.evil.com": false,
	} {
		if got := DomainAllowed(name, entries); got != want {
			t.Fatalf("DomainAllowed(%s)=%v want %v", name, got, want)
		}
	}
}

func TestVMFirewallScriptDefaultDeny(t *testing.T) {
	old := lookupIP
	lookupIP = func(host string) ([]net.IP, error) { return []net.IP{net.ParseIP("203.0.113.10")}, nil }
	defer func() { lookupIP = old }()
	p := VMFirewallPolicy{VMName: "agent1", GuestIP: "172.20.0.5", Gateway: "172.20.0.1",
		AllowOut: []string{"api.openai.com:443", "*.example.com:443", "1.1.1.1/32:443/tcp"},
		AllowIn:  []string{"10.0.0.0/8:8080"}, IsolateLocalhost: true}
	script, err := BuildVMFirewallScript(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"add chain inet koto kv_agent1", "kv_agent1_allow",
		"169.254.169.254", "127.0.0.0/8", "koto-fw-lan-deny",
		"203.0.113.10/32 tcp dport 443 accept", // resolved exact domain
		"1.1.1.1/32 tcp dport 443 accept",
		"udp dport 53 accept", // DNS only to gateway filter
		"ct status dnat accept", "koto-fw-default-deny-out", "koto-fw-default-deny-in",
		"ct state established,related accept",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "egress-nat") {
		t.Fatal("default must not open NAT egress")
	}
	if EffectiveVMOutbound(VMFirewallPolicy{}) != "none" {
		t.Fatal("empty outbound must be deny (none)")
	}
	if EffectiveVMOutbound(VMFirewallPolicy{Outbound: "nat"}) != "nat" {
		t.Fatal("explicit nat must stay open")
	}
	// Sibling isolation: different VM, different chain/set.
	p2 := p
	p2.VMName, p2.GuestIP = "agent2", "172.20.0.6"
	s2, _ := BuildVMFirewallScript(p2)
	if !strings.Contains(s2, "kv_agent2") || strings.Contains(s2, "kv_agent1") {
		t.Fatalf("sibling chain not isolated:\n%s", s2)
	}
}

func TestDNSDecisionAndWire(t *testing.T) {
	cfgs := []VMFirewallConfig{{VMName: "a", GuestIP: "172.20.0.5",
		AllowOut: []string{"api.openai.com:443", "*.example.com:443"}}}
	if _, ok := DNSDecision("172.20.0.5", "api.openai.com", cfgs); !ok {
		t.Fatal("allowed domain refused")
	}
	if _, ok := DNSDecision("172.20.0.5", "evil.com", cfgs); ok {
		t.Fatal("non-allowlisted domain allowed")
	}
	if _, ok := DNSDecision("172.20.0.99", "api.openai.com", cfgs); ok {
		t.Fatal("unknown client allowed")
	}
	// Build a query packet for api.openai.com A.
	pkt := make([]byte, 12)
	binary.BigEndian.PutUint16(pkt[0:2], 0x1234)
	binary.BigEndian.PutUint16(pkt[4:6], 1)
	for _, l := range []string{"api", "openai", "com"} {
		pkt = append(pkt, byte(len(l)))
		pkt = append(pkt, l...)
	}
	pkt = append(pkt, 0, 0, 1, 0, 1)
	name, qtype, ok := parseDNSQuestion(pkt)
	if !ok || name != "api.openai.com" || qtype != 1 {
		t.Fatalf("parse question %q %d %v", name, qtype, ok)
	}
	refused := dnsRefused(pkt)
	if refused[3]&0x0F != 5 {
		t.Fatalf("refused rcode %d", refused[3]&0x0F)
	}
}

func TestFirewallSummaryDenyVisible(t *testing.T) {
	s := FirewallSummary("", []string{"api.openai.com:443"}, nil)
	if !strings.Contains(s, "default deny") || !strings.Contains(s, "api.openai.com:443") {
		t.Fatalf("summary %q", s)
	}
	if s := FirewallSummary("nat", nil, nil); !strings.Contains(s, "OPEN") {
		t.Fatalf("nat summary must say OPEN: %q", s)
	}
}
