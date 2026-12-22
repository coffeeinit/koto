package network

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// linkExists reports whether a network interface exists.
func linkExists(name string) bool {
	_, err := util.RunToolOut("ip", "link", "show", name)
	return err == nil
}

func netInputChain(n *Network) string  { return "kin_" + strings.ReplaceAll(n.Name, ".", "_") }
func netOutputChain(n *Network) string { return "kout_" + strings.ReplaceAll(n.Name, ".", "_") }

// parsePolicyEndpoint parses "CIDR[:PORT[/proto]]" into nftables match fragments.
func parsePolicyEndpoint(spec string) (cidr string, proto string, port int, err error) {
	hostPart, portPart, hasPort := strings.Cut(spec, ":")
	if _, ipnet, perr := net.ParseCIDR(hostPart); perr == nil && ipnet.IP.To4() != nil {
		cidr = ipnet.String()
	} else if ip := net.ParseIP(hostPart); ip != nil && ip.To4() != nil {
		cidr = ip.String() + "/32"
	} else {
		return "", "", 0, errs.Fail(errs.ExitUsage, "invalid network policy CIDR/IP %q", hostPart)
	}
	if hasPort && portPart != "" {
		pStr, pr, _ := strings.Cut(portPart, "/")
		if pr == "" {
			pr = "tcp"
		}
		if pr != "tcp" && pr != "udp" {
			return "", "", 0, errs.Fail(errs.ExitUsage, "invalid protocol %q in %q (tcp|udp)", pr, spec)
		}
		p, perr := strconv.Atoi(pStr)
		if perr != nil || p < 1 || p > 65535 {
			return "", "", 0, errs.Fail(errs.ExitUsage, "invalid port %q in %q", pStr, spec)
		}
		proto, port = pr, p
	}
	return cidr, proto, port, nil
}

