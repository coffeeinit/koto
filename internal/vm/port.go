package vm

import (
	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/util"
)

// PortGroup implements koto port ls|publish|inspect|update|rm.
func PortGroup(rest []string) error {
	if len(rest) == 0 {
		rest = []string{"ls"} // spec §22: bare `koto port` is `koto port ls`
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls":
		if len(args) > 1 {
			return errs.Fail(errs.ExitUsage, cli.UsagePortLs)
		}
		for _, v := range List() {
			if len(args) == 1 && v.Name != args[0] {
				continue
			}
			for _, p := range v.Ports {
				util.Outf("%s:%s", v.Name, p.String())
			}
		}
		return nil
	case "publish":
		return portPublish(args)
	case "inspect":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsagePortInspect)
		}
		v, p, _, err := findPort(args[0])
		if err != nil {
			return err
		}
		util.Outf("%s %s", v.Name, p.String())
		return nil
	case "update":
		return portUpdate(args)
	case "rm":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsagePortRm)
		}
		return portRemove(args[0])
	}
	// Spec/Docker form: bare `koto port NAME` lists that VM's ports.
	if len(args) == 0 {
		if _, err := Load(verb); err == nil {
			return PortGroup([]string{"ls", verb})
		}
		return errs.NotFound("vm", verb)
	}
	return errs.Fail(errs.ExitUsage, "unknown port command %q", verb)
}

// PortForward implements koto port-forward VM HOST:GUEST, a shortcut for publish.
func PortForward(rest []string) error {
	if len(rest) != 2 {
		return errs.Fail(errs.ExitUsage, cli.UsagePortForward)
	}
	return PortGroup(append([]string{"publish"}, rest...))
}

// checkPortConflict fails if pm claims a host endpoint another published
// port already holds. excludeVM/excludeIndex skip the port being updated
// (pass -1 to exclude nothing). Bind IPs are honoured: the same host port
// on two different specific IPs does not conflict, a wildcard bind does.
func checkPortConflict(pm network.PortMap, excludeVM string, excludeIndex int) error {
	for _, other := range List() {
		for i, existing := range other.Ports {
			if other.Name == excludeVM && i == excludeIndex {
				continue
			}
			if network.PortsConflict(existing, pm) {
				return errs.Fail(errs.ExitFailed, "host port %s is already published by vm %s", pm.String(), other.Name)
			}
		}
	}
	return nil
}

// liveNetwork returns the network of a running/paused VM for live rule
// changes, or (nil, nil) when the VM is not running and only its record
// needs updating. It validates everything that can fail before any live
// rule is touched.
func liveNetwork(v *KotoVM) (*network.Network, error) {
	if v.State != "running" && v.State != "paused" {
		return nil, nil
	}
	if v.IP == "" || v.Network == "" || v.Network == "none" {
		return nil, errs.Fail(errs.ExitFailed, "vm %s has no network address for port forwarding", v.Name)
	}
	return network.Load(v.Network)
}

func portPublish(args []string) error {
	if len(args) != 2 {
		return errs.Fail(errs.ExitUsage, cli.UsagePortPublish)
	}
	lock, err := lockPorts()
	if err != nil {
		return err
	}
	defer unlockPorts(lock)
	v, err := Load(args[0])
	if err != nil {
		return err
	}
	pm, err := network.ParsePort(args[1])
	if err != nil {
		return err
	}
	if err := checkPortConflict(pm, "", -1); err != nil {
		return err
	}
	n, err := liveNetwork(v)
	if err != nil {
		return err
	}
	if n != nil {
		rules, err := network.PortRulesUp([]network.PortMap{pm}, v.IP, n)
		if err != nil {
			return err
		}
		pm = rules[0]
	}
	v.Ports = append(v.Ports, pm)
	if err := saveOrFail(v); err != nil {
		// Do not leak live DNAT rules for a port the record does not hold.
		_ = network.RemovePortRules(pm)
		return err
	}
	util.Outf("%s", pm.String())
	return nil
}

