package network

import (
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/util"
)

// linkExists reports whether a network interface exists.
func linkExists(name string) bool {
	_, err := util.RunToolOut("ip", "link", "show", name)
	return err == nil
}

// HostSetup creates the bridge, the nftables tables and the NAT rules for a network.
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

	// Allow forwarding between the host and the VMs.
	_ = os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("1"), 0o644)
	// Allow the host to reach forwarded ports on 127.0.0.1.
	_ = os.WriteFile("/proc/sys/net/ipv4/conf/all/route_localnet", []byte("1"), 0o644)

	base := `add table ip koto
add chain ip koto prerouting { type nat hook prerouting priority dstnat; policy accept; }
add chain ip koto output { type nat hook output priority dstnat; policy accept; }
add chain ip koto postrouting { type nat hook postrouting priority srcnat; policy accept; }
add table inet koto
add chain inet koto forward { type filter hook forward priority -1; policy accept; }
`
	if err := util.RunToolIn(base, "nft", "-f", "-"); err != nil {
		return err
	}

	fwd, _ := util.RunToolOut("nft", "list", "table", "inet", "koto")
	if !strings.Contains(fwd, n.Subnet) {
		rules := fmt.Sprintf("add rule inet koto forward ip saddr %s accept\nadd rule inet koto forward ip daddr %s accept\n", n.Subnet, n.Subnet)
		if err := util.RunToolIn(rules, "nft", "-f", "-"); err != nil {
			return err
		}
	}

	if !n.NATDisabled {
		nat, _ := util.RunToolOut("nft", "list", "table", "ip", "koto")
		if !strings.Contains(nat, n.Subnet) {
			rule := fmt.Sprintf("add rule ip koto postrouting ip saddr %s oifname != \"%s\" masquerade\n", n.Subnet, n.Bridge)
			if err := util.RunToolIn(rule, "nft", "-f", "-"); err != nil {
				return err
			}
		}
		// Traffic from the host's 127.0.0.1 must also be masqueraded,
		// or the VM replies to an address the host cannot route back to.
		if !strings.Contains(nat, "127.0.0.0/8") {
			rule := fmt.Sprintf("add rule ip koto postrouting ip saddr 127.0.0.0/8 oifname \"%s\" masquerade\n", n.Bridge)
			if err := util.RunToolIn(rule, "nft", "-f", "-"); err != nil {
				return err
			}
		}
	}
	return nil
}

// VMNetUp creates a tap device for a VM and attaches it to the bridge.
func VMNetUp(tap, bridge string) error {
	if !linkExists(tap) {
		if err := util.RunTool("ip", "tuntap", "add", "dev", tap, "mode", "tap"); err != nil {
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

// RemoveSubnetRules deletes every nftables rule that mentions a subnet.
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
			if strings.HasPrefix(chain, "kfw_") {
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

// RemoveNetworkHostResources deletes the firewall, the subnet rules and the bridge of a network.
func RemoveNetworkHostResources(n *Network) error {
	if err := util.RequireRoot("network cleanup"); err != nil {
		return err
	}
	if err := RemoveFirewall(n); err != nil {
		return err
	}
	if err := RemoveSubnetRules(n.Subnet); err != nil {
		return err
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
		wasDisabled := n.NATDisabled
		n.NATDisabled = false
		if err := HostSetup(n); err != nil {
			n.NATDisabled = wasDisabled
			return err
		}
	} else {
		out, err := util.RunToolOut("nft", "-a", "list", "chain", "ip", "koto", "postrouting")
		if err != nil {
			return err
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "ip saddr "+n.Subnet) && strings.Contains(line, "masquerade") {
				if match := nftHandleRe.FindStringSubmatch(line); match != nil {
					if err := util.RunTool("nft", "delete", "rule", "ip", "koto", "postrouting", "handle", match[1]); err != nil {
						return err
					}
				}
			}
		}
		n.NATDisabled = true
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
