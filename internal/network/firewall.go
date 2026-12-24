package network

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// ParseFirewallRule reads "allow|deny tcp|udp PORT [to DESTINATION-CIDR|from SOURCE-CIDR]".
// Spec form is egress "to"; "from" is kept for records written before v1 verification.
func ParseFirewallRule(raw, networkCIDR string) (FirewallRule, error) {
	fields := strings.Fields(raw)
	if len(fields) != 3 && len(fields) != 5 {
		return FirewallRule{}, errs.Fail(errs.ExitUsage, "rule syntax: allow|deny tcp|udp PORT [to DESTINATION-CIDR|from SOURCE-CIDR]")
	}
	rule := FirewallRule{Action: fields[0], Protocol: fields[1]}
	if rule.Action != "allow" && rule.Action != "deny" {
		return FirewallRule{}, errs.Fail(errs.ExitUsage, "firewall action must be allow or deny")
	}
	if rule.Protocol != "tcp" && rule.Protocol != "udp" {
		return FirewallRule{}, errs.Fail(errs.ExitUsage, "firewall protocol must be tcp or udp")
	}
	port, err := strconv.Atoi(fields[2])
	if err != nil || port < 1 || port > 65535 {
		return FirewallRule{}, errs.Fail(errs.ExitUsage, "invalid firewall port %q (want 1..65535)", fields[2])
	}
	rule.Port = port
	if len(fields) == 5 {
		if fields[3] != "from" && fields[3] != "to" {
			return FirewallRule{}, errs.Fail(errs.ExitUsage, "rule syntax: allow|deny tcp|udp PORT [to DESTINATION-CIDR|from SOURCE-CIDR]")
		}
		source, sourceNet, err := net.ParseCIDR(fields[4])
		if err != nil || source.To4() == nil {
			return FirewallRule{}, errs.Fail(errs.ExitUsage, "invalid source CIDR %q", fields[4])
		}
		_, network, err := net.ParseCIDR(networkCIDR)
		if err != nil {
			return FirewallRule{}, errs.Fail(errs.ExitFailed, "network has invalid subnet %q", networkCIDR)
		}
		if !network.Contains(sourceNet.IP) {
			return FirewallRule{}, errs.Fail(errs.ExitUsage, "source CIDR %s is outside network subnet %s", sourceNet, network)
		}
		last := make(net.IP, len(sourceNet.IP))
		copy(last, sourceNet.IP)
		for i := range last {
			last[i] |= ^sourceNet.Mask[i]
		}
		if !network.Contains(last) {
			return FirewallRule{}, errs.Fail(errs.ExitUsage, "source CIDR %s is not fully within network subnet %s", sourceNet, network)
		}
		if fields[3] == "to" {
			rule.Destination = sourceNet.String()
		} else {
			rule.Source = sourceNet.String()
		}
	}
	return rule, nil
}

func firewallChain(n *Network) string {
	return "kfw_" + strings.ReplaceAll(n.Name, ".", "_")
}

// effectiveFirewall returns the network rules plus the rules of the attached policy.
func effectiveFirewall(n *Network) ([]FirewallRule, string, error) {
	rules := append([]FirewallRule(nil), n.FirewallRules...)
	defaultAction := ""
	if n.Policy != "" {
		policy, err := LoadPolicy(n.Policy)
		if err != nil {
			return nil, "", err
		}
		if policy.Default != "allow" && policy.Default != "deny" {
			return nil, "", errs.Fail(errs.ExitFailed, "network policy %s has invalid default action %q", policy.Name, policy.Default)
		}
		defaultAction = policy.Default
		rules = append(rules, policy.Rules...)
	}
	return rules, defaultAction, nil
}

