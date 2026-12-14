package snapshot

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/fc"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
)

// Group implements koto snapshot <verb>.
func Group(rest []string, h Hooks) error {
	if len(rest) == 0 {
		fmt.Print(cli.UsageByCmd["snapshot"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "create":
		return create(args, h)
	case "inspect":
		return inspect(args, h)
	case "export":
		return export(args, h)
	case "import":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto snapshot import FILE")
		}
		return importArchive(args[0], h)
	case "prune":
		return prune(h)
	case "ls":
		return ls(args, h)
	case "restore":
		return restore(args, h)
	case "rm":
		return removeSnap(args)
	case "-h", "--help", "help":
		fmt.Print(cli.UsageByCmd["snapshot"])
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown snapshot command %q. usage: koto snapshot <create|ls|restore|rm>", verb)
}

func create(args []string, h Hooks) error {
	var label string
	fs := cli.NewFlags()
	fs.Str("label,name", &label)
	args, err := fs.Parse(args, "usage: koto snapshot create NAME [--label L]\n")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto snapshot create NAME [--label L]")
	}
	v, err := loadVM(h, args[0])
	if err != nil {
		return err
	}
	if v.State != "running" {
		return errs.Fail(errs.ExitFailed, "vm %s is not running", v.Name)
	}
	if label == "" {
		label = "snap-" + time.Now().UTC().Format("20060102-150405")
	}
	if err := util.ValidName("snapshot", label); err != nil {
		return err
	}
	snap := snapDir(v.Name, label)
	if util.FileExists(snap) {
		return errs.Fail(errs.ExitFailed, "snapshot %q already exists for vm %s", label, v.Name)
	}
	if err := os.MkdirAll(snap, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	client := fc.NewClient(apiSock(v.Name))
	if err := client.Do("PATCH", "/vm", map[string]any{"state": "Paused"}); err != nil {
		return err
	}
	err = client.Do("PUT", "/snapshot/create", map[string]any{
		"snapshot_type": "Full",
		"snapshot_path": filepath.Join(snap, "vmstate"),
		"mem_file_path": filepath.Join(snap, "mem"),
	})
	resumeErr := client.Do("PATCH", "/vm", map[string]any{"state": "Resumed"})
	if err != nil {
		_ = os.RemoveAll(snap)
		return err
	}
	if resumeErr != nil {
		return resumeErr
	}
	meta := Meta{VM: v.Name, Label: label, Created: util.NowStamp(), Image: v.Image, CPUs: v.CPUs, MemoryMiB: v.MemoryMiB, Size: util.DirSize(snap)}
	if err := util.WriteJSON(filepath.Join(snap, "snapshot.json"), &meta); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("snapshot", v.Name+"/"+label, "create", "")
	util.Outf("%s", label)
	return nil
}

func inspect(args []string, h Hooks) error {
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto snapshot inspect ID")
	}
	for _, vmName := range h.names() {
		for _, m := range listFor(vmName) {
			if m.Label == args[0] || vmName+"/"+m.Label == args[0] {
				return cli.InspectObjects([]any{m}, "")
			}
		}
	}
	return errs.NotFound("snapshot", args[0])
}

func ls(args []string, h Hooks) error {
	var lf cli.ListFlags
	fs := cli.NewFlags()
	cli.AddListFlags(fs, &lf)
	args, err := fs.Parse(args, "usage: koto snapshot ls [NAME]\n")
	if err != nil {
		return err
	}
	var names []string
	if len(args) == 1 {
		if _, err := loadVM(h, args[0]); err != nil {
			return err
		}
		names = []string{args[0]}
	} else {
		names = h.names()
	}
	var rows []map[string]any
	for _, n := range names {
		for _, m := range listFor(n) {
			rows = append(rows, map[string]any{
				"VM": n, "Label": m.Label, "Created": util.Ago(m.Created),
				"Image": m.Image, "Size": util.HumanSize(m.Size),
			})
		}
	}
	cols := []cli.Column{{Key: "VM", Header: "VM"}, {Key: "Label", Header: "LABEL"}, {Key: "Image", Header: "IMAGE"}, {Key: "Size", Header: "SIZE"}, {Key: "Created", Header: "CREATED"}}
	return cli.RenderRows(rows, cols, lf, "Label")
}

func restore(args []string, h Hooks) error {
	var label string
	fs := cli.NewFlags()
	fs.Str("label,name", &label)
	args, err := fs.Parse(args, "usage: koto snapshot restore NAME --label L\n")
	if err != nil {
		return err
	}
	if len(args) != 1 || label == "" {
		return errs.Fail(errs.ExitUsage, "usage: koto snapshot restore NAME --label L")
	}
	v, err := loadVM(h, args[0])
	if err != nil {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "stop vm %s before restoring a snapshot", v.Name)
	}
	if !util.FileExists(filepath.Join(snapDir(v.Name, label), "vmstate")) {
		return errs.NotFound("snapshot", v.Name+"/"+label)
	}
	if err := util.RequireRoot("snapshot restore"); err != nil {
		return err
	}
	if h.PrepareRestore != nil {
		if err := h.PrepareRestore(v.Name); err != nil {
			return err
		}
	}
	log, err := os.OpenFile(supLog(v.Name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer log.Close()
	cmd := exec.Command(util.SelfPath(), "supervisor", v.Name, "restore", label)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return errs.Fail(errs.ExitHost, "cannot start supervisor: %v", err)
	}
	go func() { _ = cmd.Wait() }()
	state.EmitEvent("snapshot", v.Name+"/"+label, "restore", "")
	util.Outf("%s", v.Name)
	return nil
}

func removeSnap(args []string) error {
	var label string
	var force bool
	fs := cli.NewFlags()
	fs.Str("label,name", &label)
	fs.Bool("f,force", &force)
	args, err := fs.Parse(args, "usage: koto snapshot rm NAME --label L [-f]\n")
	if err != nil {
		return err
	}
	if len(args) != 1 || label == "" {
		return errs.Fail(errs.ExitUsage, "usage: koto snapshot rm NAME --label L")
	}
	snap := snapDir(args[0], label)
	if !util.FileExists(snap) {
		return errs.NotFound("snapshot", args[0]+"/"+label)
	}
	if err := util.Confirm(force, "remove snapshot "+args[0]+"/"+label); err != nil {
		return err
	}
	if err := os.RemoveAll(snap); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("snapshot", args[0]+"/"+label, "rm", "")
	util.Outf("%s", label)
	return nil
}

func prune(h Hooks) error {
	count := 0
	for _, vmName := range h.names() {
		dir := filepath.Join(vmDir(vmName), "snapshots")
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
			count++
		}
	}
	util.Outf("removed %d snapshots", count)
	return nil
}

// loadVM uses the hook and makes the error clear when no hook is set.
func loadVM(h Hooks, name string) (*VMInfo, error) {
	if h.Load == nil {
		return nil, errs.Fail(errs.ExitHost, "snapshot commands need the VM package hooks")
	}
	return h.Load(name)
}
