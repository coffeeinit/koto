package network

import (
	"net"
	"os"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Group implements koto network <verb>. Commands that need VM data use h.
func Group(rest []string, h Hooks) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageNetwork89Cf)
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "create":
		return createNetwork(args)
	case "ls", "list":
		return listNetworks(args)
	case "inspect":
		return inspectNetwork(args, h)
	case "connect", "disconnect":
		return connectNetwork(verb, args, h)
	case "rm":
		return removeNetwork(args, h)
	case "update":
		return updateNetwork(args, h)
	case "prune":
		return pruneNetworks(h)
	case "group":
		return GroupCmd(args, h)
	case "tap", "bridge", "ip", "nat", "firewall", "route", "rate-limit":
		return subresource(verb, args, h)
	case "allow", "mode", "reset":
		// Short aliases for network firewall allow|mode|reset.
		return FirewallCmd(rest, h)
	case "policy":
		return PolicyCmd(args)
	case "audit":
		return AuditCmd(args)
	case "dns":
		return dnsCmd(args, h)
	case "-h", "--help", "help":
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown network command %q. Run koto help network.", verb)
}

func createNetwork(args []string) error {
	var subnet, driver, gateway, outbound, inbound, bridge string
	var allowLocalhost bool
	var mtu int
	var dns, outAllow, outDeny, inAllow []string

	fs := cli.NewFlags()
	fs.Str("subnet", &subnet)
	fs.Str("gateway", &gateway)
	fs.Str("driver", &driver)
	fs.Str("bridge", &bridge)
	fs.Int("mtu", &mtu)
	fs.Slice("dns", &dns)
	fs.Str("outbound", &outbound)
	fs.Slice("outbound-allow", &outAllow)
	fs.Slice("outbound-deny", &outDeny)
	fs.Str("inbound", &inbound)
	fs.Slice("inbound-allow", &inAllow)
	fs.Bool("allow-localhost", &allowLocalhost)

	args, err := fs.Parse(args, cli.UsageNetworkCreate6A04)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageNetworkCreate)
	}
	name := args[0]
	if err := util.ValidName("network", name); err != nil {
		return err
	}
	if _, err := Load(name); err == nil {
		return errs.Fail(errs.ExitFailed, "network %q already exists", name)
	}
	if subnet == "" {
		if name == errs.DefaultNetworkName {
			subnet = errs.DefaultSubnet
		} else {
			return errs.Fail(errs.ExitUsage, "--subnet is required for new networks (e.g. --subnet 10.50.0.0/24)")
		}
	}
	normal, defaultGW, err := SubnetConfig(subnet)
	if err != nil {
		return err
	}
	if gateway == "" {
		gateway = defaultGW
	}
	if driver == "" {
		driver = "nat"
	}
	if driver != "nat" && driver != "isolated" && driver != "bridged" {
		return errs.Fail(errs.ExitUsage, "invalid --driver %q (nat|isolated|bridged)", driver)
	}
	if outbound == "" {
		if driver == "isolated" {
			outbound = "none"
		} else if len(outAllow) > 0 {
			outbound = "restricted"
		} else {
			outbound = "none" // deny-by-default; --outbound nat opens egress explicitly
		}
	}
	if outbound != "nat" && outbound != "none" && outbound != "restricted" {
		return errs.Fail(errs.ExitUsage, "invalid --outbound %q (nat|none|restricted)", outbound)
	}
	if inbound == "" {
		inbound = "deny"
	}
	if inbound != "deny" && inbound != "allow" {
		return errs.Fail(errs.ExitUsage, "invalid --inbound %q (deny|allow)", inbound)
	}
	if bridge == "" {
		bridge = bridgeNameFor(name)
	}
	if gw := net.ParseIP(gateway); gw == nil {
		return errs.Fail(errs.ExitUsage, "invalid --gateway %q", gateway)
	} else if _, ipnet, perr := net.ParseCIDR(normal); perr != nil || !ipnet.Contains(gw) {
		return errs.Fail(errs.ExitUsage, "gateway %s is not inside subnet %s", gateway, normal)
	}
	if mtu != 0 && (mtu < 68 || mtu > 65535) {
		return errs.Fail(errs.ExitUsage, "invalid --mtu %d (68..65535)", mtu)
	}
	for _, d := range dns {
		if net.ParseIP(d) == nil {
			return errs.Fail(errs.ExitUsage, "invalid --dns %q", d)
		}
	}
	for _, other := range List() {
		if other.Name != name && subnetsOverlap(normal, other.Subnet) {
			return errs.Fail(errs.ExitFailed, "subnet %s overlaps network %s (%s)", normal, other.Name, other.Subnet)
		}
	}
	n := &Network{
		Name:             name,
		Driver:           driver,
		Subnet:           normal,
		Gateway:          gateway,
		Mode:             "bridge",
		Bridge:           bridge,
		MTU:              mtu,
		DNS:              dns,
		NATDisabled:      outbound == "none",
		IsolateLocalhost: !allowLocalhost,
		Outbound:         outbound,
		OutboundAllow:    outAllow,
		OutboundDeny:     outDeny,
		InboundDefault:   inbound,
		InboundAllow:     inAllow,
		Created:          util.NowStamp(),
	}
	if _, err := BuildNetPolicyScript(n); err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		if err := HostSetup(n); err != nil {
			return err
		}
	}
	if err := Save(n); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	stateEvent("network", name, "create", n.Subnet)
	util.Outf("%s", name)
	return nil
}

