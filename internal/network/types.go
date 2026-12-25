// Package network holds the network records, host setup (bridge, tap, nftables),
// localhost isolation, inbound/outbound policies, and network groups.
// No port forwarding/DNAT: guest reachability is baked allow_in.
// It does not import the vm package. VM data comes in through Hooks.
package network

import "fmt"

// Network is one network record.
type Network struct {
	ID               string              `json:"ID,omitempty"`
	Name             string              `json:"Name"`
	Driver           string              `json:"Driver,omitempty"` // isolated|nat|bridged (default nat)
	Subnet           string              `json:"Subnet"`
	Gateway          string              `json:"Gateway"`
	Mode             string              `json:"Mode"` // bridge
	Bridge           string              `json:"Bridge"`
	MTU              int                 `json:"MTU,omitempty"`
	DNS              []string            `json:"DNS,omitempty"`
	Members          []string            `json:"Members,omitempty"`
	Aliases          map[string][]string `json:"Aliases,omitempty"` // vm name -> DNS aliases on this network (compose)
	IPReservations   []string            `json:"IPReservations,omitempty"`
	NATDisabled      bool                `json:"NATDisabled,omitempty"`
	IsolateLocalhost bool                `json:"IsolateLocalhost,omitempty"` // block VM -> host 127.0.0.0/8 & local host IPs
	Outbound         string              `json:"Outbound,omitempty"`         // nat|none|restricted
	OutboundAllow    []string            `json:"OutboundAllow,omitempty"`    // domain|*.domain|URL|CIDR[:PORT[/proto]]
	OutboundDeny     []string            `json:"OutboundDeny,omitempty"`     // CIDR[:PORT[/proto]]
	InboundDefault   string              `json:"InboundDefault,omitempty"`   // deny|allow (default deny)
	InboundAllow     []string            `json:"InboundAllow,omitempty"`     // CIDR[:PORT[/proto]]
	Policy           string              `json:"Policy,omitempty"`
	FirewallRules    []FirewallRule      `json:"FirewallRules,omitempty"`
	Labels           map[string]string   `json:"Labels,omitempty"`
	Created          string              `json:"Created"`
}

// EffectiveIsolateLocalhost returns true unless explicitly opted out via NAT/legacy bridged config.
func EffectiveIsolateLocalhost(n *Network) bool {
	if n == nil {
		return true
	}
	// If Driver is set or IsolateLocalhost is true, enforce localhost isolation.
	if n.IsolateLocalhost || n.Driver == "isolated" {
		return true
	}
	return n.Driver == "" && n.Outbound == "" && n.InboundDefault == ""
}

// EffectiveOutbound resolves the outbound policy ("nat", "none", or
// "restricted"). Deny-by-default: empty outbound is "none"; open NAT
// egress requires an explicit outbound/egress: nat in the record.
func EffectiveOutbound(n *Network) string {
	if n == nil {
		return "none"
	}
	if n.NATDisabled || n.Driver == "isolated" || n.Outbound == "none" {
		return "none"
	}
	if n.Outbound == "restricted" || len(n.OutboundAllow) > 0 && n.Outbound != "nat" {
		return "restricted"
	}
	if n.Outbound == "nat" {
		return "nat"
	}
	return "none"
}

// EffectiveInboundDefault returns "deny" (default) or "allow".
func EffectiveInboundDefault(n *Network) string {
	if n != nil && n.InboundDefault == "allow" {
		return "allow"
	}
	return "deny"
}

// FirewallRule is one allow or deny rule.
type FirewallRule struct {
	ID          string `json:"ID"`
	Action      string `json:"Action"`
	Protocol    string `json:"Protocol"`
	Port        int    `json:"Port"`
	Source      string `json:"Source,omitempty"`
	Destination string `json:"Destination,omitempty"`
}

// Policy is a named set of firewall rules that networks can attach.
type Policy struct {
	Name    string         `json:"Name"`
	Default string         `json:"Default"`
	Rules   []FirewallRule `json:"Rules,omitempty"`
	Created string         `json:"Created"`
}

// NetworkGroup is a named set of VM names.
type NetworkGroup struct {
	Name    string   `json:"Name"`
	VMs     []string `json:"VMs,omitempty"`
	Created string   `json:"Created"`
}

// PortMap is one legacy published port (DNAT removed; records
// carrying it are refused at start). Handles are old nftables
// rule handles, kept only so PortsDown can delete them.
type PortMap struct {
	HostIP  string   `json:"HostIP,omitempty"` // optional bind IP (e.g. 127.0.0.1)
	Host    int      `json:"Host"`
	Guest   int      `json:"Guest"`
	Proto   string   `json:"Proto"`
	Handles []string `json:"Handles,omitempty"` // "chain:handle", live only
}

// String shows the port as [HOST_IP:]HOST->GUEST/PROTO.
func (p PortMap) String() string {
	if p.HostIP != "" {
		return fmt.Sprintf("%s:%d->%d/%s", p.HostIP, p.Host, p.Guest, p.Proto)
	}
	return fmt.Sprintf("%d->%d/%s", p.Host, p.Guest, p.Proto)
}

// VMStatus is the view of one VM that network commands need.
type VMStatus struct {
	Name    string
	Network string
	IP      string
	State   string
}

// Hooks gives network commands the VM data and the VM actions they need.
// The vm package fills it in.
type Hooks struct {
	VMs     func() []VMStatus
	Connect func(netName, vmName string, connect bool) error
	// FirewallOverride implements the host-operator per-VM firewall
	// commands: rest is allow|mode|reset ... (see FirewallCmd).
	FirewallOverride func(rest []string) error
}

// Bridge names are used by the host. "default" keeps the historical name.
func bridgeNameFor(netName string) string {
	if netName == "default" {
		return "kotobr0"
	}
	n := netName
	if len(n) > 10 {
		n = n[:10]
	}
	return "kbr-" + n
}

// BridgeNameFor exposes the bridge name rule to the dispatch layer.
func BridgeNameFor(netName string) string { return bridgeNameFor(netName) }
