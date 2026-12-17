package vm

import (
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/util"
)

// PortGroup implements koto port ls|publish|inspect|update|rm.
func PortGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto port <ls|publish|inspect|update|rm>")
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls":
		for _, v := range List() {
			for _, p := range v.Ports {
				util.Outf("%s:%d->%d/%s", v.Name, p.Host, p.Guest, p.Proto)
			}
		}
		return nil
	case "publish":
		return portPublish(args)
	case "inspect":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto port inspect ID (HOST or HOST/PROTO)")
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
			return errs.Fail(errs.ExitUsage, "usage: koto port rm ID")
		}
		v, p, index, err := findPort(args[0])
		if err != nil {
			return err
		}
		if v.State == "running" || v.State == "paused" {
			if err := network.RemovePortRules(p); err != nil {
				return err
			}
		}
		v.Ports = append(v.Ports[:index], v.Ports[index+1:]...)
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s", p.String())
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown port command %q", verb)
}

// PortForward implements koto port-forward VM HOST:GUEST, a shortcut for publish.
func PortForward(rest []string) error {
	if len(rest) != 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto port-forward VM HOST:GUEST")
	}
	return PortGroup(append([]string{"publish"}, rest...))
}

func portPublish(args []string) error {
	if len(args) != 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto port publish VM HOST:GUEST")
	}
	v, err := Load(args[0])
	if err != nil {
		return err
	}
	pm, err := network.ParsePort(args[1])
	if err != nil {
		return err
	}
	for _, other := range List() {
		for _, existing := range other.Ports {
			if existing.Host == pm.Host && existing.Proto == pm.Proto {
				return errs.Fail(errs.ExitFailed, "host port %d/%s is already published by vm %s", pm.Host, pm.Proto, other.Name)
			}
		}
	}
	if v.State == "running" || v.State == "paused" {
		if v.IP == "" || v.Network == "" || v.Network == "none" {
			return errs.Fail(errs.ExitFailed, "vm %s has no network address for port forwarding", v.Name)
		}
		n, err := network.Load(v.Network)
		if err != nil {
			return err
		}
		rules, err := network.PortRulesUp([]network.PortMap{pm}, v.IP, n)
		if err != nil {
			return err
		}
		pm = rules[0]
	}
	v.Ports = append(v.Ports, pm)
	if err := saveOrFail(v); err != nil {
		return err
	}
	util.Outf("%s", pm.String())
	return nil
}

func portUpdate(args []string) error {
	if len(args) != 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto port update ID HOST:GUEST[/PROTO]")
	}
	v, _, index, err := findPort(args[0])
	if err != nil {
		return err
	}
	pm, err := network.ParsePort(args[1])
	if err != nil {
		return err
	}
	for _, other := range List() {
		for i, existing := range other.Ports {
			if other.Name == v.Name && i == index {
				continue
			}
			if existing.Host == pm.Host && existing.Proto == pm.Proto {
				return errs.Fail(errs.ExitFailed, "host port %d/%s is already published by vm %s", pm.Host, pm.Proto, other.Name)
			}
		}
	}
	old := v.Ports[index]
	if v.State == "running" || v.State == "paused" {
		if err := network.RemovePortRules(old); err != nil {
			return err
		}
		if v.IP == "" || v.Network == "" || v.Network == "none" {
			return errs.Fail(errs.ExitFailed, "vm %s has no network address for port forwarding", v.Name)
		}
		n, err := network.Load(v.Network)
		if err != nil {
			return err
		}
		rules, err := network.PortRulesUp([]network.PortMap{pm}, v.IP, n)
		if err != nil {
			return err
		}
		pm = rules[0]
	}
	v.Ports[index] = pm
	if err := saveOrFail(v); err != nil {
		return err
	}
	util.Outf("%s", pm.String())
	return nil
}

// findPort looks up a published port by HOST or HOST/PROTO across all VMs.
func findPort(id string) (*KotoVM, network.PortMap, int, error) {
	host, proto, err := parsePortID(id)
	if err != nil {
		return nil, network.PortMap{}, -1, err
	}
	var foundVM *KotoVM
	var found network.PortMap
	foundIndex := -1
	count := 0
	for _, v := range List() {
		for i, p := range v.Ports {
			if p.Host == host && (proto == "" || p.Proto == proto) {
				foundVM, found, foundIndex = v, p, i
				count++
			}
		}
	}
	if count == 0 {
		return nil, network.PortMap{}, -1, errs.NotFound("port", id)
	}
	if count > 1 {
		return nil, network.PortMap{}, -1, errs.Fail(errs.ExitUsage, "port ID %q is ambiguous; use HOST/tcp or HOST/udp", id)
	}
	return foundVM, found, foundIndex, nil
}