// BuildNetPolicyScript generates the nftables commands enforcing localhost isolation,
// inbound access rules, and outbound egress controls for network n.
func BuildNetPolicyScript(n *Network) (string, error) {
	inChain := netInputChain(n)
	outChain := netOutputChain(n)
	var b strings.Builder

	// Host input chain: isolate host localhost & host sockets from guest bridge by default.
	b.WriteString(fmt.Sprintf("add chain inet koto %s\nflush chain inet koto %s\n", inChain, inChain))
	b.WriteString(fmt.Sprintf("add rule inet koto %s ct state established,related accept\n", inChain))
	if EffectiveIsolateLocalhost(n) {
		b.WriteString(fmt.Sprintf("add rule inet koto %s ip daddr 127.0.0.0/8 drop comment \"koto-isolate-loopback\"\n", inChain))
		b.WriteString(fmt.Sprintf("add rule inet koto %s fib daddr type local drop comment \"koto-isolate-host-local\"\n", inChain))
	}

	// Outbound/forward chain for traffic originating from or destined to n.Subnet.
	b.WriteString(fmt.Sprintf("add chain inet koto %s\nflush chain inet koto %s\n", outChain, outChain))
	b.WriteString(fmt.Sprintf("add rule inet koto %s ct state established,related accept\n", outChain))
	if EffectiveIsolateLocalhost(n) {
		b.WriteString(fmt.Sprintf("add rule inet koto %s ip daddr 127.0.0.0/8 drop comment \"koto-fwd-no-loopback\"\n", outChain))
	}

	// Same-bridge VM-to-VM traffic follows InboundDefault unless allowed
	if EffectiveInboundDefault(n) == "allow" {
		b.WriteString(fmt.Sprintf("add rule inet koto %s iifname \"%s\" oifname \"%s\" accept\n", outChain, n.Bridge, n.Bridge))
	}

	// Explicit inbound allow rules (CIDR[:PORT[/proto]]) into n.Subnet
	for _, spec := range n.InboundAllow {
		if e, perr := ParseAllowEntry(spec); perr == nil && e.Domain {
			continue // domain allow_in validated; only CIDR renders (source IP)
		}
		cidr, proto, port, err := parsePolicyEndpoint(spec)
		if err != nil {
			return "", err
		}
		if proto != "" && port > 0 {
			b.WriteString(fmt.Sprintf("add rule inet koto %s ip saddr %s ip daddr %s %s dport %d accept\n", outChain, cidr, n.Subnet, proto, port))
		} else {
			b.WriteString(fmt.Sprintf("add rule inet koto %s ip saddr %s ip daddr %s accept\n", outChain, cidr, n.Subnet))
		}
	}
	// DNAT'd published ports (ct status dnat) are explicitly allowed inbound
	b.WriteString(fmt.Sprintf("add rule inet koto %s ip daddr %s ct status dnat accept\n", outChain, n.Subnet))

	// Always denied: cloud metadata. LAN/RFC1918 drop is added after
	// allow rules below so an explicit allow entry can open it.
	b.WriteString(fmt.Sprintf("add rule inet koto %s ip saddr %s ip daddr 169.254.169.254/32 drop comment \"koto-metadata-deny\"\n", outChain, n.Subnet))

	// Explicit outbound deny rules take precedence
	for _, spec := range n.OutboundDeny {
		if e, perr := ParseAllowEntry(spec); perr == nil && e.Domain {
			continue // domain deny is enforced by default-deny + DNS filter
		}
		cidr, proto, port, err := parsePolicyEndpoint(spec)
		if err != nil {
			return "", err
		}
		if proto != "" && port > 0 {
			b.WriteString(fmt.Sprintf("add rule inet koto %s ip saddr %s ip daddr %s %s dport %d drop\n", outChain, n.Subnet, cidr, proto, port))
		} else {
			b.WriteString(fmt.Sprintf("add rule inet koto %s ip saddr %s ip daddr %s drop\n", outChain, n.Subnet, cidr))
		}
	}

	// Outbound policy: none | restricted | nat
	switch EffectiveOutbound(n) {
	case "none":
		b.WriteString(fmt.Sprintf("add rule inet koto %s ip saddr %s oifname != \"%s\" drop comment \"koto-egress-none\"\n", outChain, n.Subnet, n.Bridge))
	case "restricted":
		for _, spec := range n.OutboundAllow {
			if e, perr := ParseAllowEntry(spec); perr == nil && e.Domain {
				continue // domain allow enforced per-VM (DNS filter + nft set)
			}
			cidr, proto, port, err := parsePolicyEndpoint(spec)
			if err != nil {
				return "", err
			}
			if proto != "" && port > 0 {
				b.WriteString(fmt.Sprintf("add rule inet koto %s ip saddr %s oifname != \"%s\" ip daddr %s %s dport %d accept\n", outChain, n.Subnet, n.Bridge, cidr, proto, port))
			} else {
				b.WriteString(fmt.Sprintf("add rule inet koto %s ip saddr %s oifname != \"%s\" ip daddr %s accept\n", outChain, n.Subnet, n.Bridge, cidr))
			}
		}
		b.WriteString(fmt.Sprintf("add rule inet koto %s ip saddr %s oifname != \"%s\" drop comment \"koto-egress-restricted-drop\"\n", outChain, n.Subnet, n.Bridge))
	case "nat":
		b.WriteString(fmt.Sprintf("add rule inet koto %s ip saddr %s oifname != \"%s\" accept comment \"koto-egress-nat\"\n", outChain, n.Subnet, n.Bridge))
	}

	if EffectiveOutbound(n) != "nat" {
		for _, lan := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16"} {
			b.WriteString(fmt.Sprintf("add rule inet koto %s ip saddr %s ip daddr %s drop comment \"koto-lan-deny\"\n", outChain, n.Subnet, lan))
		}
	}
	if EffectiveInboundDefault(n) == "deny" {
		b.WriteString(fmt.Sprintf("add rule inet koto %s ip daddr %s drop comment \"koto-inbound-deny\"\n", outChain, n.Subnet))
	} else {
		b.WriteString(fmt.Sprintf("add rule inet koto %s ip daddr %s accept comment \"koto-inbound-allow\"\n", outChain, n.Subnet))
	}
	return b.String(), nil
}

