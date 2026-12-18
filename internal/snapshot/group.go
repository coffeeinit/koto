package snapshot

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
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
			return errs.Fail(errs.ExitUsage, cli.UsageSnapshotImport)
		}
		return importArchive(args[0], h)
	case "prune":
		return prune(args, h)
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
	return errs.Fail(errs.ExitUsage, "unknown snapshot command %q. usage: koto snapshot <create|ls|inspect|restore|export|import|prune|rm>", verb)
}

func create(args []string, h Hooks) error {
	var label string
	var diff, syncFiles bool
	fs := cli.NewFlags()
	fs.Str("label,name", &label)
	fs.Bool("diff", &diff)
	fs.Bool("sync-files", &syncFiles)
	args, err := fs.Parse(args, cli.UsageSnapshotCreate79Be)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageSnapshotCreate)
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
	snapType := "Full"
	if diff {
		snapType = "Diff"
	}
	client := fc.NewClient(apiSock(v.Name))
	if err := client.SetState("Paused"); err != nil {
		return err
	}
	err = client.CreateSnapshot(fc.SnapshotCreateParams{
		SnapshotType:      snapType,
		SnapshotPath:      filepath.Join(snap, "vmstate"),
		MemFilePath:       filepath.Join(snap, "mem"),
		SyncSnapshotFiles: syncFiles,
	})
	resumeErr := client.SetState("Resumed")
	if err != nil {
		_ = os.RemoveAll(snap)
		return err
	}
	if resumeErr != nil {
		return resumeErr
	}
	meta := Meta{VM: v.Name, Label: label, Type: snapType, Created: util.NowStamp(), Image: v.Image, CPUs: v.CPUs, MemoryMiB: v.MemoryMiB, Size: util.DirSize(snap), FirecrackerVersion: fc.TargetVersion, SnapshotVersion: SnapshotFormatVersion}
	if err := util.WriteJSON(filepath.Join(snap, "snapshot.json"), &meta); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("snapshot", v.Name+"/"+label, "create", "")
	util.Outf("%s", label)
	return nil
}

func inspect(args []string, h Hooks) error {
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageSnapshotInspect)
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
	args, err := fs.Parse(args, cli.UsageSnapshotLs)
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
			t := m.Type
			if t == "" {
				t = "Full"
			}
			rows = append(rows, map[string]any{
				"VM": n, "Label": m.Label, "Type": t, "Created": util.Ago(m.Created),
				"Image": m.Image, "Size": util.HumanSize(m.Size),
			})
		}
	}
	cols := []cli.Column{{Key: "VM", Header: "VM"}, {Key: "Label", Header: "LABEL"}, {Key: "Type", Header: "TYPE"}, {Key: "Image", Header: "IMAGE"}, {Key: "Size", Header: "SIZE"}, {Key: "Created", Header: "CREATED"}}
	return cli.RenderRows(rows, cols, lf, "Label")
}

