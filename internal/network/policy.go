package network

import (
	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// PolicyCmd implements koto network policy ls|create|update|rm|rule|attach|detach.
func PolicyCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto network policy <ls|create|update|rm|rule|attach|detach>")
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls":
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto network policy ls")
		}
		var rows []map[string]any
		for _, policy := range ListPolicies() {
			var attached []string
			for _, n := range List() {
				if n.Policy == policy.Name {
					attached = append(attached, n.Name)
				}
			}
			rows = append(rows, map[string]any{
				"Name": policy.Name, "Default": policy.Default,
				"Networks": joinComma(attached), "Rules": len(policy.Rules),
			})
		}
		return cli.RenderRows(rows, []cli.Column{
			{Key: "Name", Header: "NAME"}, {Key: "Default", Header: "DEFAULT"},
			{Key: "Networks", Header: "NETWORKS"}, {Key: "Rules", Header: "RULES"},
		}, cli.ListFlags{}, "Name")
	case "create":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto network policy create NAME")
		}
		if err := util.ValidName("network policy", args[0]); err != nil {
			return err
		}
		if _, err := LoadPolicy(args[0]); err == nil {
			return errs.Fail(errs.ExitFailed, "network policy %q already exists", args[0])
		}
		policy := &Policy{Name: args[0], Default: "deny", Created: util.NowStamp()}
		if err := SavePolicy(policy); err != nil {
			return err
		}
		util.Outf("%s", policy.Name)
		return nil
	case "update":
		var defaultAction string
		fs := cli.NewFlags()
		fs.Str("default", &defaultAction)
		args, err := fs.Parse(args, "usage: koto network policy update NAME --default allow|deny")
		if err != nil {
			return err
		}
		if len(args) != 1 || (defaultAction != "allow" && defaultAction != "deny") {
			return errs.Fail(errs.ExitUsage, "usage: koto network policy update NAME --default allow|deny")
		}
		policy, err := LoadPolicy(args[0])
		if err != nil {
			return err
		}
		old := *policy
		policy.Default = defaultAction
		if err := saveNetworkPolicyAndRefresh(policy, &old); err != nil {
			return err
		}
		util.Outf("%s", policy.Name)
		return nil
	case "rm":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto network policy rm NAME")
		}
		if _, err := LoadPolicy(args[0]); err != nil {
			return err
		}
		for _, n := range List() {
			if n.Policy == args[0] {
				return errs.Fail(errs.ExitFailed, "detach network %s before removing policy %s", n.Name, args[0])
			}
		}
		if err := RemovePolicyFile(args[0]); err != nil {
			return errs.Fail(errs.ExitFailed, "remove network policy: %v", err)
		}
		util.Outf("%s", args[0])
		return nil
	case "attach", "detach":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto network policy %s POLICY NETWORK", verb)
		}
		policy, err := LoadPolicy(args[0])
		if err != nil {
			return err
		}
		n, err := Load(args[1])
		if err != nil {
			return err
		}
		old := *n
		if verb == "attach" {
			if n.Policy != "" {
				return errs.Fail(errs.ExitFailed, "network %s already has policy %s", n.Name, n.Policy)
			}
			n.Policy = policy.Name
		} else {
			if n.Policy != policy.Name {
				return errs.Fail(errs.ExitFailed, "policy %s is not attached to network %s", policy.Name, n.Name)
			}
			n.Policy = ""
		}
		if err := ApplyFirewall(n); err != nil {
			return err
		}
		if err := Save(n); err != nil {
			if rollbackErr := ApplyFirewall(&old); rollbackErr != nil {
				return errs.Fail(errs.ExitFailed, "save network policy attachment: %v; rollback failed: %v", err, rollbackErr)
			}
			return errs.Fail(errs.ExitFailed, "save network policy attachment: %v", err)
		}
		util.Outf("%s", policy.Name)
		return nil
	case "rule":
		return policyRuleCmd(args)
	default:
		return errs.Fail(errs.ExitUsage, "unknown network policy command %q", verb)
	}
}

func policyRuleCmd(args []string) error {
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto network policy rule <ls|add|rm> POLICY [RULE]")
	}
	verb, args := args[0], args[1:]
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto network policy rule %s POLICY [RULE]", verb)
	}
	policy, err := LoadPolicy(args[0])
	if err != nil {
		return err
	}
	switch verb {
	case "ls":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto network policy rule ls POLICY")
		}
		var rows []map[string]any
		for _, rule := range policy.Rules {
			source := rule.Source
			if source == "" {
				source = "network subnet"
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
	case "add":
		if len(args) < 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto network policy rule add POLICY '<RULE>'")
		}
		rule, err := ParseFirewallRule(joinSpace(args[1:]), "0.0.0.0/0")
		if err != nil {
			return err
		}
		for _, existing := range policy.Rules {
			if existing.Action == rule.Action && existing.Protocol == rule.Protocol &&
				existing.Port == rule.Port && existing.Source == rule.Source {
				return errs.Fail(errs.ExitFailed, "equivalent policy rule already exists as %s", existing.ID)
			}
		}
		old := *policy
		rule.ID = util.RandSuffix(8)
		policy.Rules = append(policy.Rules, rule)
		if err := saveNetworkPolicyAndRefresh(policy, &old); err != nil {
			return err
		}
		util.Outf("%s", rule.ID)
		return nil
	case "rm":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto network policy rule rm POLICY RULE-ID")
		}
		old := *policy
		found := false
		rules := make([]FirewallRule, 0, len(policy.Rules))
		for _, rule := range policy.Rules {
			if rule.ID == args[1] {
				found = true
				continue
			}
			rules = append(rules, rule)
		}
		if !found {
			return errs.NotFound("network policy rule", args[1])
		}
		policy.Rules = rules
		if err := saveNetworkPolicyAndRefresh(policy, &old); err != nil {
			return err
		}
		util.Outf("%s", args[1])
		return nil
	default:
		return errs.Fail(errs.ExitUsage, "unknown network policy rule command %q", verb)
	}
}

// saveNetworkPolicyAndRefresh saves a policy and reapplies every network that uses it.
// On failure, it restores the old policy and firewall.
func saveNetworkPolicyAndRefresh(next, previous *Policy) error {
	if err := SavePolicy(next); err != nil {
		return err
	}
	for _, n := range List() {
		if n.Policy != next.Name {
			continue
		}
		if err := ApplyFirewall(n); err != nil {
			if rollbackErr := SavePolicy(previous); rollbackErr != nil {
				return errs.Fail(errs.ExitFailed, "apply network policy: %v; restore saved policy: %v", err, rollbackErr)
			}
			for _, rollbackNetwork := range List() {
				if rollbackNetwork.Policy == previous.Name {
					if restoreErr := ApplyFirewall(rollbackNetwork); restoreErr != nil {
						return errs.Fail(errs.ExitFailed, "apply network policy: %v; restore firewall: %v", err, restoreErr)
					}
				}
			}
			return err
		}
	}
	return nil
}

func joinComma(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ","
		}
		out += p
	}
	return out
}

func joinSpace(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += " "
		}
		out += p
	}
	return out
}
