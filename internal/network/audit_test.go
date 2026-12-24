package network

import "testing"

func TestParseAuditLine(t *testing.T) {
	e, ok := parseAuditLine("2026-12-22T04:00:00Z DENY dns vm=agent client=172.24.0.2 qname=evil.com")
	if !ok || e.Decision != "deny" || e.VM != "agent" || e.QName != "evil.com" {
		t.Fatalf("bad parse: %+v ok=%v", e, ok)
	}
	e, ok = parseAuditLine("2026-12-22T04:00:01Z ALLOW dns vm=agent client=172.24.0.2 qname=pypi.org ips=[1.2.3.4] ttl=60")
	if !ok || e.Decision != "allow" || e.QName != "pypi.org" {
		t.Fatalf("bad parse: %+v ok=%v", e, ok)
	}
	if _, ok := parseAuditLine("garbage"); ok {
		t.Fatal("garbage must not parse")
	}
}

func TestParseKernelDenyLine(t *testing.T) {
	e, ok := parseKernelDenyLine("2026-12-22T21:54:00+0530 host kernel: koto-fw-deny-out py-sandbox-c29b IN=kotobr0 OUT=eth0 SRC=10.44.0.4 DST=169.254.169.254 PROTO=TCP DPT=80")
	if !ok || e.Decision != "deny" || e.Kind != "packet" || e.VM != "py-sandbox-c29b" || e.Dst != "169.254.169.254" || e.Port != "80" {
		t.Fatalf("bad packet parse: %+v ok=%v", e, ok)
	}
	if _, ok := parseKernelDenyLine("unrelated kernel line"); ok {
		t.Fatal("unrelated must not parse")
	}
}

func TestDNSDecisionIPOnlyAndNat(t *testing.T) {
	cfgs := []VMFirewallConfig{
		{VMName: "py", GuestIP: "10.44.0.4", AllowOut: []string{"1.1.1.1/32:443/tcp"}, Outbound: "restricted"},
		{VMName: "open", GuestIP: "10.44.0.5", Outbound: "nat"},
	}
	if _, ok := DNSDecision("10.44.0.4", "evil.com", cfgs); ok {
		t.Fatal("IP-only allowlist must deny DNS names (REFUSED + audit)")
	}
	if _, ok := DNSDecision("10.44.0.5", "anything.example", cfgs); !ok {
		t.Fatal("explicit nat/allow-all must allow DNS")
	}
}