// firewallNftRule renders one egress rule: destination rules match ip daddr,
// legacy source rules match ip saddr, bare rules match the whole subnet.
func firewallNftRule(chain string, n *Network, rule FirewallRule, verdict string) string {
	if rule.Destination != "" {
		return fmt.Sprintf("add rule inet koto %s ip daddr %s %s dport %d %s comment \"koto-rule-%s\"",
			chain, rule.Destination, rule.Protocol, rule.Port, verdict, rule.ID)
	}
	source := rule.Source
	if source == "" {
		source = n.Subnet
	}
	return fmt.Sprintf("add rule inet koto %s ip saddr %s %s dport %d %s comment \"koto-rule-%s\"",
		chain, source, rule.Protocol, rule.Port, verdict, rule.ID)
}

// ApplyFirewall builds the firewall chain of a network from its rules and policy.
func ApplyFirewall(n *Network) error {
	rules, defaultAction, err := effectiveFirewall(n)
	if err != nil {
		return err
	}
	if len(rules) == 0 && defaultAction != "deny" {
		return RemoveFirewall(n)
	}
	for _, rule := range rules {
		spec := fmt.Sprintf("%s %s %d", rule.Action, rule.Protocol, rule.Port)
		if rule.Destination != "" {
			spec += " to " + rule.Destination
		} else if rule.Source != "" {
			spec += " from " + rule.Source
		}
		if _, err := ParseFirewallRule(spec, n.Subnet); err != nil {
			return err
		}
		if err := util.ValidName("firewall rule", rule.ID); err != nil {
			return err
		}
	}
	if err := HostSetup(n); err != nil {
		return err
	}
	if err := util.RequireRoot("network firewall"); err != nil {
		return err
	}
	chain := firewallChain(n)
	if _, err := util.RunToolOut("nft", "list", "chain", "inet", "koto", chain); err != nil {
		if !nftMissingObject(err) {
			return err
		}
		if err := util.RunTool("nft", "add", "chain", "inet", "koto", chain); err != nil {
			return err
		}
	}
	forward, err := util.RunToolOut("nft", "list", "chain", "inet", "koto", "forward")
	if err != nil {
		return err
	}
	comment := `"` + "koto-fw-" + n.Name + `"`
	if !strings.Contains(forward, "comment "+comment) {
		if err := util.RunTool("nft", "insert", "rule", "inet", "koto", "forward",
			"ip", "saddr", n.Subnet, "jump", chain, "comment", comment); err != nil {
			return err
		}
	}
	commands := []string{"flush chain inet koto " + chain}
	hasAllow := false
	for _, rule := range rules {
		if rule.Action == "allow" {
			hasAllow = true
			continue
		}
		commands = append(commands, firewallNftRule(chain, n, rule, "drop"))
	}
	commands = append(commands, "add rule inet koto "+chain+" ct state established,related accept")
	for _, rule := range rules {
		if rule.Action != "allow" {
			continue
		}
		commands = append(commands, firewallNftRule(chain, n, rule, "accept"))
	}
	if defaultAction == "deny" || (defaultAction == "" && hasAllow) {
		commands = append(commands, "add rule inet koto "+chain+" drop")
	}
	return util.RunToolIn(strings.Join(commands, "\n")+"\n", "nft", "-f", "-")
}

// RemoveFirewall deletes the firewall chain of a network when it exists.
func RemoveFirewall(n *Network) error {
	if err := util.RequireRoot("network firewall cleanup"); err != nil {
		return err
	}
	chain := firewallChain(n)
	forward, err := util.RunToolOut("nft", "-a", "list", "chain", "inet", "koto", "forward")
	if err != nil {
		if nftMissingObject(err) {
			return nil
		}
		return err
	}
	comment := `"` + "koto-fw-" + n.Name + `"`
	for _, line := range strings.Split(forward, "\n") {
		if strings.Contains(line, "comment "+comment) {
			if match := nftHandleRe.FindStringSubmatch(line); match != nil {
				if err := util.RunTool("nft", "delete", "rule", "inet", "koto", "forward", "handle", match[1]); err != nil {
					return err
				}
			}
		}
	}
	if _, err := util.RunToolOut("nft", "list", "chain", "inet", "koto", chain); err == nil {
		if err := util.RunTool("nft", "delete", "chain", "inet", "koto", chain); err != nil {
			return err
		}
	} else if !nftMissingObject(err) {
		return err
	}
	return nil
}