// HostSetup creates the bridge, nftables tables, localhost isolation, and inbound/outbound policies for a network.
// It is safe to run more than once.
func HostSetup(n *Network) error {
	if err := util.RequireRoot("network setup"); err != nil {
		return err
	}
	if _, err := util.LookTool("ip"); err != nil {
		return err
	}
	if _, err := util.LookTool("nft"); err != nil {
		return err
	}
	if !linkExists(n.Bridge) {
		if err := util.RunTool("ip", "link", "add", n.Bridge, "type", "bridge"); err != nil {
			return err
		}
	}
	if n.MTU > 0 {
		_ = util.RunTool("ip", "link", "set", "dev", n.Bridge, "mtu", strconv.Itoa(n.MTU))
	}
	_, prefix, _ := strings.Cut(n.Subnet, "/")
	out, _ := util.RunToolOut("ip", "-o", "addr", "show", "dev", n.Bridge)
	if !strings.Contains(out, n.Gateway+"/"+prefix) {
		if err := util.RunTool("ip", "addr", "add", n.Gateway+"/"+prefix, "dev", n.Bridge); err != nil {
			return err
		}
	}
	if err := util.RunTool("ip", "link", "set", n.Bridge, "up"); err != nil {
		return err
	}

	// Forwarding needed for routed guest traffic when outbound NAT/restricted is enabled;
	// keep global route_localnet untouched (disabled) so host localhost stays isolated.
	_ = os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("1"), 0o644)
	// Do NOT reset route_localnet here: PortRulesUp enables it on the
	// bridge when a port is published, and HostSetup runs on every VM
	// start — resetting it would break already-published ports of
	// running VMs. Default is 0; only published ports turn it on.

	base := `add table ip koto
add chain ip koto prerouting { type nat hook prerouting priority dstnat; policy accept; }
add chain ip koto output { type nat hook output priority dstnat; policy accept; }
add chain ip koto postrouting { type nat hook postrouting priority srcnat; policy accept; }
add table inet koto
add chain inet koto input { type filter hook input priority -1; policy accept; }
add chain inet koto forward { type filter hook forward priority -1; policy accept; }
`
	if err := util.RunToolIn(base, "nft", "-f", "-"); err != nil {
		return err
	}

	script, err := BuildNetPolicyScript(n)
	if err != nil {
		return err
	}
	if err := util.RunToolIn(script, "nft", "-f", "-"); err != nil {
		return err
	}

	inChain := netInputChain(n)
	inOut, _ := util.RunToolOut("nft", "list", "chain", "inet", "koto", "input")
	inComment := fmt.Sprintf(`"koto-in-%s"`, n.Name)
	if !strings.Contains(inOut, inComment) {
		if err := util.RunTool("nft", "insert", "rule", "inet", "koto", "input",
			"iifname", n.Bridge, "jump", inChain, "comment", inComment); err != nil {
			return err
		}
	}

	outChain := netOutputChain(n)
	fwd, _ := util.RunToolOut("nft", "list", "chain", "inet", "koto", "forward")
	fwdComment := fmt.Sprintf(`"koto-net-%s"`, n.Name)
	if !strings.Contains(fwd, fwdComment) {
		rules := fmt.Sprintf(
			"add rule inet koto forward ip saddr %s jump %s comment %s\nadd rule inet koto forward ip daddr %s jump %s comment %s\n",
			n.Subnet, outChain, fwdComment, n.Subnet, outChain, fwdComment,
		)
		if err := util.RunToolIn(rules, "nft", "-f", "-"); err != nil {
			return err
		}
	}

	// Manage NAT masquerade rule cleanly according to EffectiveOutbound(n)
	natOut, _ := util.RunToolOut("nft", "-a", "list", "chain", "ip", "koto", "postrouting")
	hasMasq := strings.Contains(natOut, "ip saddr "+n.Subnet) && strings.Contains(natOut, "masquerade")
	if EffectiveOutbound(n) != "none" {
		if !hasMasq {
			rule := fmt.Sprintf("add rule ip koto postrouting ip saddr %s oifname != \"%s\" masquerade\n", n.Subnet, n.Bridge)
			if err := util.RunToolIn(rule, "nft", "-f", "-"); err != nil {
				return err
			}
		}
	} else if hasMasq {
		for _, line := range strings.Split(natOut, "\n") {
			if strings.Contains(line, "ip saddr "+n.Subnet) && strings.Contains(line, "masquerade") {
				if match := nftHandleRe.FindStringSubmatch(line); match != nil {
					_ = util.RunTool("nft", "delete", "rule", "ip", "koto", "postrouting", "handle", match[1])
				}
			}
		}
	}
	// Docker FORWARD DROP would drop what koto nft accepted.
	return EnsureForwardAccept(n)
}

