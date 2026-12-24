package network

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// AuditEntry is one allowed/blocked egress attempt, dummie-style:
// every attempt visible, plus host-operator firewall changes.
// Sources: host DNS filter audit log (ALLOW/DENY dns), the firewall
// change log ($KOTO_HOME/firewall/audit.log, JSON lines,
// decision=change, kind=firewall), and packet-level nft denies from
// the host kernel log (koto-fw-deny-out/in via journalctl -k, else
// /var/log/kern.log|syslog; kind=packet). Kernel log may need root.
type AuditEntry struct {
	Time     string              `json:"time"`
	Decision string              `json:"decision"` // allow | deny | change
	Kind     string              `json:"kind"`     // dns | firewall
	VM       string              `json:"vm,omitempty"`
	Client   string              `json:"client,omitempty"`
	QName    string              `json:"qname,omitempty"`
	Src      string              `json:"src,omitempty"` // packet only
	Dst      string              `json:"dst,omitempty"` // packet only
	Proto    string              `json:"proto,omitempty"`
	Port     string              `json:"port,omitempty"`   // packet only: dst port
	Who      string              `json:"who,omitempty"`    // change only: host operator
	Action   string              `json:"action,omitempty"` // change only: allow-add|allow-remove|mode|reset
	Old      *FirewallPolicyView `json:"old,omitempty"`    // change only: effective before
	New      *FirewallPolicyView `json:"new,omitempty"`    // change only: effective after
	Raw      string              `json:"raw"`
}

func parseAuditLine(line string) (AuditEntry, bool) {
	parts := strings.Fields(line)
	if len(parts) < 3 {
		return AuditEntry{}, false
	}
	e := AuditEntry{Time: parts[0], Kind: parts[2], Raw: line}
	switch parts[1] {
	case "ALLOW":
		e.Decision = "allow"
	case "DENY":
		e.Decision = "deny"
	default:
		return AuditEntry{}, false
	}
	for _, p := range parts[3:] {
		k, v, ok := strings.Cut(p, "=")
		if !ok {
			continue
		}
		switch k {
		case "vm":
			e.VM = v
		case "client":
			e.Client = v
		case "qname":
			e.QName = v
		}
	}
	return e, true
}

// parseFirewallChangeLine reads one JSON line of audit.log.
func parseFirewallChangeLine(line string) (AuditEntry, bool) {
	var c FirewallChangeAudit
	if err := json.Unmarshal([]byte(line), &c); err != nil || c.VM == "" || c.Action == "" {
		return AuditEntry{}, false
	}
	old, newPol := c.Old.Normalized(), c.New.Normalized()
	return AuditEntry{
		Time: c.Time, Decision: "change", Kind: "firewall", VM: c.VM,
		Who: c.Who, Action: c.Action, Old: &old, New: &newPol, Raw: line,
	}, true
}

// parseKernelDenyLine parses one nft log line:
// "... koto-fw-deny-out <vm> IN=.. SRC=10.44.0.4 DST=169.254.169.254 PROTO=TCP DPT=80 ..."
func parseKernelDenyLine(line string) (AuditEntry, bool) {
	idx := strings.Index(line, "koto-fw-deny-")
	if idx < 0 {
		return AuditEntry{}, false
	}
	rest := strings.Fields(line[idx:])
	if len(rest) < 2 {
		return AuditEntry{}, false
	}
	e := AuditEntry{Decision: "deny", Kind: "packet", VM: rest[1], Raw: line}
	if f := strings.Fields(line); len(f) > 0 && strings.Contains(f[0], "T") {
		e.Time = f[0]
	}
	for _, tok := range rest[2:] {
		k, v, ok := strings.Cut(tok, "=")
		if !ok {
			continue
		}
		switch k {
		case "SRC":
			e.Src, e.Client = v, v
		case "DST":
			e.Dst = v
		case "PROTO":
			e.Proto = v
		case "DPT":
			e.Port = v
		}
	}
	return e, true
}

