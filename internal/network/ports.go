package network

import (
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

var nftHandleRe = regexp.MustCompile(`handle (\d+)`)

// ParsePort reads [HOST_IP:]HOST:GUEST[/tcp|udp]. The protocol defaults to tcp.
// A bind IP of 0.0.0.0 (or an empty one, ":HOST:GUEST") means all IPv4 addresses
// and is normalised to "". Only IPv4 bind addresses are supported: the DNAT
// rules are installed in the ip (IPv4) nftables family.
func ParsePort(s string) (PortMap, error) {
	body, proto, hasProto := strings.Cut(s, "/")
	if hasProto {
		proto = strings.ToLower(proto)
		if proto != "tcp" && proto != "udp" {
			return PortMap{}, errs.Fail(errs.ExitUsage, "invalid port %q: proto must be tcp or udp", s)
		}
	} else {
		proto = "tcp"
	}
	parts := strings.Split(body, ":")
	var hostIP, hStr, gStr string
	switch len(parts) {
	case 2:
		hStr, gStr = parts[0], parts[1]
	case 3:
		hostIP, hStr, gStr = parts[0], parts[1], parts[2]
		if hostIP != "" {
			ip := net.ParseIP(hostIP)
			if ip == nil || ip.To4() == nil {
				return PortMap{}, errs.Fail(errs.ExitUsage, "invalid bind IP %q in port %q (want an IPv4 address)", hostIP, s)
			}
			hostIP = ip.To4().String()
			if hostIP == "0.0.0.0" {
				hostIP = "" // wildcard bind
			}
		}
	default:
		return PortMap{}, errs.Fail(errs.ExitUsage, "invalid port %q (want [HOST_IP:]HOST:GUEST[/tcp or /udp])", s)
	}
	hp, ok1 := parsePortNumber(hStr)
	gp, ok2 := parsePortNumber(gStr)
	if !ok1 || !ok2 {
		return PortMap{}, errs.Fail(errs.ExitUsage, "invalid port %q", s)
	}
	return PortMap{HostIP: hostIP, Host: hp, Guest: gp, Proto: proto}, nil
}

// parsePortNumber reads a plain decimal port number (no sign, spaces or
// leading zeros), 1..65535.
func parsePortNumber(s string) (int, bool) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, false
	}
	return n, true
}

// PortsConflict reports whether two published ports claim the same host
// endpoint. The same host port may be published on different specific bind
// IPs, but a wildcard bind ("", or a legacy 0.0.0.0) conflicts with any
// bind of the same port and protocol.
func PortsConflict(a, b PortMap) bool {
	if a.Host != b.Host || !strings.EqualFold(a.Proto, b.Proto) {
		return false
	}
	wildcard := func(ip string) bool { return ip == "" || ip == "0.0.0.0" }
	return wildcard(a.HostIP) || wildcard(b.HostIP) || a.HostIP == b.HostIP
}

// nftAddRule adds one rule with a unique comment and returns "chain:handle".
// nftAddRule replaces rules with the same comment and returns the new handle.
func nftAddRule(chain, comment string, args ...string) (string, error) {
	listRules := func() (string, error) {
		return util.RunToolOut(
			"nft", "-a", "list", "chain", "ip", "koto", chain,
		)
	}

	// Remove every old version of this logical rule.
	out, err := listRules()
	if err != nil {
		return "", err
	}

	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, `comment "`+comment+`"`) {
			continue
		}

		m := nftHandleRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}

		if err := util.RunTool(
			"nft", "delete", "rule",
			"ip", "koto", chain,
			"handle", m[1],
		); err != nil {
			return "", fmt.Errorf(
				"remove old nft rule %s: %w",
				comment, err,
			)
		}
	}

	// Install the current rule expression.
	full := append(
		[]string{"add", "rule", "ip", "koto", chain},
		args...,
	)
	full = append(full, "comment", `"`+comment+`"`)

	if _, err := util.RunToolOut("nft", full...); err != nil {
		return "", err
	}

	// Find the new handle.
	out, err = listRules()
	if err != nil {
		return "", err
	}

	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, `comment "`+comment+`"`) {
			if m := nftHandleRe.FindStringSubmatch(line); m != nil {
				return chain + ":" + m[1], nil
			}
		}
	}

	return "", errs.Fail(
		errs.ExitHost,
		"nft rule %s was added but its handle was not found",
		comment,
	)
}