// FirewallCmd implements koto network firewall ls|add|rm NETWORK
// [RULE] (network rules) and, disambiguated by the first argument,
// the host-operator per-VM override commands:
//
//	koto network firewall allow add|remove|list VM [ENTRY] [--in] [--json]
//	koto network firewall mode VM deny|allowlist|allow-all [--allow-all] [--json]
//	koto network firewall reset VM [--json]
func FirewallCmd(rest []string, h Hooks) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageNetworkFirewall)
	}
	switch rest[0] {
	case "allow", "mode", "reset":
		if h.FirewallOverride == nil {
			return errs.Fail(errs.ExitHost, "network firewall %s needs the VM package hooks", rest[0])
		}
		return h.FirewallOverride(rest)
	}
	verb, args := rest[0], rest[1:]
	if verb == "ls" {
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageNetworkFirewallLs)
		}
		n, err := Load(args[0])
		if err != nil {
			return err
		}
		var rows []map[string]any
		for _, rule := range n.FirewallRules {
			source := rule.Source
			if source == "" {
				source = n.Subnet
			}
			rows = append(rows, map[string]any{
				"ID": rule.ID, "Action": rule.Action, "Protocol": rule.Protocol,
				"Port": rule.Port, "Source": source,
			})
		}
		return cli.RenderRows(rows, []cli.Column{
			{Key: "ID", Header: "ID"}, {Key: "Action", Header: "ACTION"}, {Key: "Protocol", Header: "PROTO"},
			{Key: "Port", Header: "PORT"}, {Key: "Source", Header: "SOURCE"},
		}, cli.ListFlags{}, "ID")
	}
	if verb != "add" && verb != "rm" {
		return errs.Fail(errs.ExitUsage, "unknown network firewall command %q", verb)
	}
	if (verb == "add" && len(args) < 2) || (verb == "rm" && len(args) != 2) {
		if verb == "add" {
			return errs.Fail(errs.ExitUsage, cli.UsageNetworkFirewallAdd)
		}
		return errs.Fail(errs.ExitUsage, cli.UsageNetworkFirewallRm)
	}
	n, err := Load(args[0])
	if err != nil {
		return err
	}
	old := *n
	if verb == "add" {
		rule, err := ParseFirewallRule(strings.Join(args[1:], " "), n.Subnet)
		if err != nil {
			return err
		}
		for _, existing := range n.FirewallRules {
			if existing.Action == rule.Action && existing.Protocol == rule.Protocol &&
				existing.Port == rule.Port && existing.Source == rule.Source && existing.Destination == rule.Destination {
				return errs.Fail(errs.ExitFailed, "equivalent firewall rule already exists as %s", existing.ID)
			}
		}
		rule.ID = util.RandSuffix(8)
		n.FirewallRules = append(n.FirewallRules, rule)
	} else {
		found := false
		rules := make([]FirewallRule, 0, len(n.FirewallRules))
		for _, rule := range n.FirewallRules {
			if rule.ID == args[1] {
				found = true
				continue
			}
			rules = append(rules, rule)
		}
		if !found {
			return errs.NotFound("firewall rule", args[1])
		}
		n.FirewallRules = rules
	}
	if err := ApplyFirewall(n); err != nil {
		return err
	}
	if err := Save(n); err != nil {
		rollbackErr := ApplyFirewall(&old)
		if rollbackErr != nil {
			return errs.Fail(errs.ExitFailed, "save network firewall rules: %v; rollback failed: %v", err, rollbackErr)
		}
		return errs.Fail(errs.ExitFailed, "save network firewall rules: %v", err)
	}
	detail := args[1]
	if verb == "add" {
		detail = n.FirewallRules[len(n.FirewallRules)-1].ID
	}
	stateEvent("network", n.Name, "firewall-"+verb, detail)
	util.Outf("%s", detail)
	return nil
}
