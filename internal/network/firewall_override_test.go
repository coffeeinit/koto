package network

import (
	"os"
	"testing"
)

func TestEffectiveFirewallViewModes(t *testing.T) {
	baked := FirewallPolicyView{Mode: "allowlist", AllowOut: []string{"pypi.org:443"}}
	if eff := EffectiveFirewallView(baked, nil); eff.Mode != "allowlist" || len(eff.AllowOut) != 1 || eff.AllowIn == nil {
		t.Fatalf("no override = baked: %+v", eff)
	}
	deny := &FirewallOverride{Mode: "deny", AllowOut: []string{"crates.io:443"}, AllowIn: []string{"10.0.0.0/8:8080"}}
	if eff := EffectiveFirewallView(baked, deny); eff.Mode != "deny" || len(eff.AllowOut) != 0 || len(eff.AllowIn) != 0 {
		t.Fatalf("deny effective must be empty: %+v", eff)
	}
	if len(deny.AllowOut) != 1 {
		t.Fatal("deny must keep stored lists in the override")
	}
	all := &FirewallOverride{Mode: "allow-all", AllowOut: []string{"crates.io:443"}, AllowIn: []string{"10.0.0.0/8:8080"}}
	if eff := EffectiveFirewallView(baked, all); eff.Mode != "allow-all" || len(eff.AllowOut) != 0 || len(eff.AllowIn) != 1 {
		t.Fatalf("allow-all effective: %+v", eff)
	}
	// Unknown mode fails closed.
	bad := &FirewallOverride{Mode: "wide-open", AllowOut: []string{"crates.io:443"}}
	if eff := EffectiveFirewallView(baked, bad); eff.Mode != "deny" || len(eff.AllowOut) != 0 {
		t.Fatalf("unknown mode must fail closed: %+v", eff)
	}
}

func TestFirewallChangeAuditRoundTrip(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	err := AppendFirewallChangeAudit(FirewallChangeAudit{
		Time: "2026-12-22T04:00:00Z", Who: "operator", VM: "agent", Action: "allow-add",
		Old: FirewallPolicyView{Mode: "deny"},
		New: FirewallPolicyView{Mode: "allowlist", AllowOut: []string{"pypi.org:443"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(FirewallAuditLogPath())
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("audit.log perms %v err %v", st, err)
	}
	entries := readAuditEntries()
	if len(entries) != 1 || entries[0].Decision != "change" || entries[0].Kind != "firewall" ||
		entries[0].Who != "operator" || entries[0].Action != "allow-add" ||
		entries[0].Old.Mode != "deny" || entries[0].New.AllowOut[0] != "pypi.org:443" {
		t.Fatalf("change entry not readable via audit: %+v", entries)
	}
	if _, ok := parseFirewallChangeLine("garbage"); ok {
		t.Fatal("garbage must not parse as change")
	}
}
