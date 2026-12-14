package network

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/util"
)

var nftHandleRe = regexp.MustCompile(`handle (\d+)`)

// ParsePort reads HOST:GUEST[/tcp|udp]. The protocol defaults to tcp.
func ParsePort(s string) (PortMap, error) {
	body, proto, _ := strings.Cut(s, "/")
	if proto == "" {
		proto = "tcp"
	}
	if proto != "tcp" && proto != "udp" {
		return PortMap{}, errs.Fail(errs.ExitUsage, "invalid port %q: proto must be tcp or udp", s)
	}
	h, g, ok := strings.Cut(body, ":")
	if !ok {
		return PortMap{}, errs.Fail(errs.ExitUsage, "invalid port %q (want HOST:GUEST[/tcp or /udp])", s)
	}
	hp, err1 := strconv.Atoi(h)
	gp, err2 := strconv.Atoi(g)
	if err1 != nil || err2 != nil || hp < 1 || hp > 65535 || gp < 1 || gp > 65535 {
		return PortMap{}, errs.Fail(errs.ExitUsage, "invalid port %q", s)
	}
	return PortMap{Host: hp, Guest: gp, Proto: proto}, nil
}

// nftAddRule adds one rule with a unique comment and returns "chain:handle".
func nftAddRule(chain, comment string, args ...string) (string, error) {
	full := append([]string{"add", "rule", "ip", "koto", chain}, args...)
	full = append(full, "comment", `"`+comment+`"`)
	if _, err := util.RunToolOut("nft", full...); err != nil {
		return "", err
	}
	out, err := util.RunToolOut("nft", "-a", "list", "chain", "ip", "koto", chain)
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
	return "", errs.Fail(errs.ExitHost, "nft rule %s was added but its handle was not found", comment)
}

// PortRulesUp adds the DNAT rules for each port to the guest IP. It returns the ports with their handles.
// The comment uses the guest IP, host port and protocol, so it is unique per network.
func PortRulesUp(ports []PortMap, ip string, n *Network) ([]PortMap, error) {
	if len(ports) == 0 || ip == "" {
		return ports, nil
	}
	for i := range ports {
		p := &ports[i]
		dst := fmt.Sprintf("%s:%d", ip, p.Guest)
		base := fmt.Sprintf("koto-%s-%d-%s", ip, p.Host, p.Proto)
		h1, err := nftAddRule("prerouting", base+"-pre",
			"iifname", "!=", n.Bridge, p.Proto, "dport", strconv.Itoa(p.Host), "dnat", "to", dst)
		if err != nil {
			return ports, err
		}
		h2, err := nftAddRule("output", base+"-out",
			"ip", "daddr", "127.0.0.1", p.Proto, "dport", strconv.Itoa(p.Host), "dnat", "to", dst)
		if err != nil {
			_ = RemovePortRules(PortMap{Handles: []string{h1}})
			return ports, err
		}
		p.Handles = []string{h1, h2}
	}
	return ports, nil
}

// PortsUp is the name used by the supervisor when a VM starts. It is the same as PortRulesUp.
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
