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
func ParsePort(s string) (PortMap, error) {
	body, proto, _ := strings.Cut(s, "/")
	if proto == "" {
		proto = "tcp"
	}
	if proto != "tcp" && proto != "udp" {
		return PortMap{}, errs.Fail(errs.ExitUsage, "invalid port %q: proto must be tcp or udp", s)
	}
	parts := strings.Split(body, ":")
	var hostIP, hStr, gStr string
	switch len(parts) {
	case 2:
		hStr, gStr = parts[0], parts[1]
	case 3:
		hostIP, hStr, gStr = parts[0], parts[1], parts[2]
		if hostIP != "" && net.ParseIP(hostIP) == nil {
			return PortMap{}, errs.Fail(errs.ExitUsage, "invalid bind IP %q in port %q", hostIP, s)
		}
	default:
		return PortMap{}, errs.Fail(errs.ExitUsage, "invalid port %q (want [HOST_IP:]HOST:GUEST[/tcp or /udp])", s)
	}
	hp, err1 := strconv.Atoi(hStr)
	gp, err2 := strconv.Atoi(gStr)
	if err1 != nil || err2 != nil || hp < 1 || hp > 65535 || gp < 1 || gp > 65535 {
		return PortMap{}, errs.Fail(errs.ExitUsage, "invalid port %q", s)
	}
	return PortMap{HostIP: hostIP, Host: hp, Guest: gp, Proto: proto}, nil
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

	for i := range ports {
		p := &ports[i]
		dst := fmt.Sprintf("%s:%d", ip, p.Guest)
		base := fmt.Sprintf("koto-%s-%d-%s", ip, p.Host, p.Proto)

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
			return ports, err
		}
		handles = append(handles, h2)

		// Allow loopback DNAT through the bridge.
		if p.HostIP == "" || p.HostIP == "127.0.0.1" {
			if err := os.WriteFile(
				"/proc/sys/net/ipv4/conf/"+n.Bridge+"/route_localnet",
				[]byte("1"),
				0o644,
			); err != nil {
				_ = RemovePortRules(PortMap{Handles: handles})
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

// RemovePortRules deletes the live nftables rules of one port.
func RemovePortRules(p PortMap) error {
	for _, h := range p.Handles {
		chain, handle, ok := strings.Cut(h, ":")
		if !ok || (chain != "prerouting" && chain != "output") || handle == "" {
			return errs.Fail(errs.ExitFailed, "invalid saved nft port rule handle %q", h)
		}
		if err := util.RunTool("nft", "delete", "rule", "ip", "koto", chain, "handle", handle); err != nil {
			return err
		}
	}
	return nil
}

// PortsDown deletes the live rules of every port and clears the handles. The port specs stay.
func PortsDown(ports []PortMap) []PortMap {
	for i := range ports {
		_ = RemovePortRules(ports[i])
		ports[i].Handles = nil
	}
	return ports
}
