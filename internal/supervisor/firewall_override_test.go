package supervisor

import (
	"testing"

	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/vm"
)

// Restart survival: supervisor start derives host setup + nft policy
// from the record's effective firewall (override ?? baked), so an
// override set while running is still enforced after restart, and a
// deny override cannot be widened by network-record allows.
func TestEffectiveVMNetworkHonoursFirewallOverride(t *testing.T) {
	n := &network.Network{
		Name: "default", Subnet: "172.24.0.0/24", Gateway: "172.24.0.1",
		Bridge: "kotobr0", Outbound: "nat",
		OutboundAllow: []string{"example.com:443"}, InboundAllow: []string{"0.0.0.0/0:22"},
		InboundDefault: "allow",
	}
	v := &vm.KotoVM{
		Name: "agent", Network: "default", IP: "172.24.0.2",
		Egress: "restricted", EgressAllow: []string{"pypi.org:443"},
		BakedFirewallMode: "allowlist", BakedFirewallAllowOut: []string{"pypi.org:443"},
		FirewallOverride: &network.FirewallOverride{
			Mode: "deny", AllowOut: []string{"pypi.org:443"}, Version: 3,
		},
	}
	eff := effectiveVMNetwork(v, n)
	if eff.Outbound != "none" || !eff.NATDisabled || len(eff.OutboundAllow) != 0 ||
		len(eff.InboundAllow) != 0 || eff.InboundDefault != "deny" {
		t.Fatalf("deny override widened by network record: %+v", eff)
	}
	pol := vm.VMFirewallPolicyFor(v, n)
	if pol.Outbound != "none" || len(pol.AllowOut) != 0 || len(pol.AllowIn) != 0 {
		t.Fatalf("deny override nft policy: %+v", pol)
	}

	// allow-all override on a baked-deny VM opens NAT at start.
	v.FirewallOverride = &network.FirewallOverride{Mode: "allow-all", Version: 4}
	eff = effectiveVMNetwork(v, n)
	if eff.Outbound != "nat" || eff.NATDisabled {
		t.Fatalf("allow-all override host setup: %+v", eff)
	}
	if pol := vm.VMFirewallPolicyFor(v, n); pol.Outbound != "nat" {
		t.Fatalf("allow-all override nft policy: %+v", pol)
	}

	// No override: historical merge stands.
	v.FirewallOverride = nil
	pol = vm.VMFirewallPolicyFor(v, n)
	if len(pol.AllowOut) != 2 {
		t.Fatalf("baked merge changed: %+v", pol)
	}
}
