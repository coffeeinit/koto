package vm

// Host-operator mutable firewall allowlist, per VM, live:
//
//	koto network firewall allow add|remove|list VM [ENTRY] [--in] [--json]
//	koto network firewall mode VM deny|allowlist|allow-all [--allow-all] [--json]
//	koto network firewall reset VM [--json]
//	(short aliases: koto network allow|mode|reset ...)
//
// The image's baked networking.firewall is the baseline (captured on
// the record at create). These host CLI commands are the only way to
// mutate a live VM's policy: the override is stored host-side on the
// VM record (0600), reapplied immediately when the VM is running
// (per-VM nft chain + DNS-filter config via network.ApplyVMFirewall),
// survives restart (supervisor start enforces effective =
// override ?? baked), and every change is audited to
// $KOTO_HOME/firewall/audit.log (0600 JSON lines, readable via
// `koto network audit --json` as decision=change).
//
// Guest/AI cannot mutate: no vsock op exists for it, compose/apply/
// node-agent create through the baked-policy check in run.go, and
// editing koto.yml/firecracker.yml after create has zero effect
// because start reads the record, never the file.

import (
	"encoding/json"
	"fmt"
	"os"
	osuser "os/user"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/util"
)

const (
	usageFirewallAllow = cli.UsageNetworkFirewallAllow
	usageFirewallMode  = cli.UsageNetworkFirewallMode
	usageFirewallReset = cli.UsageNetworkFirewallReset
)

// CaptureBakedFirewall records the baked baseline once, from the
// record's Egress fields (which the override never touches).
func (v *KotoVM) CaptureBakedFirewall() {
	if v.BakedFirewallMode != "" {
		return
	}
	v.BakedFirewallMode = network.ModeFor(v.Egress, v.EgressAllow, v.InboundAllow)
	v.BakedFirewallAllowOut = append([]string{}, v.EgressAllow...)
	v.BakedFirewallAllowIn = append([]string{}, v.InboundAllow...)
}

// BakedFirewall is the image baseline policy.
func (v *KotoVM) BakedFirewall() network.FirewallPolicyView {
	if v.BakedFirewallMode == "" {
		// Pre-override record not yet re-saved: derive, don't mutate.
		return network.FirewallPolicyView{
			Mode:     network.ModeFor(v.Egress, v.EgressAllow, v.InboundAllow),
			AllowOut: v.EgressAllow, AllowIn: v.InboundAllow,
		}.Normalized()
	}
	return network.FirewallPolicyView{
		Mode: v.BakedFirewallMode, AllowOut: v.BakedFirewallAllowOut,
		AllowIn: v.BakedFirewallAllowIn,
	}.Normalized()
}

// EffectiveFirewall is the policy actually enforced: host override
// if present, else the baked baseline.
func (v *KotoVM) EffectiveFirewall() network.FirewallPolicyView {
	return network.EffectiveFirewallView(v.BakedFirewall(), v.FirewallOverride)
}

// NetworkingView is the additive inspect/ps JSON shape:
// networking:{baked,host_override,effective}.
type NetworkingView struct {
	Baked        network.FirewallPolicyView `json:"baked"`
	HostOverride *network.FirewallOverride  `json:"host_override"`
	Effective    network.FirewallPolicyView `json:"effective"`
}

// NetworkingViewOf builds the inspect/ps networking object.
func (v *KotoVM) NetworkingViewOf() NetworkingView {
	return NetworkingView{
		Baked: v.BakedFirewall(), HostOverride: v.FirewallOverride,
		Effective: v.EffectiveFirewall(),
	}
}

