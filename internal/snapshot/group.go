package snapshot

import (
	"encoding/json"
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
	"github.com/coffeeinit/koto/internal/jailer"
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
		return removeSnap(args, h)
	case "-h", "--help", "help":
		fmt.Print(cli.UsageByCmd["snapshot"])
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown snapshot command %q. usage: koto snapshot <create|ls|inspect|restore|export|import|prune|rm>", verb)
}

func create(args []string, h Hooks) error {
	var label string
	var diff bool
	// sync_snapshot_files defaults true (fsync before success);
	// --sync-files=false is the explicit opt-out.
	syncFiles := true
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
	// Paused VMs snapshot in place (Firecracker requires Paused for
	// /snapshot/create) and stay paused; running VMs are paused for
	// the snapshot and resumed after.
	if v.State != "running" && v.State != "paused" {
		return errs.Fail(errs.ExitFailed, "vm %s is %s, not running or paused; snapshot create needs a live VM", v.Name, v.State)
	}
	if diff {
		if err := diffPrecheck(v); err != nil {
			return err
		}
	}
	if n := vhostDriveCount(v.Name); n > 0 {
		return errs.Fail(errs.ExitFailed, "vm %s has %d vhost-user drive(s); Firecracker cannot snapshot a microVM with vhost-user devices — detach them first (koto vm drive detach)", v.Name, n)
	}
	if v.Passthrough > 0 {
		return errs.Fail(errs.ExitFailed, "vm %s has %d device-passthrough device(s) attached; Firecracker cannot snapshot it — detach first (koto vm device-passthrough rm)", v.Name, v.Passthrough)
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
	// Jailed Firecracker cannot see host paths: it writes the
	// snapshot inside its chroot, so give it a chroot-relative dir
	// (created + owned by the jailer uid/gid) and collect the files
	// into the host snapshot dir afterwards. Restore already stages
	// the same way in reverse.
	statePath, memPath := filepath.Join(snap, "vmstate"), filepath.Join(snap, "mem")
	var jailDir string
	if spec, serr := jailer.LoadSpec(v.Name); serr != nil {
		_ = os.RemoveAll(snap)
		return serr
	} else if spec.Enabled {
		uid, gid := spec.UID, spec.GID
		if uid <= 0 {
			uid = 1000
		}
		if gid <= 0 {
			gid = 1000
		}
		fcDir, hostDir, perr := prepareJailedSnapDir(jailer.ChrootRoot(spec, v.Name), label, uid, gid)
		if perr != nil {
			_ = os.RemoveAll(snap)
			return perr
		}
		jailDir = hostDir
		statePath, memPath = fcDir+"/vmstate", fcDir+"/mem"
	}
	client := fc.NewClient(apiSock(v.Name))
	if warn, verr := client.CheckVersion(); verr != nil {
		_ = os.RemoveAll(snap)
		_ = os.RemoveAll(jailDir)
		return verr
	} else if warn != "" {
		util.Logf("%s", warn)
	}
	wasPaused := v.State == "paused"
	if !wasPaused {
		if err := client.SetState("Paused"); err != nil {
			_ = os.RemoveAll(snap)
			_ = os.RemoveAll(jailDir)
			return err
		}
	}
	err = client.CreateSnapshot(fc.SnapshotCreateParams{
		SnapshotType:      snapType,
		SnapshotPath:      statePath,
		MemFilePath:       memPath,
		SyncSnapshotFiles: &syncFiles,
	})
	// Resume before judging the snapshot: a VM left paused by a
	// failed snapshot (or a failed resume) must be recorded paused,
	// never left recorded running while Firecracker has it paused.
	var resumeErr error
	if !wasPaused {
		resumeErr = client.SetState("Resumed")
	}
	if err != nil {
		_ = os.RemoveAll(snap)
		_ = os.RemoveAll(jailDir)
		if resumeErr != nil {
			recordVMState(v.Name, "paused")
			return errs.Fail(errs.ExitFailed, "snapshot create failed (%v) and resuming vm %s also failed (%v); vm is left paused (resume it: koto unpause %s)", err, v.Name, resumeErr, v.Name)
		}
		return err
	}
	if jailDir != "" {
		if cerr := collectJailedSnap(jailDir, snap); cerr != nil {
			if resumeErr != nil {
				recordVMState(v.Name, "paused")
			}
			return errs.Fail(errs.ExitFailed, "snapshot written in jailer chroot %s but collecting it failed: %v (files kept there)", jailDir, cerr)
		}
		_ = os.RemoveAll(jailDir)
	}
	meta := Meta{ID: util.NewID(), VM: v.Name, Label: label, Type: snapType, Created: util.NowStamp(), Image: v.Image, CPUs: v.CPUs, MemoryMiB: v.MemoryMiB, Size: util.DirSize(snap), FirecrackerVersion: fc.TargetVersion, SnapshotVersion: SnapshotFormatVersion}
	if err := util.WriteJSON(filepath.Join(snap, "snapshot.json"), &meta); err != nil {
		if resumeErr != nil {
			recordVMState(v.Name, "paused")
		}
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	if resumeErr != nil {
		recordVMState(v.Name, "paused")
		state.EmitEvent("snapshot", v.Name+"/"+label, "create", "")
		return errs.Fail(errs.ExitFailed, "snapshot %s saved, but resuming vm %s failed (%v); vm is left paused (resume it: koto unpause %s)", label, v.Name, resumeErr, v.Name)
	}
	state.EmitEvent("snapshot", v.Name+"/"+label, "create", "")
	util.Outf("%s", label)
	return nil
}

func inspect(args []string, h Hooks) error {
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageSnapshotInspect)
	}
	m, err := resolveSnapshot(args[0], h.names())
	if err != nil {
		return err
	}
	return cli.InspectObjects([]any{m}, "")
}

