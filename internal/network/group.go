package network

import (
	"os"
	"sort"
	"strings"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
)

// Group implements koto network <verb>. Commands that need VM data use h.
func Group(rest []string, h Hooks) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto network <verb>")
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
	case "policy":
		return PolicyCmd(args)
	case "dns":
		return errs.NotBuilt("koto network dns", "Name resolution (name.koto) on a network.")
	case "-h", "--help", "help":
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown network command %q. Run koto help network.", verb)
}

func createNetwork(args []string) error {
	var subnet string
	fs := cli.NewFlags()
	fs.Str("subnet", &subnet)
	args, err := fs.Parse(args, "usage: koto network create [--subnet CIDR] NAME\n")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto network create [--subnet CIDR] NAME")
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
	normal, gateway, err := SubnetConfig(subnet)
	if err != nil {
		return err
	}
	n := &Network{
		Name: name, Subnet: normal, Gateway: gateway,
		Mode: "bridge", Bridge: bridgeNameFor(name), Created: util.NowStamp(),
	}
	if err := HostSetup(n); err != nil {
		return err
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
	args, err := fs.Parse(args, "usage: koto network ls\n")
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "network ls takes no arguments")
	}
	var rows []map[string]any
	for _, n := range List() {
		rows = append(rows, map[string]any{
			"Name": n.Name, "Subnet": n.Subnet, "Gateway": n.Gateway,
			"Mode": n.Mode, "Bridge": n.Bridge, "Members": len(n.Members),
		})
	}
	cols := []cli.Column{
		{Key: "Name", Header: "NAME"}, {Key: "Subnet", Header: "SUBNET"}, {Key: "Gateway", Header: "GATEWAY"},
		{Key: "Mode", Header: "MODE"}, {Key: "Bridge", Header: "BRIDGE"}, {Key: "Members", Header: "MEMBERS"},
	}
	return cli.RenderRows(rows, cols, lf, "Name")
}

func inspectNetwork(args []string, h Hooks) error {
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto network inspect NAME")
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
		return errs.Fail(errs.ExitUsage, "usage: koto network %s NETWORK VM", verb)
	}
	if h.Connect == nil {
		return errs.Fail(errs.ExitHost, "network %s needs the VM package hooks", verb)
	}
	if _, err := Load(args[0]); err != nil {
		return err
	}
	return h.Connect(args[0], args[1], verb == "connect")
}

func removeNetwork(args []string, h Hooks) error {
	var force bool
	fs := cli.NewFlags()
	fs.Bool("f,force", &force)
	args, err := fs.Parse(args, "usage: koto network rm [-f] NAME\n")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto network rm NAME")
	}
	n, err := Load(args[0])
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
	args, err := fs.Parse(args, "usage: koto network update NAME [--subnet CIDR]")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto network update NAME [--subnet CIDR]")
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
