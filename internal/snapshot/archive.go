package snapshot

import (
	"archive/tar"
	"github.com/coffeeinit/koto/internal/cli"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// export writes one snapshot to a tar file in the current folder.
// The reference is a label, vm/label (vm may be an ID prefix), or a
// unique snapshot ID prefix; ambiguity is an error, never first-hit.
func export(args []string, h Hooks) error {
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageSnapshotExport)
	}
	ref := args[0]
	if owner, requested, ok := cutSlash(ref); ok {
		if v, err := loadVM(h, owner); err == nil {
			ref = v.Name + "/" + requested
		} else if errs.IsAmbiguous(err) {
			return err
		}
	}
	m, err := resolveSnapshot(ref, h.names())
	if err != nil {
		return err
	}
	{
		vmName, label := m.VM, m.Label
		snap := snapDir(vmName, label)
		output := label + ".tar"
		f, err := os.Create(output)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		tw := tar.NewWriter(f)
		walkErr := filepath.WalkDir(snap, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || filepath.Base(p) == "snapshot.json" {
				return nil
			}
			rel, err := filepath.Rel(snap, p)
			if err != nil {
				return err
			}
			return util.TarAddFile(tw, rel, p)
		})
		if walkErr == nil {
			var meta Meta
			if err := readMeta(filepath.Join(snap, "snapshot.json"), &meta); err != nil {
				walkErr = err
			} else {
				meta.VM, meta.Label = vmName, label
				var data []byte
				data, walkErr = jsonMarshal(meta)
				if walkErr == nil {
					walkErr = util.TarAddBytes(tw, "snapshot.json", data)
				}
			}
		}
		if err := tw.Close(); walkErr == nil {
			walkErr = err
		}
		if err := f.Close(); walkErr == nil {
			walkErr = err
		}
		if walkErr != nil {
			_ = os.Remove(output)
			return errs.Fail(errs.ExitFailed, "export snapshot: %v", walkErr)
		}
		util.Outf("%s", output)
		return nil
	}
}

// importArchive installs a snapshot tar into the VM it names.
func importArchive(file string, h Hooks) error {
	f, err := os.Open(file)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "open snapshot archive: %v", err)
	}
	defer f.Close()
	tmp := state.StatePath("tmp", "snapshot-import-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "create snapshot import directory: %v", err)
	}
	defer os.RemoveAll(tmp)
	if err := util.ExtractTar(f, tmp); err != nil {
		return errs.Fail(errs.ExitFailed, "extract snapshot archive: %v", err)
	}
	var meta Meta
	if err := readMeta(filepath.Join(tmp, "snapshot.json"), &meta); err != nil {
		return errs.Fail(errs.ExitFailed, "snapshot archive has no valid snapshot.json: %v", err)
	}
	if err := util.ValidName("vm", meta.VM); err != nil {
		return errs.Fail(errs.ExitFailed, "snapshot archive has invalid vm name: %v", err)
	}
	if err := util.ValidName("snapshot", meta.Label); err != nil {
		return errs.Fail(errs.ExitFailed, "snapshot archive has invalid label: %v", err)
	}
	v, err := loadVM(h, meta.VM)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "snapshot target vm %s is not present: %v", meta.VM, err)
	}
	if v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "stop vm %s before importing a snapshot", v.Name)
	}
	if v.Image != meta.Image || v.CPUs != meta.CPUs || v.MemoryMiB != meta.MemoryMiB {
		return errs.Fail(errs.ExitFailed, "snapshot is incompatible with vm %s (image, CPU or memory differs)", v.Name)
	}
	for _, name := range []string{"vmstate", "mem"} {
		info, err := os.Lstat(filepath.Join(tmp, name))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return errs.Fail(errs.ExitFailed, "snapshot archive is missing a non-empty %s file", name)
		}
	}
	err = filepath.WalkDir(tmp, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 || (!entry.IsDir() && !entry.Type().IsRegular()) {
			return errs.Fail(errs.ExitFailed, "snapshot archive contains an unsupported file: %s", path)
		}
		return nil
	})
	if err != nil {
		return errs.Fail(errs.ExitFailed, "validate snapshot archive: %v", err)
	}
	// An imported snapshot is a new object on this host: fresh ID
	// (never duplicate the exporter's), canonical owner name.
	meta.ID = util.NewID()
	meta.VM = v.Name
	if err := util.WriteJSON(filepath.Join(tmp, "snapshot.json"), &meta); err != nil {
		return errs.Fail(errs.ExitFailed, "rewrite snapshot metadata: %v", err)
	}
	dest := snapDir(v.Name, meta.Label)
	if util.FileExists(dest) {
		return errs.Fail(errs.ExitFailed, "snapshot %s/%s already exists", v.Name, meta.Label)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "create snapshot directory: %v", err)
	}
	if err := os.Rename(tmp, dest); err != nil {
		return errs.Fail(errs.ExitFailed, "install snapshot: %v", err)
	}
	state.EmitEvent("snapshot", v.Name+"/"+meta.Label, "import", file)
	util.Outf("%s/%s", v.Name, meta.Label)
	return nil
}

func cutSlash(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '/' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}