// VMFirewallPolicyFor builds the nft/DNS policy for the effective
// firewall. With an override, the override alone decides (network
// record allows must not widen past it, deny really denies); without
// one, the historical merge of network + baked record allows stands.
func VMFirewallPolicyFor(v *KotoVM, n *network.Network) network.VMFirewallPolicy {
	iso := true
	if v.IsolateLocalhost != nil {
		iso = *v.IsolateLocalhost
	}
	pol := network.VMFirewallPolicy{
		VMName: v.Name, GuestIP: v.IP, DenyOut: v.EgressDeny,
		IsolateLocalhost: iso,
	}
	if n != nil {
		pol.Gateway, pol.Bridge = n.Gateway, n.Bridge
	}
	if v.FirewallOverride != nil {
		eff := v.EffectiveFirewall()
		pol.AllowOut, pol.AllowIn = eff.AllowOut, eff.AllowIn
		pol.InboundDefault = "deny"
		switch eff.Mode {
		case network.NetworkingAllowAll:
			pol.Outbound = "nat"
		case network.NetworkingAllowlist:
			if len(eff.AllowOut) > 0 {
				pol.Outbound = "restricted"
			} else {
				pol.Outbound = "none"
			}
		default:
			pol.Outbound = "none"
		}
		return pol
	}
	pol.Outbound = v.Egress
	pol.AllowOut = append([]string{}, v.EgressAllow...)
	pol.AllowIn = append([]string{}, v.InboundAllow...)
	pol.InboundDefault = network.EffectiveInboundDefault(n)
	if n != nil {
		pol.AllowOut = append(append([]string{}, n.OutboundAllow...), pol.AllowOut...)
		pol.AllowIn = append(append([]string{}, n.InboundAllow...), pol.AllowIn...)
		if pol.Outbound == "" {
			pol.Outbound = network.EffectiveOutbound(n)
		}
	}
	return pol
}

// applyVMFirewall is injectable for tests (no root/nft there).
var applyVMFirewall = network.ApplyVMFirewall

// firewallOperator names the host operator for updated_by/audit:
// the sudo invoker when elevated, else the OS user.
var firewallOperator = func() string {
	if u := os.Getenv("SUDO_USER"); u != "" {
		return u
	}
	if u, err := osuser.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	return "uid:" + strconv.Itoa(os.Getuid())
}

// FirewallOverrideCmd implements network firewall allow|mode|reset.
// rest[0] is the verb.
func FirewallOverrideCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "%s\n%s\n%s", usageFirewallAllow, usageFirewallMode, usageFirewallReset)
	}
	switch rest[0] {
	case "allow":
		return firewallAllowCmd(rest[1:])
	case "mode":
		return firewallModeCmd(rest[1:])
	case "reset":
		return firewallResetCmd(rest[1:])
	}
	return errs.Fail(errs.ExitUsage, "unknown network firewall command %q (allow|mode|reset, or ls|add|rm NETWORK)", rest[0])
}

type firewallFlags struct {
	in, allowAll, asJSON bool
}

func parseFirewallFlags(args []string, usage string) ([]string, firewallFlags, error) {
	var f firewallFlags
	fs := cli.NewFlags()
	fs.Bool("in", &f.in)
	fs.Bool("allow-all", &f.allowAll)
	fs.Bool("json", &f.asJSON)
	pos, err := fs.Parse(args, usage)
	return pos, f, err
}

func firewallAllowCmd(args []string) error {
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, usageFirewallAllow)
	}
	verb := args[0]
	if verb != "add" && verb != "remove" && verb != "rm" && verb != "list" && verb != "ls" {
		return errs.Fail(errs.ExitUsage, usageFirewallAllow)
	}
	pos, f, err := parseFirewallFlags(args[1:], usageFirewallAllow)
	if err != nil {
		return err
	}
	if verb == "list" || verb == "ls" {
		if len(pos) != 1 {
			return errs.Fail(errs.ExitUsage, usageFirewallAllow)
		}
		v, err := Load(pos[0])
		if err != nil {
			return err
		}
		return printFirewall(v, f.asJSON, "")
	}
	if len(pos) != 2 {
		return errs.Fail(errs.ExitUsage, usageFirewallAllow)
	}
	vmName, entry := pos[0], pos[1]
	if _, err := network.ValidateAllowEntries([]string{entry}); err != nil {
		return err
	}
	dir := "allow_out"
	if f.in {
		dir = "allow_in"
	}
	action := "allow-add"
	if verb == "remove" || verb == "rm" {
		action = "allow-remove"
	}
	return mutateFirewall(vmName, action, f.asJSON, func(v *KotoVM) (bool, string, error) {
		ov := seedOverride(v)
		list := &ov.AllowOut
		if f.in {
			list = &ov.AllowIn
		}
		if action == "allow-add" {
			for _, e := range *list {
				if e == entry {
					return false, fmt.Sprintf("%s already in %s for vm %s (no change)", entry, dir, vmName), nil
				}
			}
			*list = append(*list, entry)
			if ov.Mode == network.NetworkingDeny {
				// Adding an allow to a deny VM opens exactly that:
				// deny -> allowlist.
				ov.Mode = network.NetworkingAllowlist
			}
		} else {
			found := false
			kept := (*list)[:0]
			for _, e := range *list {
				if e == entry {
					found = true
					continue
				}
				kept = append(kept, e)
			}
			*list = kept
			if !found {
				return false, "", errs.NotFound(dir+" entry", entry)
			}
		}
		v.FirewallOverride = ov
		return true, "", nil
	})
}