func portUpdate(args []string) error {
	if len(args) != 2 {
		return errs.Fail(errs.ExitUsage, cli.UsagePortUpdate)
	}
	lock, err := lockPorts()
	if err != nil {
		return err
	}
	defer unlockPorts(lock)
	v, old, index, err := findPort(args[0])
	if err != nil {
		return err
	}
	pm, err := network.ParsePort(args[1])
	if err != nil {
		return err
	}
	if err := checkPortConflict(pm, v.Name, index); err != nil {
		return err
	}
	// Validate the live-network prerequisites before removing the old
	// rules, so a bad update cannot strand the VM with no forwarding.
	n, err := liveNetwork(v)
	if err != nil {
		return err
	}
	if n != nil {
		if err := network.RemovePortRules(old); err != nil {
			return err
		}
		rules, err := network.PortRulesUp([]network.PortMap{pm}, v.IP, n)
		if err != nil {
			restorePortRules(v, n, old, index)
			return err
		}
		pm = rules[0]
	}
	v.Ports[index] = pm
	if err := saveOrFail(v); err != nil {
		if n != nil {
			_ = network.RemovePortRules(pm)
			restorePortRules(v, n, old, index)
		}
		return err
	}
	util.Outf("%s", pm.String())
	return nil
}

// restorePortRules best-effort re-installs the previous port's live rules
// after a failed update and records the fresh handles.
func restorePortRules(v *KotoVM, n *network.Network, old network.PortMap, index int) {
	old.Handles = nil
	rules, err := network.PortRulesUp([]network.PortMap{old}, v.IP, n)
	if err != nil {
		return
	}
	if index >= 0 && index < len(v.Ports) {
		v.Ports[index] = rules[0]
		_ = Save(v)
	}
}

func portRemove(id string) error {
	v, p, index, err := findPort(id)
	if err != nil {
		return err
	}
	n, err := liveNetwork(v)
	if err != nil {
		return err
	}
	if n != nil {
		if err := network.RemovePortRules(p); err != nil {
			return err
		}
	}
	v.Ports = append(v.Ports[:index], v.Ports[index+1:]...)
	if err := saveOrFail(v); err != nil {
		if n != nil {
			// The record still lists the port; put its rules back.
			p.Handles = nil
			if rules, rerr := network.PortRulesUp([]network.PortMap{p}, v.IP, n); rerr == nil {
				if cur, lerr := Load(v.Name); lerr == nil {
					for i := range cur.Ports {
						if network.PortsConflict(cur.Ports[i], p) && cur.Ports[i].Guest == p.Guest {
							cur.Ports[i].Handles = rules[0].Handles
						}
					}
					_ = Save(cur)
				}
			}
		}
		return err
	}
	util.Outf("%s", p.String())
	return nil
}

// findPort looks up a published port by HOST, HOST/PROTO or
// HOST_IP:HOST[/PROTO] across all VMs.
func findPort(id string) (*KotoVM, network.PortMap, int, error) {
	hostIP, host, proto, err := parsePortID(id)
	if err != nil {
		return nil, network.PortMap{}, -1, err
	}
	var foundVM *KotoVM
	var found network.PortMap
	foundIndex := -1
	count := 0
	for _, v := range List() {
		for i, p := range v.Ports {
			if p.Host == host && (proto == "" || p.Proto == proto) &&
				(hostIP == "" || p.HostIP == hostIP) {
				foundVM, found, foundIndex = v, p, i
				count++
			}
		}
	}
	if count == 0 {
		return nil, network.PortMap{}, -1, errs.NotFound("port", id)
	}
	if count > 1 {
		return nil, network.PortMap{}, -1, errs.Fail(errs.ExitUsage, "port ID %q is ambiguous; use HOST/tcp, HOST/udp or HOST_IP:HOST/tcp", id)
	}
	return foundVM, found, foundIndex, nil
}