// resolveSnapshot finds one snapshot by label, vm/label, or unique
// ID prefix across the given VMs. An exact label/vm-label match
// wins over an ID prefix; several matches (same label on two VMs,
// or an ambiguous ID prefix) are an ambiguity error naming every
// candidate, never a silent first match.
func resolveSnapshot(ref string, vmNames []string) (*Meta, error) {
	var exact, byID []Meta
	for _, vmName := range vmNames {
		for _, m := range listFor(vmName) {
			m.VM = vmName // canonical owner, not a stale record field
			if m.Label == ref || vmName+"/"+m.Label == ref {
				exact = append(exact, m)
			} else if util.IDPrefixMatch(m.ID, ref) {
				byID = append(byID, m)
			}
		}
	}
	hits := exact
	if len(hits) == 0 {
		hits = byID
	}
	switch len(hits) {
	case 0:
		return nil, errs.NotFound("snapshot", ref)
	case 1:
		return &hits[0], nil
	}
	labels := make([]string, len(hits))
	for i, m := range hits {
		labels[i] = m.VM + "/" + m.Label + " (" + util.ShortID(m.ID) + ")"
	}
	return nil, errs.Ambiguous("snapshot", ref, labels)
}

// Find resolves a snapshot reference (label, vm/label, unique ID
// prefix) across every VM on the host, without hooks. Generic
// inspect uses it.
func Find(ref string) (*Meta, error) {
	entries, _ := os.ReadDir(state.StatePath("vms"))
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return resolveSnapshot(ref, names)
}

// ListAll returns every snapshot on the host, canonical VM set.
func ListAll() []Meta {
	entries, _ := os.ReadDir(state.StatePath("vms"))
	var out []Meta
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		for _, m := range listFor(e.Name()) {
			m.VM = e.Name()
			out = append(out, m)
		}
	}
	return out
}

