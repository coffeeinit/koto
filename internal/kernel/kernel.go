// Package kernel holds the guest kernel records and the koto kernel commands.
package kernel

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/config"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Kernel is one stored guest kernel.
type Kernel struct {
	ID      string `json:"ID,omitempty"`
	Name    string `json:"Name"`
	Version string `json:"Version,omitempty"`
	Path    string `json:"Path"`
	Digest  string `json:"Digest"`
	Created string `json:"Created"`
}

func dirOf(name string) string { return state.StatePath("kernels", name) }

// Load reads a kernel record by canonical name or unique ID
// prefix. Exact name wins; an ambiguous prefix errors naming every
// candidate. Callers must use the returned Name, not the raw ref.
func Load(name string) (*Kernel, error) {
	if err := util.ValidName("kernel", name); err != nil {
		return nil, err
	}
	var k Kernel
	if err := util.ReadJSON(filepath.Join(dirOf(name), "kernel.json"), &k); err == nil {
		k.Name = name
		return &k, nil
	}
	byName := map[string]*Kernel{}
	var refs []util.IDRef
	for _, cand := range List() {
		byName[cand.Name] = cand
		refs = append(refs, util.IDRef{Name: cand.Name, ID: cand.ID})
	}
	match, found, err := util.ResolveID("kernel", name, refs)
	if err != nil {
		return nil, err
	}
	if found {
		return byName[match.Name], nil
	}
	return nil, errs.NotFound("kernel", name)
}

// List returns every kernel record, sorted by name.
func List() []*Kernel {
	var out []*Kernel
	entries, _ := os.ReadDir(state.StatePath("kernels"))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var k Kernel
		if util.ReadJSON(filepath.Join(dirOf(e.Name()), "kernel.json"), &k) == nil {
			k.Name = e.Name()
			if k.ID == "" {
				k.ID = util.NewID()
				_ = util.WriteJSON(filepath.Join(dirOf(e.Name()), "kernel.json"), &k)
			}
			out = append(out, &k)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

// Group implements koto kernel <verb>.
func Group(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(cli.UsageByCmd["kernel"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "add":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageKernelAdd)
		}
		return install("kernel-"+util.RandSuffix(6), args[0], "")
	case "rm":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageKernelRm)
		}
		return remove(args[0], true)
	case "ls", "list":
		return ls(args)
	case "install":
		var file, version string
		fs := cli.NewFlags()
		fs.Str("file", &file)
		fs.Str("version", &version)
		args, err := fs.Parse(args, cli.UsageKernelInstallFdc3)
		if err != nil {
			return err
		}
		if len(args) != 1 || file == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageKernelInstall)
		}
		return install(args[0], file, version)
	case "inspect":
		if len(args) == 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageKernelInspect)
		}
		var objs []any
		for _, a := range args {
			k, err := Load(a)
			if err != nil {
				return err
			}
			objs = append(objs, k)
		}
		return cli.InspectObjects(objs, "")
	case "verify":
		return verify(args)
	case "use":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageKernelUse)
		}
		k, err := Load(args[0])
		if err != nil {
			return err
		}
		cfg := config.LoadHostConfig()
		cfg.Kernel = k.Path
		if err := config.SaveHostConfig(cfg); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", k.Name)
		return nil
	case "remove":
		var force bool
		fs := cli.NewFlags()
		fs.Bool("f,force", &force)
		args, err := fs.Parse(args, cli.UsageKernelRemove)
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageKernelRemove9289)
		}
		return remove(args[0], force)
	case "-h", "--help", "help":
		fmt.Print(cli.UsageByCmd["kernel"])
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown kernel command %q. Run koto help kernel.", verb)
}

