package network

import (
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// subresource implements tap, bridge, ip, nat, firewall, route and rate-limit.
func subresource(verb string, rest []string, h Hooks) error {
	switch verb {
	case "tap", "bridge":
		return tapBridgeCmd(verb, rest)
	case "ip":
		return ipCmd(rest, h)
	case "nat":
		if len(rest) == 2 && (rest[0] == "enable" || rest[0] == "disable") {
			n, err := Load(rest[1])
			if err != nil {
				return err
			}
			if err := SetNAT(n, rest[0] == "enable"); err != nil {
				return err
			}
			util.Outf("%s", n.Name)
			return nil
		}
	case "firewall":
		return FirewallCmd(rest, h)
	case "rate-limit":
		if h.RateLimit == nil {
			return errs.Fail(errs.ExitHost, "network rate-limit needs the VM package hooks")
		}
		return h.RateLimit(rest)
	case "route":
		return routeCmd(rest)
	}
	return errs.Fail(errs.ExitUsage, cli.UsageNetwork2272, verb)
}

// tapBridgeCmd implements koto network tap|bridge ls|create|rm.
func tapBridgeCmd(verb string, rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageNetwork7F58, verb)
	}
	if rest[0] == "ls" {
		if verb == "tap" {
			entries, err := os.ReadDir("/sys/class/net")
			if err != nil {
				return errs.Fail(errs.ExitHost, "list interfaces: %v", err)
			}
			for _, entry := range entries {
				if util.FileExists(filepath.Join("/sys/class/net", entry.Name(), "tun_flags")) {
					util.Outf("%s", entry.Name())
				}
			}
			return nil
		}
		out, err := util.RunToolOut("ip", "-o", "link", "show", "type", "bridge")
		if err != nil {
			return err
		}
		for _, line := range strings.Split(out, "\n") {
			fields := strings.SplitN(line, ":", 3)
			if len(fields) >= 2 {
				util.Outf("%s", strings.TrimSpace(strings.Split(fields[1], "@")[0]))
			}
		}
		return nil
	}
	if rest[0] == "create" {
		var hostDev string
		fs := cli.NewFlags()
		fs.Str("host-dev", &hostDev)
		args, err := fs.Parse(rest[1:], cli.UsageNetwork+verb+" create NAME")
		if err != nil {
			return err
		}
		if len(args) != 1 || len(args[0]) > 15 {
			return errs.Fail(errs.ExitUsage, cli.UsageNetwork528B, verb)
		}
		name := args[0]
		if err := util.ValidName("interface", name); err != nil {
			return err
		}
		if linkExists(name) {
			return errs.Fail(errs.ExitFailed, "interface %q already exists", name)
		}
		if err := util.RequireRoot("network " + verb + " create"); err != nil {
			return err
		}
		if _, err := util.LookTool("ip"); err != nil {
			return err
		}
		if verb == "tap" {
			if err := util.RunTool("ip", "tuntap", "add", "dev", name, "mode", "tap"); err != nil {
				return err
			}
			if hostDev != "" {
				if !linkExists(hostDev) {
					_ = util.RunTool("ip", "link", "del", name)
					return errs.NotFound("host interface", hostDev)
				}
				if err := util.RunTool("ip", "link", "set", name, "master", hostDev); err != nil {
					_ = util.RunTool("ip", "link", "del", name)
					return err
				}
			}
		} else {
			if err := util.RunTool("ip", "link", "add", name, "type", "bridge"); err != nil {
				return err
			}
		}
		if err := util.RunTool("ip", "link", "set", name, "up"); err != nil {
			_ = util.RunTool("ip", "link", "del", name)
			return err
		}
		util.Outf("%s", name)
		return nil
	}
	if rest[0] == "rm" && len(rest) == 2 {
		name := rest[1]
		if !linkExists(name) {
			return errs.NotFound("interface", name)
		}
		for _, n := range List() {
			if n.Bridge == name {
				return errs.Fail(errs.ExitFailed, "%s is used by network %s", name, n.Name)
			}
		}
		if !isTapOrBridge(name) {
			return errs.Fail(errs.ExitUsage, "refusing to delete %s: not a tap or bridge interface", name)
		}
		if err := util.RequireRoot("network " + verb + " rm"); err != nil {
			return err
		}
		if err := util.RunTool("ip", "link", "del", name); err != nil {
			return err
		}
		util.Outf("%s", name)
		return nil
	}
	return errs.Fail(errs.ExitUsage, cli.UsageNetwork7F58, verb)
}