func ls(args []string, h Hooks) error {
	var lf cli.ListFlags
	fs := cli.NewFlags()
	cli.AddListFlags(fs, &lf)
	args, err := fs.Parse(args, cli.UsageSnapshotLs)
	if err != nil {
		return err
	}
	if len(args) > 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageSnapshotLs)
	}
	var names []string
	if len(args) == 1 {
		v, err := loadVM(h, args[0])
		if err != nil {
			return err
		}
		names = []string{v.Name} // canonical: ls by ID prefix finds the VM's snapshots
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
				"ID": util.ShortID(m.ID), "FullID": m.ID, "VM": n, "Label": m.Label, "Type": t, "Created": util.Ago(m.Created),
				"Image": m.Image, "Size": util.HumanSize(m.Size),
			})
		}
	}
	cols := []cli.Column{{Key: "ID", Header: "ID"}, {Key: "VM", Header: "VM"}, {Key: "Label", Header: "LABEL"}, {Key: "Type", Header: "TYPE"}, {Key: "Image", Header: "IMAGE"}, {Key: "Size", Header: "SIZE"}, {Key: "Created", Header: "CREATED"}}
	return cli.RenderRows(rows, cols, lf, "FullID")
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

	v, err := loadVM(h, args[0])
	if err != nil {
		return err
	}
	if m, err := resolveSnapshot(label, []string{v.Name}); err == nil {
		label = m.Label
	} else if errs.IsAmbiguous(err) {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "stop vm %s before restoring a snapshot", v.Name)
	}
	// Pre-validate everything (flags, snapshot files/metadata, overrides)
	// before any side effect: root check, host network setup, the
	// restore-opts file, or the supervisor.
	params, err := validateRestore(v, label, restoreOptions{
		memBackend:    memBackend,
		memPath:       memPath,
		hugePages:     hugePages,
		vsockOverride: vsockOverride,
		resume:        resume,
		clockRealtime: clockRealtime,
		trackDirty:    trackDirty,
		enableDiff:    enableDiff,
		driveSpecs:    driveOverrides,
		pmemSpecs:     pmemOverrides,
		netSpecs:      netOverrides,
	})
	if err != nil {
		return err
	}
	if err := util.RequireRoot("snapshot restore"); err != nil {
		return err
	}
	if h.PrepareRestore != nil {
		if err := h.PrepareRestore(v.Name); err != nil {
			return err
		}
	}
	// Clone warning: restoring resumes the exact guest identity —
	// hostname, IP/MAC as seen by the guest, SSH host keys, RNG
	// state, machine-id, leases/tokens. Restoring the same snapshot
	// twice (or alongside the original) clones that identity; the
	// guest must re-key/re-address itself, koto cannot do it from
	// the host (no guest agent).
	util.Logf("warn  restoring snapshot %s/%s resumes the guest identity as-is (hostname, guest IP/MAC view, SSH host keys, RNG state, machine-id); do not run two restores of it on one network without re-keying/re-addressing inside the guest", v.Name, label)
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
	state.EmitEvent("snapshot", v.Name+"/"+label, "restore", params.MemBackend.BackendType)
	util.Outf("%s", v.Name)
	return nil
}

