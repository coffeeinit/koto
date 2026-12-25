package network

import (
	"os"
	"sort"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Group implements koto network <verb>. Only ls|inspect|prune|
// firewall|audit are CLI surface (dispatch clear-errors the rest);
// connect|disconnect stay for koto vm network add|remove. Network
// CRUD (create/rm/update/group/policy/dns/tap/bridge/ip/nat/route)
// was removed: the default network is created on first run and
// guest reachability is baked networking.firewall.
func Group(rest []string, h Hooks) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageNetwork89Cf)
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls", "list":
		return listNetworks(args)
	case "inspect":
		return inspectNetwork(args, h)
	case "connect", "disconnect":
		return connectNetwork(verb, args, h)
	case "prune":
		return pruneNetworks(h)
	case "firewall":
		return FirewallCmd(args, h)
	case "audit":
		return AuditCmd(args)
	case "-h", "--help", "help":
		return nil
	case "create", "rm", "update", "group", "policy", "dns", "tap", "bridge", "ip", "nat", "route", "rate-limit", "allow", "mode", "reset":
		return errs.Fail(errs.ExitUsage, "network %s removed: only koto network ls|inspect|prune|firewall|audit; guest reachability is baked networking.firewall in firecracker.yml (edit + rebuild), default network is created on first run", verb)
	}
	return errs.Fail(errs.ExitUsage, "unknown network command %q. Run koto help network.", verb)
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