func firewallModeCmd(args []string) error {
	pos, f, err := parseFirewallFlags(args, usageFirewallMode)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return errs.Fail(errs.ExitUsage, usageFirewallMode)
	}
	vmName, mode := pos[0], strings.ToLower(pos[1])
	switch mode {
	case network.NetworkingDeny, network.NetworkingAllowlist:
	case network.NetworkingAllowAll:
		if !f.allowAll {
			return errs.Fail(errs.ExitUsage,
				"mode allow-all opens all outbound for vm %s; re-run with --allow-all if that is really intended", vmName)
		}
	default:
		return errs.Fail(errs.ExitUsage, "invalid firewall mode %q (deny|allowlist|allow-all)", pos[1])
	}
	return mutateFirewall(vmName, "mode", f.asJSON, func(v *KotoVM) (bool, string, error) {
		ov := seedOverride(v)
		if v.FirewallOverride != nil && ov.Mode == mode {
			return false, fmt.Sprintf("vm %s firewall mode already %s (no change)", vmName, mode), nil
		}
		ov.Mode = mode
		v.FirewallOverride = ov
		if mode == network.NetworkingAllowAll {
			util.Logf("WARNING: vm %s firewall mode allow-all: outbound OPEN to everything (except loopback/metadata/LAN protections). This is the host operator's explicit decision; audit-logged. Reset with: koto network firewall reset %s", vmName, vmName)
		}
		return true, "", nil
	})
}

func firewallResetCmd(args []string) error {
	pos, f, err := parseFirewallFlags(args, usageFirewallReset)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errs.Fail(errs.ExitUsage, usageFirewallReset)
	}
	return mutateFirewall(pos[0], "reset", f.asJSON, func(v *KotoVM) (bool, string, error) {
		if v.FirewallOverride == nil {
			return false, fmt.Sprintf("vm %s has no host firewall override; baked baseline already effective (no change)", pos[0]), nil
		}
		v.FirewallOverride = nil
		return true, "", nil
	})
}

// seedOverride starts a mutation from the current override, or from
// the baked baseline when there is none yet. Stored lists are kept
// across deny/allow-all so returning to allowlist restores them.
func seedOverride(v *KotoVM) *network.FirewallOverride {
	if v.FirewallOverride != nil {
		ov := *v.FirewallOverride
		ov.AllowOut = append([]string{}, ov.AllowOut...)
		ov.AllowIn = append([]string{}, ov.AllowIn...)
		return &ov
	}
	baked := v.BakedFirewall()
	return &network.FirewallOverride{
		Mode: baked.Mode, AllowOut: baked.AllowOut, AllowIn: baked.AllowIn,
	}
}