func removeSnap(args []string, h Hooks) error {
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
	// Canonical VM name first: rm by VM ID prefix must delete the
	// real VM's snapshot, not a prefix-named path. Fall back to the
	// raw name when hooks are absent (orphan snapshot cleanup).
	vmName := args[0]
	if v, err := loadVM(h, args[0]); err == nil {
		vmName = v.Name
	} else if errs.IsAmbiguous(err) {
		return err
	}
	if m, err := resolveSnapshot(label, []string{vmName}); err == nil {
		label = m.Label
	} else if errs.IsAmbiguous(err) {
		return err
	}
	// Both names become path components under RemoveAll: a label
	// like ../../.. must never reach the filesystem.
	if err := util.ValidName("vm", vmName); err != nil {
		return err
	}
	if err := util.ValidName("snapshot", label); err != nil {
		return err
	}
	snap := snapDir(vmName, label)
	if !util.FileExists(snap) {
		return errs.NotFound("snapshot", vmName+"/"+label)
	}
	if err := util.Confirm(force, "remove snapshot "+vmName+"/"+label); err != nil {
		return err
	}
	if err := os.RemoveAll(snap); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("snapshot", vmName+"/"+label, "rm", "")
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
	if filter != "" {
		if v, err := loadVM(h, filter); err == nil {
			filter = v.Name
		} else if errs.IsAmbiguous(err) {
			return err
		}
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

// prepareJailedSnapDir creates <chroot>/snapshots/<label> owned by the
// jailer uid/gid and returns its chroot-relative path (what
// Firecracker sees) plus the host path (where koto collects from).
func prepareJailedSnapDir(chrootRoot, label string, uid, gid int) (string, string, error) {
	parent := filepath.Join(chrootRoot, "snapshots")
	hostDir := filepath.Join(parent, label)
	_ = os.RemoveAll(hostDir) // stale dir from a failed attempt
	if err := os.MkdirAll(hostDir, 0o700); err != nil {
		return "", "", errs.Fail(errs.ExitHost, "create snapshot dir in jailer chroot: %v", err)
	}
	for _, d := range []string{parent, hostDir} {
		if err := os.Chown(d, uid, gid); err != nil {
			// Non-root koto cannot chown; fall back to group/other
			// write so the jailer uid can still create the files.
			if cerr := os.Chmod(d, 0o777); cerr != nil {
				return "", "", errs.Fail(errs.ExitHost, "make snapshot dir %s writable by jailer uid %d: %v", d, uid, err)
			}
		} else {
			_ = os.Chmod(d, 0o700)
		}
	}
	return "/snapshots/" + label, hostDir, nil
}

// collectJailedSnap moves vmstate+mem from the chroot dir into the
// host snapshot dir (rename, copy across filesystems).
func collectJailedSnap(jailDir, snap string) error {
	for _, name := range []string{"vmstate", "mem"} {
		src, dst := filepath.Join(jailDir, name), filepath.Join(snap, name)
		if err := os.Rename(src, dst); err != nil {
			if cerr := util.CopyFile(src, dst, 0o600); cerr != nil {
				return cerr
			}
			_ = os.Remove(src)
		}
	}
	return nil
}

// diffPrecheck rejects a diff snapshot before any pause/side effect
// when dirty-page tracking is off: Firecracker would 400 after the VM
// was already paused. Live GET /vm/config is authoritative when the
// API answers; the record (hook field, then vm.json) is the fallback.
func diffPrecheck(v *VMInfo) error {
	track := v.TrackDirtyPages
	if cfg, err := fc.NewClient(apiSock(v.Name)).GetVmConfig(); err == nil && cfg.MachineConfig != nil {
		track = cfg.MachineConfig.TrackDirtyPages
	} else if !track {
		track = recordTrackDirtyPages(v.Name)
	}
	if !track {
		return errs.Fail(errs.ExitFailed,
			"vm %s: diff snapshot requires dirty-page tracking (machine-config track_dirty_pages), which is off; stop the VM, enable it (koto vm machine-config set %s --track-dirty-pages, or track_dirty_pages in firecracker.yml), start it, take a full snapshot first, then diff snapshots work — or drop --diff for a full snapshot",
			v.Name, v.Name)
	}
	return nil
}

// recordTrackDirtyPages reads TrackDirtyPages from vm.json directly
// (the snapshot package does not import vm; same pattern as
// vhostDriveCount).
func recordTrackDirtyPages(vmName string) bool {
	data, err := os.ReadFile(filepath.Join(vmDir(vmName), "vm.json"))
	if err != nil {
		return false
	}
	var rec struct {
		TrackDirtyPages bool `json:"TrackDirtyPages"`
	}
	if json.Unmarshal(data, &rec) != nil {
		return false
	}
	return rec.TrackDirtyPages
}

// recordVMState rewrites only the State field of vm.json, preserving
// every other field byte-for-byte at the JSON level. Used when a
// snapshot resume fails: the record must say paused, not running.
func recordVMState(vmName, state string) {
	path := filepath.Join(vmDir(vmName), "vm.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var rec map[string]json.RawMessage
	if json.Unmarshal(data, &rec) != nil {
		return
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return
	}
	rec["State"] = raw
	out, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, append(out, '\n'), 0o600)
}