// PortRulesUp adds the DNAT rules ONLY for explicitly published ports.
// When no ports are requested, zero forwarding or localnet rules are created.
// PortRulesUp adds DNAT rules for explicitly published ports.
func PortRulesUp(ports []PortMap, ip string, n *Network) ([]PortMap, error) {
	if len(ports) == 0 || ip == "" {
		return ports, nil
	}
	if n == nil {
		return ports, errs.Fail(errs.ExitFailed, "cannot publish ports without a network")
	}
	// On failure, remove the rules of every port already brought up so a
	// half-published set never leaks live DNAT rules.
	rollback := func(upto int) {
		for j := 0; j < upto; j++ {
			_ = RemovePortRules(ports[j])
			ports[j].Handles = nil
		}
	}

	for i := range ports {
		p := &ports[i]
		// Drop rules from a previous run first: their handles are about to be
		// overwritten, and comment-based replacement alone would orphan them
		// if the comment format ever changes.
		if len(p.Handles) > 0 {
			_ = RemovePortRules(*p)
			p.Handles = nil
		}
		dst := fmt.Sprintf("%s:%d", ip, p.Guest)
		bind := p.HostIP
		if bind == "" {
			bind = "any"
		}
		base := fmt.Sprintf("koto-%s-%s-%d-%d-%s", ip, bind, p.Host, p.Guest, p.Proto)

		var handles []string

		// Incoming traffic from external interfaces.
		preArgs := []string{"iifname", "!=", n.Bridge}

		if p.HostIP != "" {
			preArgs = append(preArgs, "ip", "daddr", p.HostIP)
		}

		preArgs = append(
			preArgs,
			p.Proto, "dport", strconv.Itoa(p.Host),
			"dnat", "to", dst,
		)

		h1, err := nftAddRule("prerouting", base+"-pre", preArgs...)
		if err != nil {
			rollback(i)
			return ports, err
		}
		handles = append(handles, h1)

		// Locally generated traffic addressed to the host.
		// A specific HostIP limits the rule to that address.
		// An empty HostIP matches all local IPv4 addresses.
		outArgs := []string{}

		if p.HostIP != "" {
			outArgs = append(outArgs, "ip", "daddr", p.HostIP)
		} else {
			outArgs = append(outArgs, "fib", "daddr", "type", "local")
		}

		outArgs = append(
			outArgs,
			p.Proto, "dport", strconv.Itoa(p.Host),
			"dnat", "to", dst,
		)

		h2, err := nftAddRule("output", base+"-out", outArgs...)
		if err != nil {
			_ = RemovePortRules(PortMap{Handles: handles})
			rollback(i)
			return ports, err
		}
		handles = append(handles, h2)

		// Hairpin SNAT: a host-localhost client (curl 127.0.0.1:HOST)
		// is DNAT'd in output with source 127.0.0.1; the guest reply
		// to 127.0.0.1 is dropped as martian / by localhost isolation.
		// Masquerade loopback-sourced DNAT traffic out the bridge so
		// the guest replies to the gateway and conntrack un-DNATs it
		// back to the localhost client. Guest-initiated traffic to
		// host localhost stays dropped (input isolation unchanged).
		hairpin := []string{
			"oifname", n.Bridge,
			"ip", "saddr", "127.0.0.0/8",
			"ip", "daddr", ip,
			p.Proto, "dport", strconv.Itoa(p.Guest),
			"ct", "status", "dnat",
			"masquerade",
		}
		h3, err := nftAddRule("postrouting", base+"-hairpin", hairpin...)
		if err != nil {
			_ = RemovePortRules(PortMap{Handles: handles})
			rollback(i)
			return ports, err
		}
		handles = append(handles, h3)

		// Allow loopback DNAT through the bridge.
		if p.HostIP == "" || p.HostIP == "127.0.0.1" {
			if err := os.WriteFile(
				"/proc/sys/net/ipv4/conf/"+n.Bridge+"/route_localnet",
				[]byte("1"),
				0o644,
			); err != nil {
				_ = RemovePortRules(PortMap{Handles: handles})
				rollback(i)
				return ports, fmt.Errorf("enable route_localnet on %s: %w", n.Bridge, err)
			}
		}

		p.Handles = handles
	}

	return ports, nil
}

// PortsUp is the name used by the supervisor when a VM starts.
func PortsUp(ports []PortMap, ip string, n *Network) ([]PortMap, error) {
	return PortRulesUp(ports, ip, n)
}

// RemovePortRules deletes the live nftables rules of one port. Every handle
// is attempted even if an earlier one fails (for example because the rule is
// already gone), so one stale handle cannot strand the rest; the first error
// is returned.
func RemovePortRules(p PortMap) error {
	var firstErr error
	for _, h := range p.Handles {
		chain, handle, ok := strings.Cut(h, ":")
		if !ok || (chain != "prerouting" && chain != "output" && chain != "postrouting") {
			if firstErr == nil {
				firstErr = errs.Fail(errs.ExitFailed, "invalid saved nft port rule handle %q", h)
			}
			continue
		}
		if _, err := strconv.ParseUint(handle, 10, 64); err != nil {
			if firstErr == nil {
				firstErr = errs.Fail(errs.ExitFailed, "invalid saved nft port rule handle %q", h)
			}
			continue
		}
		if err := util.RunTool("nft", "delete", "rule", "ip", "koto", chain, "handle", handle); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// PortsDown deletes the live rules of every port and clears the handles. The port specs stay.
func PortsDown(ports []PortMap) []PortMap {
	for i := range ports {
		_ = RemovePortRules(ports[i])
		ports[i].Handles = nil
	}
	return ports
}
