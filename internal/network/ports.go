package network

import (
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// nftHandleRe extracts nftables rule handles (shared by firewall/host
// rule cleanup; DNAT creation itself was removed, see PortRulesUp).
var nftHandleRe = regexp.MustCompile(`handle (\d+)`)

// ParsePort reads [HOST_IP:]HOST:GUEST[/tcp|udp]. The protocol defaults to tcp.
// A bind IP of 0.0.0.0 (or an empty one, ":HOST:GUEST") means all IPv4 addresses
// and is normalised to "". Legacy parser only: publishing/DNAT
// was removed (see PortRulesUp); kept so old records still parse.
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

// PortRulesUp / PortsUp: host DNAT port publishing was removed.
// A legacy VM record that still lists published ports fails plainly
// at start/restore (never silently forwarded, never silently
// dropped): recreate the VM or clear Ports from its record, and
// reach the guest at its IP subject to baked networking.firewall
// allow_in (edit firecracker.yml + rebuild to change).
func PortRulesUp(ports []PortMap, ip string, n *Network) ([]PortMap, error) {
	if len(ports) == 0 {
		return ports, nil
	}
	return ports, errs.Fail(errs.ExitUsage, "published ports removed: no host DNAT for %v; recreate the VM without -p and reach the guest at %s subject to baked networking.firewall allow_in (edit firecracker.yml + rebuild to change)", ports, ip)
}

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