// tapAddArgs builds the `ip tuntap add` argv for a VM tap. A positive
// ownerUID adds `user <uid> group <gid>`: Firecracker under the jailer
// runs as that uid/gid and TUNSETIFF on a root-owned tap fails with
// "Operation not permitted" at network-interfaces setup. ownerUID <= 0
// keeps the historic root-owned tap for unjailed Firecracker (root).
func tapAddArgs(tap string, ownerUID, ownerGID int) []string {
	args := []string{"tuntap", "add", "dev", tap, "mode", "tap"}
	if ownerUID > 0 {
		args = append(args, "user", strconv.Itoa(ownerUID), "group", strconv.Itoa(ownerGID))
	}
	return args
}

// tapHasCarrier reports whether a tap has carrier, i.e. a process holds
// it open (a running Firecracker). A stale tap left by a stopped or
// failed VM has no carrier. Read errors count as carrier present so a
// live tap is never deleted on a guess.
func tapHasCarrier(tap string) bool {
	data, err := os.ReadFile("/sys/class/net/" + tap + "/carrier")
	if err != nil {
		return true
	}
	return strings.TrimSpace(string(data)) == "1"
}

// tapRecreateDecision decides what VMNetUp does with a pre-existing tap.
// ip tuntap has no chown, so a jailer-owned tap replaces a stale one
// (delete + recreate with owner). A tap with carrier belongs to a
// running VM and must never be deleted.
func tapRecreateDecision(ownerUID int, exists, carrierUp bool) (recreate bool, err error) {
	if !exists || ownerUID <= 0 {
		return false, nil
	}
	if carrierUp {
		return false, errs.Fail(errs.ExitFailed, "tap device is in use by a running process; refusing to recreate it for jailer ownership")
	}
	return true, nil
}

// VMNetUp creates a tap device for a VM and attaches it to the bridge.
// ownerUID/ownerGID name the jailer uid/gid in jailer mode (tap owned
// by them so jailed Firecracker can open it); pass 0, 0 unjailed.
func VMNetUp(tap, bridge string, ownerUID, ownerGID int) error {
	exists := linkExists(tap)
	recreate, err := tapRecreateDecision(ownerUID, exists, exists && tapHasCarrier(tap))
	if err != nil {
		return err
	}
	if recreate {
		// Stale tap from an earlier start (root-owned, or owned by a
		// previous jailer uid): no chown exists, so recreate it.
		if err := util.RunTool("ip", "link", "del", tap); err != nil {
			return err
		}
		exists = false
	}
	if !exists {
		if err := util.RunTool("ip", tapAddArgs(tap, ownerUID, ownerGID)...); err != nil {
			return err
		}
	}
	if err := util.RunTool("ip", "link", "set", tap, "master", bridge); err != nil {
		return err
	}
	return util.RunTool("ip", "link", "set", tap, "up")
}

// VMNetDown deletes the tap device of a VM when it exists.
func VMNetDown(tap string) {
	if linkExists(tap) {
		_ = util.RunTool("ip", "link", "del", tap)
	}
}

