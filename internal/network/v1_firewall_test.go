package network

import "testing"

// Spec §9: allow|deny tcp|udp PORT [to DESTINATION-CIDR], egress semantics.
func TestParseFirewallRuleDestinationForm(t *testing.T) {
	rule, err := ParseFirewallRule("deny tcp 443 to 10.44.0.0/24", "10.44.0.0/24")
	if err != nil {
		t.Fatalf("destination form: %v", err)
	}
	if rule.Destination != "10.44.0.0/24" || rule.Source != "" {
		t.Fatalf("expected destination rule, got %+v", rule)
	}
	n := &Network{Name: "default", Subnet: "10.44.0.0/24"}
	rule.ID = "r1"
	got := firewallNftRule("kfw_default", n, rule, "drop")
	want := `add rule inet koto kfw_default ip daddr 10.44.0.0/24 tcp dport 443 drop comment "koto-rule-r1"`
	if got != want {
		t.Fatalf("nft rule = %q, want %q", got, want)
	}
	if _, err := ParseFirewallRule("allow tcp 443 to 8.8.8.0/24", "10.44.0.0/24"); err == nil {
		t.Fatalf("destination outside subnet must be rejected per spec")
	}
	legacy, err := ParseFirewallRule("allow udp 53 from 10.44.0.2/32", "10.44.0.0/24")
	if err != nil || legacy.Source != "10.44.0.2/32" {
		t.Fatalf("legacy from form broke: %+v err=%v", legacy, err)
	}
}
