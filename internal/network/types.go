// Package network holds the network records, host setup (bridge, tap, nftables),
// port forwarding, firewall rules, policies and network groups.
// It does not import the vm package. VM data comes in through Hooks.
package network

import "fmt"

// Network is one network record.
type Network struct {
	Name           string         `json:"Name"`
	Subnet         string         `json:"Subnet"`
	Gateway        string         `json:"Gateway"`
	Mode           string         `json:"Mode"` // bridge (user mode: to add)
	Bridge         string         `json:"Bridge"`
	Members        []string       `json:"Members,omitempty"`
	IPReservations []string       `json:"IPReservations,omitempty"`
	NATDisabled    bool           `json:"NATDisabled,omitempty"`
	Policy         string         `json:"Policy,omitempty"`
	FirewallRules  []FirewallRule `json:"FirewallRules,omitempty"`
	Created        string         `json:"Created"`
}

// FirewallRule is one allow or deny rule.
type FirewallRule struct {
	ID       string `json:"ID"`
	Action   string `json:"Action"`
	Protocol string `json:"Protocol"`
	Port     int    `json:"Port"`
	Source   string `json:"Source,omitempty"`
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

// PortMap is one published port. Handles are the live nftables rule handles.
type PortMap struct {
	Host    int      `json:"Host"`
	Guest   int      `json:"Guest"`
	Proto   string   `json:"Proto"`
	Handles []string `json:"Handles,omitempty"` // "chain:handle", live only
}

// String shows the port as HOST->GUEST/PROTO.
func (p PortMap) String() string { return fmt.Sprintf("%d->%d/%s", p.Host, p.Guest, p.Proto) }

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
	// VMs returns every VM, sorted by name.
	VMs func() []VMStatus
	// Connect attaches a VM to a network (connect true) or detaches it (connect false).
	Connect func(netName, vmName string, connect bool) error
	// RateLimit runs the VM network-interface rate limit command.
	RateLimit func(rest []string) error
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
