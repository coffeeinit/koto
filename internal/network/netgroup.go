package network

import (
	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// GroupCmd implements koto network group create|ls|inspect|attach|detach|rm.
func GroupCmd(rest []string, h Hooks) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto network group <create|ls|inspect|attach|detach|rm>")
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls", "list":
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto network group ls")
		}
		var rows []map[string]any
		for _, g := range ListGroups() {
			rows = append(rows, map[string]any{"Name": g.Name, "VMs": joinComma(g.VMs), "Created": util.Ago(g.Created)})
		}
		return cli.RenderRows(rows, []cli.Column{{Key: "Name", Header: "NAME"}, {Key: "VMs", Header: "VMS"}, {Key: "Created", Header: "CREATED"}}, cli.ListFlags{}, "Name")
	case "create":
		var vms []string
		fs := cli.NewFlags()
		fs.Slice("vms", &vms)
		args, err := fs.Parse(args, "usage: koto network group create NAME [--vms VM,...]")
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto network group create NAME [--vms VM,...]")
		}
		if err := util.ValidName("network group", args[0]); err != nil {
			return err
		}
		if _, err := LoadGroup(args[0]); err == nil {
			return errs.Fail(errs.ExitFailed, "network group %q already exists", args[0])
		}
		g := &NetworkGroup{Name: args[0], Created: util.NowStamp()}
		known := map[string]bool{}
		for _, v := range vmsOf(h) {
			known[v.Name] = true
		}
		for _, entry := range vms {
			for _, name := range splitComma(entry) {
				if name == "" {
					continue
				}
				if !known[name] {
					return errs.NotFound("vm", name)
				}
				g.VMs = util.AppendUnique(g.VMs, name)
			}
		}
		if err := SaveGroup(g); err != nil {
			return err
		}
		util.Outf("%s", g.Name)
		return nil
	case "inspect":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto network group inspect NAME")
		}
		g, err := LoadGroup(args[0])
		if err != nil {
			return err
		}
		return cli.InspectObjects([]any{g}, "")
	case "attach", "detach":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto network group %s NAME VM", verb)
		}
		g, err := LoadGroup(args[0])
		if err != nil {
			return err
		}
		known := false
		for _, v := range vmsOf(h) {
			if v.Name == args[1] {
				known = true
			}
		}
		if !known {
			return errs.NotFound("vm", args[1])
		}
		if verb == "attach" {
			if util.ContainsString(g.VMs, args[1]) {
				return errs.Fail(errs.ExitFailed, "vm %s is already in network group %s", args[1], g.Name)
			}
			g.VMs = append(g.VMs, args[1])
		} else {
			if !util.ContainsString(g.VMs, args[1]) {
				return errs.Fail(errs.ExitFailed, "vm %s is not in network group %s", args[1], g.Name)
			}
			g.VMs = util.RemoveString(g.VMs, args[1])
		}
		if err := SaveGroup(g); err != nil {
			return err
		}
		util.Outf("%s", args[1])
		return nil
	case "rm":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto network group rm NAME")
		}
		if _, err := LoadGroup(args[0]); err != nil {
			return err
		}
		if err := RemoveGroupFile(args[0]); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", args[0])
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown network group command %q", verb)
}

func splitComma(s string) []string {
	var out []string
	cur := ""
	for _, c := range s {
		if c == ',' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(c)
	}
	return append(out, cur)
}
