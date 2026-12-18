package vm

import (
	"fmt"
	"os"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/volume"
)

// PSCmd implements koto ps.
func PSCmd(rest []string) error {
	var all bool
	var lf cli.ListFlags
	fs := cli.NewFlags()
	fs.Bool("a,all", &all)
	cli.AddListFlags(fs, &lf)
	fs.Plan("selector", "Label selectors are specified for v1 but not built yet; use --filter label=K=V.")
	args, err := fs.Parse(rest, cli.UsageByCmd["ps"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "ps takes no arguments")
	}
	var rows []map[string]any
	for _, v := range List() {
		if !all && v.State != "running" && v.State != "paused" {
			continue
		}
		rows = append(rows, map[string]any{
			"Name": v.Name, "Image": v.Image, "State": v.State,
			"CPUs": v.CPUs, "Memory": fmt.Sprintf("%dMiB", v.MemoryMiB),
			"Ports": v.PortsString(), "IP": v.IP, "Labels": v.Labels,
			"CreatedAt": v.CreatedAt,
		})
	}
	cols := []cli.Column{
		{Key: "Name", Header: "NAME"}, {Key: "Image", Header: "IMAGE"}, {Key: "State", Header: "STATE"},
		{Key: "CPUs", Header: "CPUS"}, {Key: "Memory", Header: "MEMORY"}, {Key: "Ports", Header: "PORTS"}, {Key: "IP", Header: "IP"},
	}
	return cli.RenderRows(rows, cols, lf, "Name")
}

// RmCmd implements koto rm [-f] NAME...
func RmCmd(rest []string, c Cmds) error {
	var force bool
	fs := cli.NewFlags()
	fs.Bool("f,force", &force)
	args, err := fs.Parse(rest, cli.UsageByCmd["rm"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageRm)
	}
	for _, name := range args {
		v, err := Load(name)
		if err != nil {
			return err
		}
		if v.Protected {
			return errs.Fail(errs.ExitFailed, "vm %s is protected; run koto vm unprotect %s first", name, name)
		}
		if v.State == "running" || v.State == "paused" {
			if !force {
				return errs.Fail(errs.ExitFailed, "vm %s is running; stop it first or use -f", name)
			}
			v.StopRequested = true
			_ = Save(v)
			if c.ForceKill != nil {
				c.ForceKill(v)
			}
			time.Sleep(500 * time.Millisecond)
			v, _ = Load(name)
		}
		if err := util.Confirm(force, "remove vm "+name); err != nil {
			return err
		}
		CleanupVM(v)
		util.Outf("%s", name)
	}
	return nil
}

// RenameCmd implements koto rename OLD NEW.
func RenameCmd(rest []string) error {
	args, err := cli.NewFlags().Parse(rest, cli.UsageByCmd["rename"])
	if err != nil {
		return err
	}
	if len(args) != 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageRename)
	}
	old, newName := args[0], args[1]
	v, err := Load(old)
	if err != nil {
		return err
	}
	if err := util.ValidName("vm", newName); err != nil {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "stop vm %s before renaming (its sockets and drives live under its name)", old)
	}
	if util.FileExists(JSONPath(newName)) {
		return errs.Fail(errs.ExitFailed, "vm %q already exists", newName)
	}
	if err := os.Rename(Dir(old), Dir(newName)); err != nil {
		return errs.Fail(errs.ExitFailed, "rename: %v", err)
	}
	v.Name = newName
	if err := Save(v); err != nil {
		return errs.Fail(errs.ExitFailed, "rename: %v", err)
	}
	if n, err := network.Load(v.Network); err == nil {
		n.Members = util.AppendUnique(util.RemoveString(n.Members, old), newName)
		_ = network.Save(n)
	}
	state.EmitEvent("vm", newName, "rename", "from "+old)
	util.Outf("%s", newName)
	return nil
}

// InspectCmd implements koto inspect [-f FORMAT] NAME... It looks at VMs, volumes, networks and images.
func InspectCmd(rest []string) error {
	var format, output string
	var asJSON bool
	fs := cli.NewFlags()
	fs.Str("f,format", &format)
	fs.Str("o,output", &output)
	fs.Bool("json", &asJSON)
	args, err := fs.Parse(rest, cli.UsageByCmd["inspect"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageInspect)
	}
	var objs []any
	for _, name := range args {
		if v, err := Load(name); err == nil {
			objs = append(objs, struct {
				*KotoVM
				GuestIP string `json:"GuestIP"`
			}{v, v.IP})
			continue
		}
		if vol, err := volume.Load(name); err == nil {
			objs = append(objs, vol)
			continue
		}
		if n, err := network.Load(name); err == nil {
			objs = append(objs, n)
			continue
		}
		if img, err := image.ResolveImage(name); err == nil {
			objs = append(objs, img)
			continue
		}
		return errs.NotFound("object", name)
	}
	if output != "" && output != "json" && output != "table" {
		return errs.Fail(errs.ExitUsage, "invalid -o/--output %q (want table or json)", output)
	}
	_ = asJSON // inspect is JSON by default; --json/-o json accepted for UI consistency
	return cli.InspectObjects(objs, format)
}
