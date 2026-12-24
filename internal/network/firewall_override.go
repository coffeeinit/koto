package network

// Host-operator mutable firewall allowlist (per VM, live).
//
// Model: the networking.firewall policy baked into the image is the
// baseline, captured on the VM record at create (Egress/EgressAllow/
// InboundAllow + BakedFirewall*). The host operator — and only the
// host operator, via `koto network firewall allow|mode|reset` on the
// host CLI — may store a versioned override on the VM record. The
// guest/AI has no path to it: there is no vsock op for firewall
// mutation (guestinit ops are exec/stats/top/cp/signal/grow-fs),
// compose/apply/node-agent go through the baked-policy check in
// vm run, and editing koto.yml/firecracker.yml after create changes
// nothing (the record, not the file, is read at start).
//
// Effective policy = override if present, else baked baseline.
//   - deny:      no traffic in or out. Stored allow lists are kept
//     in the override (so switching back to allowlist restores
//     them) but the effective lists are empty.
//   - allowlist: effective lists are the stored lists (may be
//     empty after removals; that is deny in effect, mode stays
//     allowlist until the operator changes it).
//   - allow-all: outbound open (explicit operator decision, needs
//     --allow-all); effective allow_out is empty because everything
//     is allowed, allow_in still applies. Stored allow_out entries
//     are kept and apply again if the mode returns to allowlist.
// Loopback/metadata/LAN protections in BuildVMFirewallScript apply
// in every mode, allow-all included.

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/coffeeinit/koto/internal/state"
)

// FirewallPolicyView is one firewall policy as shown to operators:
// {mode, allow_out, allow_in}. Lists are never nil in JSON.
type FirewallPolicyView struct {
	Mode     string   `json:"mode"`
	AllowOut []string `json:"allow_out"`
	AllowIn  []string `json:"allow_in"`
}

// FirewallOverride is the versioned host-operator override stored
// host-side on the VM record (vm.json, 0600). Version increments on
// every mutation of the override; reset deletes the override.
type FirewallOverride struct {
	Mode      string   `json:"mode"`
	AllowOut  []string `json:"allow_out"`
	AllowIn   []string `json:"allow_in"`
	Version   int      `json:"version"`
	UpdatedBy string   `json:"updated_by"`
	UpdatedAt string   `json:"updated_at"`
}

func nonNilStrings(in []string) []string {
	out := append([]string{}, in...)
	if out == nil {
		out = []string{}
	}
	return out
}

// Normalized returns the view with non-nil lists and a valid mode
// (empty/unknown mode reads as deny: fail closed).
func (v FirewallPolicyView) Normalized() FirewallPolicyView {
	switch v.Mode {
	case NetworkingDeny, NetworkingAllowlist, NetworkingAllowAll:
	default:
		v.Mode = NetworkingDeny
	}
	v.AllowOut = nonNilStrings(v.AllowOut)
	v.AllowIn = nonNilStrings(v.AllowIn)
	return v
}

// View returns the override's stored policy (lists as stored, even
// when the mode makes them ineffective).
func (o *FirewallOverride) View() FirewallPolicyView {
	if o == nil {
		return FirewallPolicyView{Mode: NetworkingDeny}.Normalized()
	}
	return FirewallPolicyView{Mode: o.Mode, AllowOut: o.AllowOut, AllowIn: o.AllowIn}.Normalized()
}

// EffectiveFirewallView resolves baked baseline + optional host
// override into the policy actually enforced (see file comment for
// deny/allow-all list handling).
func EffectiveFirewallView(baked FirewallPolicyView, override *FirewallOverride) FirewallPolicyView {
	if override == nil {
		return baked.Normalized()
	}
	v := override.View()
	switch v.Mode {
	case NetworkingDeny:
		v.AllowOut, v.AllowIn = []string{}, []string{}
	case NetworkingAllowAll:
		v.AllowOut = []string{}
	}
	return v
}

// FirewallChangeAudit is one JSON line in $KOTO_HOME/firewall/audit.log.
// Old/New are the effective policies before/after the change.
type FirewallChangeAudit struct {
	Time   string             `json:"time"`
	Who    string             `json:"who"`
	VM     string             `json:"vm"`
	Action string             `json:"action"` // allow-add|allow-remove|mode|reset
	Old    FirewallPolicyView `json:"old"`
	New    FirewallPolicyView `json:"new"`
}

// FirewallAuditLogPath is the host-operator change audit log.
func FirewallAuditLogPath() string {
	return state.StatePath("firewall", "audit.log")
}

// AppendFirewallChangeAudit appends one change entry (0600 file in a
// 0700 dir). A failure is returned so the caller can roll the change
// back: an unaudited firewall change must not stand.
func AppendFirewallChangeAudit(e FirewallChangeAudit) error {
	path := FirewallAuditLogPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	// Tighten a pre-existing loose file too.
	_ = f.Chmod(0o600)
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	return err
}
