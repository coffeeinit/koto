package network

import (
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Load reads a network record by canonical name or unique ID
// prefix. Exact name wins; an ambiguous prefix errors naming every
// candidate. Callers must use the returned Name, not the raw ref.
func Load(name string) (*Network, error) {
	if err := util.ValidName("network", name); err != nil {
		return nil, err
	}
	var n Network
	if err := util.ReadJSON(state.StatePath("networks", name+".json"), &n); err == nil {
		n.Name = name
		return &n, nil
	}
	byName := map[string]*Network{}
	var refs []util.IDRef
	for _, cand := range List() {
		byName[cand.Name] = cand
		refs = append(refs, util.IDRef{Name: cand.Name, ID: cand.ID})
	}
	match, found, err := util.ResolveID("network", name, refs)
	if err != nil {
		return nil, err
	}
	if found {
		return byName[match.Name], nil
	}
	return nil, errs.NotFound("network", name)
}

// Save writes a network record.
func Save(n *Network) error {
	if n.ID == "" {
		n.ID = util.NewID()
	}
	return util.WriteJSON(state.StatePath("networks", n.Name+".json"), n)
}

// List returns every network record, sorted by name.
func List() []*Network {
	var out []*Network
	entries, _ := os.ReadDir(state.StatePath("networks"))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var n Network
		if util.ReadJSON(filepath.Join(state.StatePath("networks"), e.Name()), &n) == nil {
			n.Name = strings.TrimSuffix(e.Name(), ".json")
			if n.ID == "" {
				_ = Save(&n)
			}
			out = append(out, &n)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

// EnsureDefault returns the default network and creates its record when it is missing.
func EnsureDefault() (*Network, error) {
	if n, err := Load(errs.DefaultNetworkName); err == nil {
		return n, nil
	}
	n := &Network{
		Name:             errs.DefaultNetworkName,
		Driver:           "nat",
		Subnet:           errs.DefaultSubnet,
		Gateway:          errs.DefaultGateway,
		Mode:             "bridge",
		Bridge:           errs.DefaultBridge,
		IsolateLocalhost: true,
		Outbound:         "none", // deny-by-default; egress: nat is explicit opt-out
		InboundDefault:   "deny",
		Created:          util.NowStamp(),
	}
	if err := Save(n); err != nil {
		return nil, errs.Fail(errs.ExitFailed, "%v", err)
	}
	return n, nil
}

// NextFreeIP returns the first address in the subnet that is free.
// It skips the network address, the gateway, the broadcast address, the
// reserved addresses and the addresses in used (held by VMs).
func NextFreeIP(n *Network, used []string) (string, error) {
	_, ipnet, err := net.ParseCIDR(n.Subnet)
	if err != nil {
		return "", errs.Fail(errs.ExitFailed, "network %s has invalid subnet %q", n.Name, n.Subnet)
	}
	taken := map[string]bool{n.Gateway: true}
	for _, ip := range n.IPReservations {
		taken[ip] = true
	}
	for _, ip := range used {
		taken[ip] = true
	}
	ip := ipnet.IP.To4()
	if ip == nil {
		return "", errs.Fail(errs.ExitFailed, "only IPv4 subnets are supported in v1")
	}
	mask4 := []byte(ipnet.Mask)
	broadcast := make(net.IP, 4)
	for i := 0; i < 4 && i < len(mask4); i++ {
		broadcast[i] = ip[i] | ^mask4[i]
	}
	cur := make(net.IP, 4)
	copy(cur, ip)
	cur[3] += 2 // network address + 1 is the gateway; start at +2
	for ipnet.Contains(cur) {
		s := cur.String()
		if !taken[s] && s != n.Gateway && !cur.Equal(broadcast) {
			return s, nil
		}
		for i := 3; i >= 0; i-- {
			cur[i]++
			if cur[i] != 0 {
				break
			}
		}
	}
	return "", errs.Fail(errs.ExitFailed, "network %s (%s) has no free addresses", n.Name, n.Subnet)
}