// mutateFirewall is the one mutation path: lock, load, capture
// baseline, apply the edit, stamp version/who/when, save, reapply
// live if running, audit. Any failure after save rolls the record
// back (and best-effort reapplies the old policy): a change that
// could not be enforced or audited does not stand. edit returns
// changed=false for a no-op (note printed, no version bump, no audit).
func mutateFirewall(vmName, action string, asJSON bool, edit func(v *KotoVM) (bool, string, error)) error {
	unlock, err := LockVM(vmName)
	if err != nil {
		return err
	}
	defer unlock()
	v, err := Load(vmName)
	if err != nil {
		return err
	}
	v.CaptureBakedFirewall()
	old, err := cloneVM(v)
	if err != nil {
		return err
	}
	oldEffective := v.EffectiveFirewall()
	changed, note, err := edit(v)
	if err != nil {
		return err
	}
	if !changed {
		if asJSON {
			return printFirewall(v, true, "")
		}
		util.Outf("%s", note)
		return nil
	}
	if v.FirewallOverride != nil {
		if _, err := network.ValidateAllowEntries(
			append(append([]string{}, v.FirewallOverride.AllowOut...), v.FirewallOverride.AllowIn...)); err != nil {
			return err
		}
		version := 1
		if old.FirewallOverride != nil {
			version = old.FirewallOverride.Version + 1
		}
		v.FirewallOverride.Version = version
		v.FirewallOverride.UpdatedBy = firewallOperator()
		v.FirewallOverride.UpdatedAt = util.NowStamp()
		if v.FirewallOverride.AllowOut == nil {
			v.FirewallOverride.AllowOut = []string{}
		}
		if v.FirewallOverride.AllowIn == nil {
			v.FirewallOverride.AllowIn = []string{}
		}
	}
	running := v.State == "running" || v.State == "paused"
	var pol *network.VMFirewallPolicy
	if running && v.Network != "" && v.Network != "none" {
		n, err := network.Load(v.Network)
		if err != nil {
			return err
		}
		p := VMFirewallPolicyFor(v, n)
		pol = &p
	}
	if err := Save(v); err != nil {
		return errs.Fail(errs.ExitFailed, "save vm %s firewall override: %v", vmName, err)
	}
	rollback := func(cause error) error {
		_ = Save(old)
		if running && old.Network != "" && old.Network != "none" {
			if n, lerr := network.Load(old.Network); lerr == nil {
				_ = applyVMFirewall(VMFirewallPolicyFor(old, n))
			}
		}
		return errs.Fail(errs.ExitFailed,
			"firewall change for vm %s rolled back: %v", vmName, cause)
	}
	if pol != nil {
		// Rebuilds the per-VM nft chain and rewrites the DNS-filter
		// config, so the change is live immediately.
		if err := applyVMFirewall(*pol); err != nil {
			return rollback(err)
		}
	}
	who := firewallOperator()
	if err := network.AppendFirewallChangeAudit(network.FirewallChangeAudit{
		Time: util.NowStamp(), Who: who, VM: vmName, Action: action,
		Old: oldEffective, New: v.EffectiveFirewall(),
	}); err != nil {
		return rollback(fmt.Errorf("audit log: %w", err))
	}
	stateEvent("vm", vmName, "firewall-"+action, who)
	return printFirewall(v, asJSON, action)
}

func printFirewall(v *KotoVM, asJSON bool, action string) error {
	view := v.NetworkingViewOf()
	if asJSON {
		out := struct {
			VM string `json:"vm"`
			NetworkingView
		}{v.Name, view}
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	if action != "" {
		util.Outf("vm %s firewall %s: %s", v.Name, action,
			network.NetworkingSummary(view.Effective.Mode, view.Effective.AllowOut, view.Effective.AllowIn))
	}
	util.Outf("vm %s baked:     %s", v.Name,
		network.NetworkingSummary(view.Baked.Mode, view.Baked.AllowOut, view.Baked.AllowIn))
	if view.HostOverride == nil {
		util.Outf("vm %s override:  none (baked baseline effective)", v.Name)
	} else {
		ov := view.HostOverride
		util.Outf("vm %s override:  mode=%s allow_out=%s allow_in=%s version=%d updated_by=%s updated_at=%s",
			v.Name, ov.Mode, joinOrNone(ov.AllowOut), joinOrNone(ov.AllowIn),
			ov.Version, ov.UpdatedBy, ov.UpdatedAt)
		if ov.Mode == network.NetworkingDeny && (len(ov.AllowOut) > 0 || len(ov.AllowIn) > 0) {
			util.Outf("vm %s note:      mode deny keeps the stored lists but effective allows are empty (no traffic)", v.Name)
		}
	}
	util.Outf("vm %s effective: %s", v.Name,
		network.NetworkingSummary(view.Effective.Mode, view.Effective.AllowOut, view.Effective.AllowIn))
	return nil
}

func joinOrNone(v []string) string {
	if len(v) == 0 {
		return "none"
	}
	return strings.Join(v, ",")
}