// RemoveSubnetRules deletes every nftables rule that mentions a subnet or network jump comment.
func RemoveSubnetRules(subnet string) error {
	for _, table := range []string{"inet", "ip"} {
		out, err := util.RunToolOut("nft", "-a", "list", "table", table, "koto")
		if err != nil {
			if nftMissingObject(err) {
				continue
			}
			return err
		}
		chain := ""
		for _, line := range strings.Split(out, "\n") {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "chain ") {
				fields := strings.Fields(t)
				if len(fields) > 1 {
					chain = fields[1]
				}
			}
			if strings.HasPrefix(chain, "kfw_") || strings.HasPrefix(chain, "kin_") || strings.HasPrefix(chain, "kout_") {
				continue
			}
			if strings.Contains(line, subnet) {
				if m := nftHandleRe.FindStringSubmatch(line); m != nil && chain != "" {
					if err := util.RunTool("nft", "delete", "rule", table, "koto", chain, "handle", m[1]); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// RemoveNetworkHostResources deletes the firewall, policy chains, subnet rules and the bridge of a network.
func RemoveNetworkHostResources(n *Network) error {
	if err := util.RequireRoot("network cleanup"); err != nil {
		return err
	}
	RemoveForwardAccept(n)
	if err := RemoveFirewall(n); err != nil {
		return err
	}
	if err := RemoveSubnetRules(n.Subnet); err != nil {
		return err
	}
	for _, chainName := range []string{netInputChain(n), netOutputChain(n)} {
		if _, err := util.RunToolOut("nft", "list", "chain", "inet", "koto", chainName); err == nil {
			_ = util.RunTool("nft", "delete", "chain", "inet", "koto", chainName)
		}
	}
	if linkExists(n.Bridge) {
		if err := util.RunTool("ip", "link", "del", n.Bridge); err != nil {
			return err
		}
	}
	return nil
}

// SetNAT turns masquerading on or off for a network.
func SetNAT(n *Network, enabled bool) error {
	if err := util.RequireRoot("network nat"); err != nil {
		return err
	}
	if enabled {
		n.NATDisabled = false
		if n.Outbound == "none" {
			n.Outbound = "nat"
		}
		if err := HostSetup(n); err != nil {
			return err
		}
	} else {
		n.NATDisabled = true
		n.Outbound = "none"
		if err := HostSetup(n); err != nil {
			return err
		}
	}
	if err := Save(n); err != nil {
		return errs.Fail(errs.ExitFailed, "save network NAT state: %v", err)
	}
	return nil
}

// SubnetConfig checks a CIDR and returns the normalized subnet and its gateway (the first address).
func SubnetConfig(raw string) (string, string, error) {
	ip, subnet, err := net.ParseCIDR(raw)
	if err != nil || ip.To4() == nil {
		return "", "", errs.Fail(errs.ExitUsage, "invalid subnet %q (want an IPv4 CIDR like 10.50.0.0/24)", raw)
	}
	ones, _ := subnet.Mask.Size()
	if ones > 30 {
		return "", "", errs.Fail(errs.ExitUsage, "subnet %s is too small (need at least a /30)", subnet)
	}
	gateway := make(net.IP, 4)
	copy(gateway, subnet.IP.To4())
	gateway[3]++
	return subnet.String(), gateway.String(), nil
}

// SubnetsOverlap reports whether two CIDR subnets share addresses.
func SubnetsOverlap(a, b string) (bool, error) {
	_, subnetA, err := net.ParseCIDR(a)
	if err != nil {
		return false, errs.Fail(errs.ExitFailed, "network has invalid subnet %q", a)
	}
	_, subnetB, err := net.ParseCIDR(b)
	if err != nil {
		return false, errs.Fail(errs.ExitFailed, "network has invalid subnet %q", b)
	}
	return subnetA.Contains(subnetB.IP) || subnetB.Contains(subnetA.IP), nil
}

// nftMissingObject reports whether an nft error means a table or chain does not exist.
func nftMissingObject(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such file or directory") || strings.Contains(msg, "does not exist")
}