func listNetworks(args []string) error {
	var lf cli.ListFlags
	fs := cli.NewFlags()
	cli.AddListFlags(fs, &lf)
	args, err := fs.Parse(args, cli.UsageNetworkLs)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "network ls takes no arguments")
	}
	var rows []map[string]any
	for _, n := range List() {
		drv := n.Driver
		if drv == "" {
			drv = n.Mode
		}
		rows = append(rows, map[string]any{
			"ID": util.ShortID(n.ID), "FullID": n.ID, "Name": n.Name, "Driver": drv, "Subnet": n.Subnet, "Gateway": n.Gateway,
			"Bridge": n.Bridge, "Outbound": EffectiveOutbound(n), "Inbound": EffectiveInboundDefault(n),
			"LocalhostIso": EffectiveIsolateLocalhost(n), "Members": len(n.Members),
		})
	}
	cols := []cli.Column{
		{Key: "ID", Header: "ID"}, {Key: "Name", Header: "NAME"}, {Key: "Driver", Header: "DRIVER"}, {Key: "Subnet", Header: "SUBNET"},
		{Key: "Bridge", Header: "BRIDGE"}, {Key: "Outbound", Header: "OUTBOUND"}, {Key: "Inbound", Header: "INBOUND"},
		{Key: "LocalhostIso", Header: "ISOLATE-LOCALHOST"}, {Key: "Members", Header: "MEMBERS"},
	}
	return cli.RenderRows(rows, cols, lf, "FullID")
}

func inspectNetwork(args []string, h Hooks) error {
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageNetworkInspect)
	}
	n, err := Load(args[0])
	if err != nil {
		return err
	}
	members := []map[string]any{}
	for _, v := range vmsOf(h) {
		if v.Network == n.Name {
			members = append(members, map[string]any{"Name": v.Name, "IP": v.IP, "State": v.State})
		}
	}
	return cli.InspectObjects([]any{struct {
		*Network
		MemberDetail []map[string]any `json:"MemberDetail"`
	}{n, members}}, "")
}

func connectNetwork(verb string, args []string, h Hooks) error {
	if len(args) != 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageNetwork7Af6, verb)
	}
	if h.Connect == nil {
		return errs.Fail(errs.ExitHost, "network %s needs the VM package hooks", verb)
	}
	n, err := Load(args[0])
	if err != nil {
		return err
	}
	return h.Connect(n.Name, args[1], verb == "connect")
}