// readKernelDenyEntries pulls packet denies from journald kernel log,
// falling back to kern.log/syslog tails. Best-effort: no permission
// or no log = no packet entries (DNS/change entries still show).
func readKernelDenyEntries() []AuditEntry {
	parse := func(data string) []AuditEntry {
		var out []AuditEntry
		for _, line := range strings.Split(data, "\n") {
			if e, ok := parseKernelDenyLine(strings.TrimSpace(line)); ok {
				out = append(out, e)
			}
		}
		return out
	}
	// No --grep: it exits non-zero on no match and can filter after
	// -n on some systemd versions, hiding denies. Parse ourselves.
	if out, err := util.RunToolOut("journalctl", "-k", "--no-pager", "-n", "5000",
		"-o", "short-iso"); err == nil {
		if entries := parse(out); len(entries) > 0 {
			return entries
		}
	}
	if out, err := util.RunToolOut("dmesg", "--time-format", "iso"); err == nil {
		if entries := parse(out); len(entries) > 0 {
			return entries
		}
	}
	for _, path := range []string{"/var/log/kern.log", "/var/log/syslog"} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if len(data) > 2<<20 {
			data = data[len(data)-(2<<20):]
		}
		if entries := parse(string(data)); len(entries) > 0 {
			return entries
		}
	}
	return nil
}

func readAuditEntries() []AuditEntry {
	out := []AuditEntry{}
	if data, err := os.ReadFile(state.StatePath("firewall", "dns-audit.log")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if e, ok := parseAuditLine(strings.TrimSpace(line)); ok {
				out = append(out, e)
			}
		}
	}
	if data, err := os.ReadFile(FirewallAuditLogPath()); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				if e, ok := parseFirewallChangeLine(line); ok {
					out = append(out, e)
				}
			}
		}
	}
	out = append(out, readKernelDenyEntries()...)
	// Merge logs chronologically (RFC3339 sorts as text).
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time < out[j].Time })
	return out
}

// AuditCmd implements koto network audit [--json] [--vm NAME] [--limit N].
func AuditCmd(args []string) error {
	var vmName string
	limit := 100
	lf := cli.ListFlags{}
	fs := cli.NewFlags()
	cli.AddListFlags(fs, &lf)
	fs.Str("vm", &vmName)
	fs.Int("limit", &limit)
	rest, err := fs.Parse(args, cli.UsageNetworkAudit)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return errs.Fail(errs.ExitUsage, "%s", cli.UsageNetworkAudit)
	}
	entries := readAuditEntries()
	filtered := []AuditEntry{}
	for _, e := range entries {
		if vmName == "" || e.VM == vmName {
			filtered = append(filtered, e)
		}
	}
	if limit > 0 && len(filtered) > limit {
		filtered = filtered[len(filtered)-limit:]
	}
	if lf.JSON || lf.Output == "json" || lf.Format == "json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(filtered)
	}
	for _, e := range filtered {
		if e.Decision == "change" {
			fmt.Printf("%s CHANGE %s vm=%s who=%s action=%s old=%s new=%s\n",
				e.Time, e.Kind, e.VM, e.Who, e.Action,
				NetworkingSummary(e.Old.Mode, e.Old.AllowOut, e.Old.AllowIn),
				NetworkingSummary(e.New.Mode, e.New.AllowOut, e.New.AllowIn))
			continue
		}
		if e.Kind == "packet" {
			fmt.Printf("%s DENY packet vm=%s src=%s dst=%s proto=%s dport=%s\n",
				e.Time, e.VM, e.Src, e.Dst, e.Proto, e.Port)
			continue
		}
		fmt.Printf("%s %s %s vm=%s client=%s qname=%s\n",
			e.Time, strings.ToUpper(e.Decision), e.Kind, e.VM, e.Client, e.QName)
	}
	return nil
}
