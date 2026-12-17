// Package profile holds the size presets (CPUs and memory) and their commands.
package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/config"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Profile is one size preset.
type Profile struct {
	Name      string `json:"Name"`
	CPUs      int    `json:"CPUs"`
	MemoryMiB int    `json:"MemoryMiB"`
	Created   string `json:"Created"`
}

func pathOf(name string) string { return state.StatePath("profiles", name+".json") }

// Load reads a profile by name.
func Load(name string) (*Profile, error) {
	if err := util.ValidName("profile", name); err != nil {
		return nil, err
	}
	var p Profile
	if err := util.ReadJSON(pathOf(name), &p); err != nil {
		return nil, errs.NotFound("profile", name)
	}
	return &p, nil
}

// List returns every profile, sorted by name.
func List() []*Profile {
	var out []*Profile
	entries, _ := os.ReadDir(state.StatePath("profiles"))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var p Profile
		if util.ReadJSON(filepath.Join(state.StatePath("profiles"), e.Name()), &p) == nil {
			out = append(out, &p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Group implements koto profile <verb>.
func Group(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(cli.UsageByCmd["profile"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "create":
		return create(args)
	case "ls", "list":
		return ls(args)
	case "use":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto profile use NAME")
		}
		p, err := Load(args[0])
		if err != nil {
			return err
		}
		cfg := config.LoadHostConfig()
		cfg.Profile = p.Name
		if err := config.SaveHostConfig(cfg); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", p.Name)
		return nil
	case "inspect":
		if len(args) == 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto profile inspect NAME...")
		}
		var objs []any
		for _, a := range args {
			p, err := Load(a)
			if err != nil {
				return err
			}
			objs = append(objs, p)
		}
		return cli.InspectObjects(objs, "")
	case "-h", "--help", "help":
		fmt.Print(cli.UsageByCmd["profile"])
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown profile command %q. usage: koto profile <create|ls|use|inspect>", verb)
}

func create(args []string) error {
	var cpus int
	var memory string
	fs := cli.NewFlags()
	fs.Int("cpus", &cpus)
	fs.Str("memory", &memory)
	args, err := fs.Parse(args, "usage: koto profile create NAME --cpus N --memory MiB\n")
	if err != nil {
		return err
	}
	if len(args) != 1 || cpus < 1 || memory == "" {
		return errs.Fail(errs.ExitUsage, "usage: koto profile create NAME --cpus N --memory MiB")
	}
	if err := util.ValidName("profile", args[0]); err != nil {
		return err
	}
	mib, err := util.ParseMemory(memory)
	if err != nil {
		return err
	}
	p := &Profile{Name: args[0], CPUs: cpus, MemoryMiB: mib, Created: util.NowStamp()}
	if err := util.WriteJSON(pathOf(p.Name), p); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("profile", p.Name, "create", "")
	util.Outf("%s", p.Name)
	return nil
}

func ls(args []string) error {
	var lf cli.ListFlags
	fs := cli.NewFlags()
	cli.AddListFlags(fs, &lf)
	args, err := fs.Parse(args, "usage: koto profile ls\n")
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "profile ls takes no arguments")
	}
	current := config.LoadHostConfig().Profile
	var rows []map[string]any
	for _, p := range List() {
		rows = append(rows, map[string]any{
			"Name": p.Name, "CPUs": p.CPUs, "Memory": fmt.Sprintf("%dMiB", p.MemoryMiB),
			"InUse": p.Name == current, "Created": util.Ago(p.Created),
		})
	}
	cols := []cli.Column{{Key: "Name", Header: "NAME"}, {Key: "CPUs", Header: "CPUS"}, {Key: "Memory", Header: "MEMORY"}, {Key: "InUse", Header: "IN USE"}}
	return cli.RenderRows(rows, cols, lf, "Name")
}

// PresetGroup implements koto preset <ls|create|inspect|rm>. A preset is a profile.
func PresetGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto preset <ls|create|inspect|rm>")
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls", "list":
		return Group([]string{"ls"})
	case "create":
		if len(args) < 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto preset create NAME")
		}
		return Group(append([]string{"create", args[0]}, args[1:]...))
	case "inspect":
		return Group(append([]string{"inspect"}, args...))
	case "rm":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto preset rm NAME")
		}
		p := pathOf(args[0])
		if !util.FileExists(p) {
			return errs.NotFound("preset", args[0])
		}
		if err := os.Remove(p); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", args[0])
		return nil
	default:
		return errs.Fail(errs.ExitUsage, "unknown preset command %q", verb)
	}
}