func ls(args []string) error {
	var lf cli.ListFlags
	fs := cli.NewFlags()
	cli.AddListFlags(fs, &lf)
	args, err := fs.Parse(args, cli.UsageKernelLs)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "kernel ls takes no arguments")
	}
	current := config.KernelPath()
	var rows []map[string]any
	for _, k := range List() {
		rows = append(rows, map[string]any{
			"ID": util.ShortID(k.ID), "FullID": k.ID, "Name": k.Name, "Version": k.Version, "InUse": k.Path == current,
			"Created": util.Ago(k.Created), "Path": k.Path,
		})
	}
	cols := []cli.Column{{Key: "ID", Header: "ID"}, {Key: "Name", Header: "NAME"}, {Key: "Version", Header: "VERSION"}, {Key: "InUse", Header: "IN USE"}, {Key: "Created", Header: "CREATED"}}
	return cli.RenderRows(rows, cols, lf, "FullID")
}

// install copies a kernel file into the store and writes its record.
func install(name, file, version string) error {
	if err := util.ValidName("kernel", name); err != nil {
		return err
	}
	if !util.FileExists(file) {
		return errs.NotFound("kernel file", file)
	}
	// One physical vmlinux per digest: if the same kernel is already
	// stored under another name, hardlink to it instead of copying.
	// Every VM references the shared path; the jailer hardlinks it
	// into the chroot, so N VMs still mean one kernel file on disk.
	digest, err := util.SHA256File(file)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	dst := filepath.Join(dirOf(name), "vmlinux")
	src := file
	for _, k := range List() {
		if k.Digest == digest && k.Name != name && util.FileExists(k.Path) {
			src = k.Path
			break
		}
	}
	if src == file {
		if err := util.CloneFile(file, dst, 0o644); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
	} else if err := util.LinkOrClone(src, dst, 0o644); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	// Jailer uid must read the kernel in the chroot. Hardlinks share
	// one inode, so repair mode here for old 0600 installs too.
	_ = os.Chmod(dst, 0o644)
	// Reinstalling over an existing kernel keeps its identity:
	// same name, same ID, so ID references survive an upgrade.
	id, created := util.NewID(), util.NowStamp()
	if existing, err := Load(name); err == nil {
		id, created = existing.ID, existing.Created
		if version == "" {
			version = existing.Version
		}
	}
	k := &Kernel{ID: id, Name: name, Version: version, Path: dst, Digest: digest, Created: created}
	if err := util.WriteJSON(filepath.Join(dirOf(name), "kernel.json"), k); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("kernel", name, "install", version)
	util.Outf("%s", name)
	return nil
}

// verify checks the digest and the ELF header of one kernel.
func verify(args []string) error {
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageKernelVerify)
	}
	k, err := Load(args[0])
	if err != nil {
		return err
	}
	digest, err := util.SHA256File(k.Path)
	if err != nil || digest != k.Digest {
		return errs.Fail(errs.ExitFailed, "kernel %s: sha256 does not match", k.Name)
	}
	util.Outf("ok  sha256 matches")
	f, err := os.Open(k.Path)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	magic := make([]byte, 4)
	_, _ = io.ReadFull(f, magic)
	f.Close()
	if string(magic) != "\x7fELF" {
		return errs.Fail(errs.ExitFailed, "kernel %s: not an ELF file (Firecracker wants an uncompressed vmlinux)", k.Name)
	}
	util.Outf("ok  ELF kernel image")
	return nil
}

// remove deletes a kernel from the store. The default kernel is refused unless force is set.
func remove(name string, force bool) error {
	k, err := Load(name)
	if err != nil {
		return err
	}
	if k.Path == config.KernelPath() && !force {
		return errs.Fail(
			errs.ExitFailed,
			"kernel %s is the current default; koto kernel use another one first",
			k.Name,
		)
	}
	if err := util.Confirm(force, "remove kernel "+k.Name); err != nil {
		return err
	}
	if err := os.RemoveAll(dirOf(k.Name)); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("kernel", k.Name, "remove", "")
	util.Outf("%s", k.Name)
	return nil
}