func removeNetwork(args []string, h Hooks) error {
	var force bool
	fs := cli.NewFlags()
	fs.Bool("f,force", &force)
	args, err := fs.Parse(args, cli.UsageNetworkRmE5Eb)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageNetworkRm)
	}
	// Every network attempted (network ls -q | xargs network rm -f);
	// first error returned at the end.
	var firstErr error
	seen := map[string]bool{}
	for _, name := range args {
		key := name
		if n, err := Load(name); err == nil {
			key = n.Name
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if err := removeOneNetwork(name, force, h); err != nil {
			util.Outf("network rm: %v", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func removeOneNetwork(name string, force bool, h Hooks) error {
	n, err := Load(name)
	if err != nil {
		return err
	}
	for _, v := range vmsOf(h) {
		if v.Network == n.Name {
			return errs.Fail(errs.ExitFailed, "network %s still has member %s; disconnect or rm it first", n.Name, v.Name)
		}
	}
	if err := util.Confirm(force, "remove network "+n.Name); err != nil {
		return err
	}
	if err := RemoveNetworkHostResources(n); err != nil {
		return err
	}
	if err := os.Remove(state.StatePath("networks", n.Name+".json")); err != nil && !os.IsNotExist(err) {
		return errs.Fail(errs.ExitFailed, "remove network metadata: %v", err)
	}
	stateEvent("network", n.Name, "rm", "")
	util.Outf("%s", n.Name)
	return nil
}

func updateNetwork(args []string, h Hooks) error {
	var subnet string
	fs := cli.NewFlags()
	fs.Str("subnet", &subnet)
	args, err := fs.Parse(args, cli.UsageNetworkUpdate)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageNetworkUpdate)
	}
	n, err := Load(args[0])
	if err != nil {
		return err
	}
	if subnet == "" || subnet == n.Subnet {
		util.Outf("%s", n.Name)
		return nil
	}
	for _, v := range vmsOf(h) {
		if v.Network == n.Name {
			return errs.Fail(errs.ExitFailed, "disconnect vm %s before changing network %s subnet", v.Name, n.Name)
		}
	}
	if len(n.IPReservations) > 0 {
		return errs.Fail(errs.ExitFailed, "release reserved IPs before changing network %s subnet", n.Name)
	}
	newSubnet, newGateway, err := SubnetConfig(subnet)
	if err != nil {
		return err
	}
	for _, other := range List() {
		if other.Name == n.Name {
			continue
		}
		overlaps, err := SubnetsOverlap(newSubnet, other.Subnet)
		if err != nil {
			return err
		}
		if overlaps {
			return errs.Fail(errs.ExitFailed, "subnet %s overlaps network %s (%s)", newSubnet, other.Name, other.Subnet)
		}
	}
	old := *n
	updated := *n
	updated.Subnet, updated.Gateway = newSubnet, newGateway
	rollback := func(cause error) error {
		var rollbackErr error
		if err := RemoveSubnetRules(updated.Subnet); err != nil {
			rollbackErr = joinErr(rollbackErr, err)
		}
		if linkExists(updated.Bridge) {
			out, err := util.RunToolOut("ip", "-o", "addr", "show", "dev", updated.Bridge)
			if err != nil {
				rollbackErr = joinErr(rollbackErr, err)
			} else if strings.Contains(out, updated.Gateway+"/") {
				_, prefix, _ := strings.Cut(updated.Subnet, "/")
				if err := util.RunTool("ip", "addr", "del", updated.Gateway+"/"+prefix, "dev", updated.Bridge); err != nil {
					rollbackErr = joinErr(rollbackErr, err)
				}
			}
		}
		if err := HostSetup(&old); err != nil {
			rollbackErr = joinErr(rollbackErr, err)
		}
		if rollbackErr != nil {
			return errs.Fail(errs.ExitFailed, "%v; rollback also failed: %v", cause, rollbackErr)
		}
		return cause
	}
	if err := HostSetup(&updated); err != nil {
		return rollback(err)
	}
	if err := ApplyFirewall(&updated); err != nil {
		return rollback(err)
	}
	if err := RemoveSubnetRules(old.Subnet); err != nil {
		return rollback(err)
	}
	if linkExists(old.Bridge) {
		out, err := util.RunToolOut("ip", "-o", "addr", "show", "dev", old.Bridge)
		if err != nil {
			return rollback(err)
		}
		_, prefix, _ := strings.Cut(old.Subnet, "/")
		if strings.Contains(out, old.Gateway+"/"+prefix) {
			if err := util.RunTool("ip", "addr", "del", old.Gateway+"/"+prefix, "dev", old.Bridge); err != nil {
				return rollback(err)
			}
		}
	}
	if err := Save(&updated); err != nil {
		return rollback(errs.Fail(errs.ExitFailed, "save network: %v", err))
	}
	*n = updated
	util.Outf("%s", n.Name)
	return nil
}

func pruneNetworks(h Hooks) error {
	count := 0
	for _, n := range List() {
		if n.Name == errs.DefaultNetworkName {
			continue
		}
		hasVM := false
		for _, v := range vmsOf(h) {
			if v.Network == n.Name {
				hasVM = true
				break
			}
		}
		if hasVM {
			continue
		}
		if err := RemoveNetworkHostResources(n); err != nil {
			return err
		}
		if err := os.Remove(state.StatePath("networks", n.Name+".json")); err != nil && !os.IsNotExist(err) {
			return errs.Fail(errs.ExitFailed, "remove network %s metadata: %v", n.Name, err)
		}
		count++
	}
	util.Outf("removed %d networks", count)
	return nil
}

// vmsOf returns the VMs from the hooks, or nothing when no hook is set.
func vmsOf(h Hooks) []VMStatus {
	if h.VMs == nil {
		return nil
	}
	out := h.VMs()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func joinErr(a, b error) error {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	return errs.Fail(errs.ExitFailed, "%v; %v", a, b)
}

// dnsCmd implements koto network dns [NETWORK]: the name.koto records and
// upstream resolvers guests on the network receive.
func dnsCmd(args []string, h Hooks) error {
	if len(args) > 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageNetworkDns)
	}
	var nets []*Network
	if len(args) == 1 {
		n, err := Load(args[0])
		if err != nil {
			return err
		}
		nets = []*Network{n}
	} else {
		nets = List()
	}
	var vms []VMStatus
	if h.VMs != nil {
		vms = h.VMs()
	}
	for _, n := range nets {
		util.Outf("network %s subnet=%s gateway=%s dns=%s", n.Name, n.Subnet, n.Gateway, strings.Join(n.DNS, ","))
		for _, v := range vms {
			if v.Network == n.Name && v.IP != "" {
				util.Outf("%s.koto\t%s\t%s", v.Name, v.IP, v.State)
			}
		}
	}
	return nil
}

func subnetsOverlap(a, b string) bool {
	_, na, err1 := net.ParseCIDR(a)
	_, nb, err2 := net.ParseCIDR(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return na.Contains(nb.IP) || nb.Contains(na.IP)
}
