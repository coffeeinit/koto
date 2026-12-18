// Package profile holds VM presets/profiles and their commands.
//
// A preset is a reusable VM configuration (v1 spec section 20): vCPU
// count, memory, kernel, root filesystem (image + rootfs format), boot
// arguments, network and extra drives. `koto profile` is the same store
// used as the default size for run/create; `koto preset` is the spec
// name. Resource references (kernel/rootfs/network/drive paths) are
// stored as given and resolved/validated when the preset is applied to
// a VM (koto vm preset apply), so a preset may be created before the
// kernel, image or network it names exists.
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

// Drive is one extra drive in a preset: a host file attached to the VM.
type Drive struct {
	ID       string `json:"ID"`
	Path     string `json:"Path"`            // host file (raw/ext4/squashfs image)
	Mount    string `json:"Mount,omitempty"` // guest mount point, optional
	ReadOnly bool   `json:"ReadOnly,omitempty"`
}

// Profile is one preset. Empty optional fields leave the VM's current
// value unchanged when the preset is applied.
type Profile struct {
	Name         string  `json:"Name"`
	CPUs         int     `json:"CPUs"`
	MemoryMiB    int     `json:"MemoryMiB"`
	Kernel       string  `json:"Kernel,omitempty"`       // installed kernel name or vmlinux path
	Rootfs       string  `json:"Rootfs,omitempty"`       // image reference used as root filesystem
	RootfsFormat string  `json:"RootfsFormat,omitempty"` // squashfs | ext4
	BootArgs     string  `json:"BootArgs,omitempty"`
	Network      string  `json:"Network,omitempty"` // network name or "none"
	Drives       []Drive `json:"Drives,omitempty"`
	Created      string  `json:"Created"`
}

// ParseDrive parses one --drive value: ID=PATH[:ro], with an optional
// guest mount point as ID=PATH@MOUNT[:ro].
func ParseDrive(spec string) (Drive, error) {
	id, rest, ok := strings.Cut(spec, "=")
	if !ok || id == "" || rest == "" {
		return Drive{}, errs.Fail(errs.ExitUsage, "invalid --drive %q (want ID=PATH[:ro] or ID=PATH@MOUNT[:ro])", spec)
	}
	if err := util.ValidName("drive", id); err != nil {
		return Drive{}, err
	}
	d := Drive{ID: id}
	if strings.HasSuffix(rest, ":ro") {
		d.ReadOnly = true
		rest = strings.TrimSuffix(rest, ":ro")
	} else if strings.HasSuffix(rest, ":rw") {
		rest = strings.TrimSuffix(rest, ":rw")
	}
	if path, mount, found := strings.Cut(rest, "@"); found {
		d.Path, d.Mount = path, mount
		if !strings.HasPrefix(d.Mount, "/") {
			return Drive{}, errs.Fail(errs.ExitUsage, "invalid --drive %q: mount point must be absolute", spec)
		}
	} else {
		d.Path = rest
	}
	if d.Path == "" {
		return Drive{}, errs.Fail(errs.ExitUsage, "invalid --drive %q (want ID=PATH[:ro])", spec)
	}
	return d, nil
}