// ipCmd implements koto network ip ls|alloc|release.
func ipCmd(rest []string, h Hooks) error {
	if len(rest) == 2 && rest[0] == "ls" {
		n, err := Load(rest[1])
		if err != nil {
			return err
		}
		for _, v := range vmsOf(h) {
			if v.Network == n.Name {
				util.Outf("%s %s", v.Name, v.IP)
			}
		}
		return nil
	}
	if len(rest) == 2 && rest[0] == "alloc" {
		n, err := Load(rest[1])
		if err != nil {
			return err
		}
		used := []string{}
		for _, v := range vmsOf(h) {
			if v.Network == n.Name && v.IP != "" {
				used = append(used, v.IP)
			}
		}
		ip, err := NextFreeIP(n, used)
		if err != nil {
			return err
		}
		n.IPReservations = append(n.IPReservations, ip)
		if err := Save(n); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", ip)
		return nil
	}
	if len(rest) == 3 && rest[0] == "release" {
		n, err := Load(rest[1])
		if err != nil {
			return err
		}
		ip := net.ParseIP(rest[2])
		_, subnet, perr := net.ParseCIDR(n.Subnet)
		if ip == nil || perr != nil || !subnet.Contains(ip) {
			return errs.Fail(errs.ExitUsage, "%q is not an address in network %s", rest[2], n.Name)
		}
		for _, v := range vmsOf(h) {
			if v.Network == n.Name && v.IP == ip.String() {
				return errs.Fail(errs.ExitFailed, "address %s is assigned to vm %s", ip, v.Name)
			}
		}
		if !util.ContainsString(n.IPReservations, ip.String()) {
			return errs.NotFound("IP reservation", ip.String())
		}
		n.IPReservations = util.RemoveString(n.IPReservations, ip.String())
		if err := Save(n); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", ip.String())
		return nil
	}
	return errs.Fail(errs.ExitUsage, cli.UsageNetworkIp)
}

// routeCmd implements koto network route ls|add|rm. ls reads the host table;
// add/rm apply host routes directly (root required by the kernel).
func routeCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageNetworkRouteC3Fc)
	}
	switch rest[0] {
	case "ls", "list":
		out, err := util.RunToolOut("ip", "route", "show")
		if err != nil {
			return err
		}
		util.Outf("%s", strings.TrimSpace(out))
		return nil
	case "add", "rm", "del":
		if len(rest) < 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageNetworkRoute, rest[0])
		}
		if _, _, err := net.ParseCIDR(rest[1]); err != nil && rest[1] != "default" {
			return errs.Fail(errs.ExitUsage, "invalid route destination %q (want CIDR or default)", rest[1])
		}
		if err := util.RequireRoot("network route " + rest[0]); err != nil {
			return err
		}
		verb := rest[0]
		if verb == "rm" {
			verb = "del"
		}
		return util.RunTool("ip", append([]string{"route", verb}, rest[1:]...)...)
	}
	return errs.Fail(errs.ExitUsage, cli.UsageNetworkRouteCa10)
}

// isTapOrBridge checks sysfs: bridges have /sys/class/net/<n>/bridge,
// taps have tun_flags. Physical NICs (eth0) have neither.
func isTapOrBridge(name string) bool {
	if _, err := os.Stat("/sys/class/net/" + name + "/bridge"); err == nil {
		return true
	}
	if _, err := os.Stat("/sys/class/net/" + name + "/tun_flags"); err == nil {
		return true
	}
	return false
}