func restore(args []string, h Hooks) error {
	var label, memBackend, memPath, hugePages, vsockOverride string
	var resume, clockRealtime, trackDirty, enableDiff bool
	var driveOverrides, pmemOverrides, netOverrides []string
	resume = true
	fs := cli.NewFlags()
	fs.Str("label,name", &label)
	fs.Bool("resume", &resume)
	fs.Str("mem-backend", &memBackend)
	fs.Str("mem-path", &memPath)
	fs.Bool("clock-realtime", &clockRealtime)
	fs.Str("huge-pages,hugepages", &hugePages)
	fs.Bool("track-dirty-pages", &trackDirty)
	fs.Bool("diff", &enableDiff)
	fs.Slice("drive-override", &driveOverrides)
	fs.Slice("pmem-override", &pmemOverrides)
	fs.Slice("network-override", &netOverrides)
	fs.Str("vsock-override", &vsockOverride)

	args, err := fs.Parse(args, cli.UsageSnapshotRestore3492)
	if err != nil {
		return err
	}
	if len(args) == 1 && label == "" {
		if vmName, snapLabel, ok := strings.Cut(args[0], "/"); ok && vmName != "" && snapLabel != "" {
			args[0], label = vmName, snapLabel
		}
	}
	if len(args) != 1 || label == "" {
		return errs.Fail(errs.ExitUsage, cli.UsageSnapshotRestore)
	}
	if memBackend == "" {
		memBackend = "File"
	}
	if memBackend != "File" && memBackend != "Uffd" && memBackend != "SharedMemfd" {
		return errs.Fail(errs.ExitUsage, "invalid --mem-backend %q (File, Uffd or SharedMemfd)", memBackend)
	}
	if hugePages != "" && hugePages != "Snapshot" && !fc.IsValidHugePages(hugePages) {
		return errs.Fail(errs.ExitUsage, "invalid --huge-pages %q (Snapshot, None, Transparent or 2M)", hugePages)
	}

	v, err := loadVM(h, args[0])
	if err != nil {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "stop vm %s before restoring a snapshot", v.Name)
	}
	snap := snapDir(v.Name, label)
	var meta Meta
	if readMeta(filepath.Join(snap, "snapshot.json"), &meta) == nil && meta.SnapshotVersion != "" && meta.SnapshotVersion != SnapshotFormatVersion {
		return errs.Fail(errs.ExitFailed, "snapshot %s/%s format %s is incompatible with Firecracker %s (snapshot format %s)", v.Name, label, meta.SnapshotVersion, fc.TargetVersion, SnapshotFormatVersion)
	}
	if !util.FileExists(filepath.Join(snap, "vmstate")) {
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

	backendPath := filepath.Join(snap, "mem")
	if memPath != "" {
		backendPath = memPath
	}
	params := fc.SnapshotLoadParams{
		SnapshotPath: filepath.Join(snap, "vmstate"),
		MemBackend: &fc.MemBackend{
			BackendType: memBackend,
			BackendPath: backendPath,
		},
		EnableDiffSnapshots: enableDiff,
		TrackDirtyPages:     trackDirty,
		ResumeVM:            resume,
		ClockRealtime:       clockRealtime,
		HugePages:           hugePages,
	}
	for _, spec := range driveOverrides {
		id, p, ok := strings.Cut(spec, "=")
		if !ok || id == "" || p == "" {
			return errs.Fail(errs.ExitUsage, "invalid --drive-override %q (want ID=PATH)", spec)
		}
		params.DriveOverrides = append(params.DriveOverrides, fc.DriveOverride{DriveID: id, PathOnHost: p})
	}
	for _, spec := range pmemOverrides {
		id, p, ok := strings.Cut(spec, "=")
		if !ok || id == "" || p == "" {
			return errs.Fail(errs.ExitUsage, "invalid --pmem-override %q (want ID=PATH)", spec)
		}
		params.PmemOverrides = append(params.PmemOverrides, fc.PmemOverride{ID: id, PathOnHost: p})
	}
	for _, spec := range netOverrides {
		id, dev, ok := strings.Cut(spec, "=")
		if !ok || id == "" || dev == "" {
			return errs.Fail(errs.ExitUsage, "invalid --network-override %q (want ID=HOSTDEV)", spec)
		}
		params.NetworkOverrides = append(params.NetworkOverrides, fc.NetworkOverride{IfaceID: id, HostDevName: dev})
	}
	if vsockOverride != "" {
		params.VsockOverride = &fc.VsockOverride{UDSPath: vsockOverride}
	}
	if err := util.WriteJSON(restoreOptsPath(v.Name), &params); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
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
	state.EmitEvent("snapshot", v.Name+"/"+label, "restore", memBackend)
	util.Outf("%s", v.Name)
	return nil
}

func removeSnap(args []string) error {
	var label string
	var force bool
	fs := cli.NewFlags()
	fs.Str("label,name", &label)
	fs.Bool("f,force", &force)
	args, err := fs.Parse(args, cli.UsageSnapshotRm)
	if err != nil {
		return err
	}
	if len(args) != 1 || label == "" {
		return errs.Fail(errs.ExitUsage, cli.UsageSnapshotRm5E9D)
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

func prune(args []string, h Hooks) error {
	force := false
	var filter string
	for _, a := range args {
		switch a {
		case "-f", "--force":
			force = true
		default:
			if filter != "" {
				return errs.Fail(errs.ExitUsage, cli.UsageSnapshotPrune)
			}
			filter = a
		}
	}
	if !force {
		return errs.Fail(errs.ExitUsage, "snapshot prune deletes snapshots permanently; pass -f to confirm (optionally: koto snapshot prune -f VM)")
	}
	count := 0
	var freed int64
	for _, vmName := range h.names() {
		if filter != "" && vmName != filter {
			continue
		}
		dir := filepath.Join(vmDir(vmName), "snapshots")
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			_ = filepath.Walk(p, func(_ string, info os.FileInfo, err error) error {
				if err == nil && !info.IsDir() {
					freed += info.Size()
				}
				return nil
			})
			if err := os.RemoveAll(p); err != nil {
				return errs.Fail(errs.ExitFailed, "prune %s: %v", p, err)
			}
			count++
		}
	}
	util.Outf("removed %d snapshots (%s reclaimed)", count, util.HumanSize(freed))
	return nil
}

// loadVM uses the hook and makes the error clear when no hook is set.
func loadVM(h Hooks, name string) (*VMInfo, error) {
	if h.Load == nil {
		return nil, errs.Fail(errs.ExitHost, "snapshot commands need the VM package hooks")
	}
	return h.Load(name)
}