// Validate checks the fields that can be checked without resolving
// host resources.
func (p *Profile) Validate() error {
	if p.CPUs < 1 || p.CPUs > 64 {
		return errs.Fail(errs.ExitUsage, "invalid --cpus %d (1..64, Firecracker 1.19 max)", p.CPUs)
	}
	if p.MemoryMiB < 16 {
		return errs.Fail(errs.ExitUsage, "invalid --memory %dMiB (minimum 16MiB)", p.MemoryMiB)
	}
	switch p.RootfsFormat {
	case "", "squashfs", "ext4":
	default:
		return errs.Fail(errs.ExitUsage, "invalid --rootfs-format %q (squashfs|ext4)", p.RootfsFormat)
	}
	if p.Network != "" && p.Network != "none" {
		if err := util.ValidName("network", p.Network); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for _, d := range p.Drives {
		if seen[d.ID] {
			return errs.Fail(errs.ExitUsage, "duplicate --drive id %q", d.ID)
		}
		seen[d.ID] = true
	}
	return nil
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
		return create(args, true)
	case "ls", "list":
		return ls(args)
	case "use":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageProfileUse)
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
			return errs.Fail(errs.ExitUsage, cli.UsageProfileInspect)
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

// create implements profile/preset create. requireSize is true for
// `koto profile create` (the run/create default size must be explicit);
// `koto preset create` defaults to 1 vCPU / 256MiB so a preset can
// carry only e.g. a kernel, rootfs and network.
func create(args []string, requireSize bool) error {
	var cpus int
	var memory, kernelRef, rootfs, rootfsFormat, bootArgs, network string
	var driveSpecs []string
	var force bool
	fs := cli.NewFlags()
	fs.Int("cpus", &cpus)
	fs.Str("memory", &memory)
	fs.Str("kernel", &kernelRef)
	fs.Str("rootfs,image", &rootfs)
	fs.Str("rootfs-format,fs,format", &rootfsFormat)
	fs.Str("boot-args", &bootArgs)
	fs.Str("network", &network)
	fs.Slice("drive", &driveSpecs)
	fs.Bool("f,force", &force)
	args, err := fs.Parse(args, cli.UsagePresetCreate)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsagePresetCreate)
	}
	if requireSize && (cpus < 1 || memory == "") {
		return errs.Fail(errs.ExitUsage, cli.UsageProfileCreate)
	}
	if err := util.ValidName("preset", args[0]); err != nil {
		return err
	}
	if !force && util.FileExists(pathOf(args[0])) {
		return errs.Fail(errs.ExitFailed, "preset %q already exists (pass --force to overwrite)", args[0])
	}
	if cpus == 0 {
		cpus = 1
	}
	mib := 256
	if memory != "" {
		mib, err = util.ParseMemory(memory)
		if err != nil {
			return err
		}
	}
	p := &Profile{
		Name: args[0], CPUs: cpus, MemoryMiB: mib,
		Kernel: kernelRef, Rootfs: rootfs,
		RootfsFormat: strings.ToLower(rootfsFormat),
		BootArgs:     bootArgs, Network: network,
		Created: util.NowStamp(),
	}
	for _, spec := range driveSpecs {
		d, err := ParseDrive(spec)
		if err != nil {
			return err
		}
		p.Drives = append(p.Drives, d)
	}
	if err := p.Validate(); err != nil {
		return err
	}
	if err := util.WriteJSON(pathOf(p.Name), p); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("preset", p.Name, "create", "")
	util.Outf("%s", p.Name)
	return nil
}

func ls(args []string) error {
	var lf cli.ListFlags
	fs := cli.NewFlags()
	cli.AddListFlags(fs, &lf)
	args, err := fs.Parse(args, cli.UsageProfileLs)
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
			"Kernel": p.Kernel, "Rootfs": p.Rootfs, "RootfsFormat": p.RootfsFormat,
			"Network": p.Network,
			"InUse":   p.Name == current, "Created": util.Ago(p.Created),
		})
	}
	cols := []cli.Column{{Key: "Name", Header: "NAME"}, {Key: "CPUs", Header: "CPUS"}, {Key: "Memory", Header: "MEMORY"}, {Key: "Kernel", Header: "KERNEL"}, {Key: "Rootfs", Header: "ROOTFS"}, {Key: "Network", Header: "NETWORK"}, {Key: "InUse", Header: "IN USE"}}
	return cli.RenderRows(rows, cols, lf, "Name")
}

// PresetGroup implements koto preset <ls|create|inspect|rm>. A preset is a profile.
func PresetGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsagePreset)
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls", "list":
		return Group([]string{"ls"})
	case "create":
		return create(args, false)
	case "inspect":
		return Group(append([]string{"inspect"}, args...))
	case "rm":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsagePresetRm)
		}
		p := pathOf(args[0])
		if !util.FileExists(p) {
			return errs.NotFound("preset", args[0])
		}
		if err := os.Remove(p); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		if cfg := config.LoadHostConfig(); cfg.Profile == args[0] {
			cfg.Profile = ""
			_ = config.SaveHostConfig(cfg)
		}
		state.EmitEvent("preset", args[0], "rm", "")
		util.Outf("%s", args[0])
		return nil
	default:
		return errs.Fail(errs.ExitUsage, "unknown preset command %q", verb)
	}
}
