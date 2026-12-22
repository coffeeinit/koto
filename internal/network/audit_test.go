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
