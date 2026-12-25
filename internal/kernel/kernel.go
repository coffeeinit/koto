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

// Group implements koto kernel <verb>: read-only ls|inspect|verify.
// Kernel CRUD was removed (dispatch clear-errors it too): install.sh
// registers the shared /var/koto/vmlinux.
func Group(rest []string) error {
	if len(rest) == 0 {
		fmt.Print(cli.UsageByCmd["kernel"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls", "list":
		return ls(args)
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
	case "-h", "--help", "help":
		fmt.Print(cli.UsageByCmd["kernel"])
		return nil
	case "add", "install", "use", "rm", "remove":
		return errs.Fail(errs.ExitUsage, "kernel %s removed: kernel CRUD removed; install.sh registers the shared /var/koto/vmlinux; read-only: koto kernel ls|inspect|verify", verb)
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
