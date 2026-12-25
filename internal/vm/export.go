package vm

import (
	"archive/tar"
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/volume"
)

// ExportCmd implements koto vm export NAME -o FILE, real microVM
// way: stopped VM only, tar carries whole offline disk files
// host-side (vm rootfs.ext4/overlay.ext4 when present, volumes,
// image rootfs) + vm.json. No guest file opened/edited in place;
// live guest copy is user scp over ssh.
func ExportCmd(rest []string) error {
	var output string
	fs := cli.NewFlags()
	fs.Str("o,output", &output)
	args, err := fs.Parse(rest, cli.UsageVmExport9A61)
	if err != nil {
		return err
	}
	if len(args) != 1 || output == "" {
		return errs.Fail(errs.ExitUsage, cli.UsageVmExport)
	}
	v, err := Load(args[0])
	if err != nil {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "stop vm %s before exporting", v.Name)
	}
	img, err := image.ResolveImage(v.Image)
	if err != nil {
		return err
	}
	out, err := os.Create(output)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer out.Close()
	tw := tar.NewWriter(out)
	if err := util.TarAddFile(tw, "vm.json", JSONPath(v.Name)); err != nil {
		return errs.Fail(errs.ExitFailed, "export: %v", err)
	}
	for _, disk := range []string{"rootfs.ext4", "overlay.ext4"} {
		diskPath := filepath.Join(Dir(v.Name), disk)
		if util.FileExists(diskPath) {
			if err := util.TarAddFile(tw, "vm/"+disk, diskPath); err != nil {
				return errs.Fail(errs.ExitFailed, "export vm disk %s: %v", disk, err)
			}
		}
	}
	for _, m := range v.Mounts {
		if m.Volume != "" {
			volPath := volume.Path(m.Volume)
			if err := util.TarAddFile(tw, "volumes/"+filepath.Base(volPath), volPath); err != nil {
				return errs.Fail(errs.ExitFailed, "export volume %s: %v", m.Volume, err)
			}
		}
	}
	err = filepath.WalkDir(img.Dir(), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(img.Dir(), p)
		if err != nil {
			return err
		}
		return util.TarAddFile(tw, "image/"+rel, p)
	})
	if err != nil {
		return errs.Fail(errs.ExitFailed, "export image: %v", err)
	}
	if err := tw.Close(); err != nil {
		return errs.Fail(errs.ExitFailed, "export: %v", err)
	}
	stateEvent("vm", v.Name, "export", output)
	util.Outf("%s", output)
	return nil
}

// ImportCmd implements koto vm import FILE [--name NEW].
func ImportCmd(rest []string) error {
	var newName string
	fs := cli.NewFlags()
	fs.Str("name", &newName)
	args, err := fs.Parse(rest, cli.UsageVmImport603D)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmImport)
	}
	f, err := os.Open(args[0])
	if err != nil {
		return errs.Fail(errs.ExitUsage, "import: %v", err)
	}
	defer f.Close()
	tmp := stateJoin("tmp", "import-"+util.RandSuffix(8))
	if err := ensureDir(tmp); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)
	if err := util.ExtractTar(f, tmp); err != nil {
		return errs.Fail(errs.ExitFailed, "import: %v", err)
	}
	var v KotoVM
	if err := util.ReadJSON(filepath.Join(tmp, "vm.json"), &v); err != nil {
		return errs.Fail(errs.ExitFailed, "import: archive has no vm.json")
	}
	if newName != "" {
		if err := util.ValidName("vm", newName); err != nil {
			return err
		}
		v.Name = newName
	}
	if util.FileExists(JSONPath(v.Name)) {
		return errs.Fail(errs.ExitFailed, "vm %q already exists (use --name)", v.Name)
	}
	v.ID = "" // imported VM is a new object; Save assigns a fresh ID
	v.State = "exited"
	v.PID, v.FCPID = 0, 0
	v.StopRequested = false
	if err := ensureDir(Dir(v.Name)); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	// Import preserves the exported record's jailer setting exactly;
	// sync the sidecar so a stale spec cannot override it.
	syncJailerSpec(v.Name, v.Jailer)
	if err := Save(&v); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	for _, disk := range []string{"rootfs.ext4", "overlay.ext4"} {
		src := filepath.Join(tmp, "vm", disk)
		if util.FileExists(src) {
			if err := util.CopyFile(src, filepath.Join(Dir(v.Name), disk), 0o600); err != nil {
				return errs.Fail(errs.ExitFailed, "import vm disk %s: %v", disk, err)
			}
		}
	}
	volEntries, _ := os.ReadDir(filepath.Join(tmp, "volumes"))
	for _, e := range volEntries {
		ext := filepath.Ext(e.Name())
		name := strings.TrimSuffix(e.Name(), ext)
		format := strings.TrimPrefix(ext, ".")
		if format == "" {
			format = "ext4"
		}
		if util.FileExists(volume.Path(name)) {
			return errs.Fail(errs.ExitFailed, "volume %q already exists on this host", name)
		}
		if err := util.CopyFile(filepath.Join(tmp, "volumes", e.Name()), volume.Path(name), 0o600); err != nil {
			return errs.Fail(errs.ExitFailed, "import volume: %v", err)
		}
		st, _ := os.Stat(volume.Path(name))
		_ = volume.Save(&volume.Volume{Name: name, Format: format, Size: st.Size(), Created: util.NowStamp()})
	}
	imgDir := filepath.Join(tmp, "image")
	if util.FileExists(filepath.Join(imgDir, "image.json")) {
		var img image.Image
		if err := util.ReadJSON(filepath.Join(imgDir, "image.json"), &img); err == nil {
			if _, err := image.LoadImage(img.Ref()); err != nil {
				if err := util.CopyTree(imgDir, img.Dir()); err != nil {
					return errs.Fail(errs.ExitFailed, "import image: %v", err)
				}
			}
		}
	}
	stateEvent("vm", v.Name, "import", args[0])
	util.Outf("%s", v.Name)
	return nil
}

// CloneCmd implements koto vm clone SOURCE DEST. Volumes are copied as new volumes named DEST-VOLUME.
func CloneCmd(rest []string) error {
	if len(rest) != 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmClone)
	}
	src, err := Load(rest[0])
	if err != nil {
		return err
	}
	if src.State == "running" || src.State == "paused" {
		return errs.Fail(errs.ExitFailed, "stop vm %s before cloning", src.Name)
	}
	if err := util.ValidName("vm", rest[1]); err != nil {
		return err
	}
	if util.FileExists(JSONPath(rest[1])) {
		return errs.Fail(errs.ExitFailed, "vm %q already exists", rest[1])
	}
	dst := *src
	dst.ID = "" // clone is a new object; never duplicate the source ID
	dst.Name = rest[1]
	dst.Hostname = rest[1]
	dst.State = "created"
	dst.PID = 0
	dst.FCPID = 0
	dst.StopRequested = false
	dst.ExitCode = nil
	dst.StartedAt = ""
	dst.FinishedAt = ""
	dst.CreatedAt = util.NowStamp()
	dst.MAC = MacFor(dst.Name)
	dst.IP = ""
	// A clone is a new VM: it starts from the baked baseline, not
	// the source's host-operator firewall override.
	dst.FirewallOverride = nil
	// Fresh identity: never inherit vsock CID/path or extra-NIC MAC/IP.
	usedCIDs := map[int]bool{}
	for _, other := range List() {
		usedCIDs[VsockCIDOf(other)] = true
	}
	ident, err := state.NewCloneIdentity(dst.Name, usedCIDs)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "clone identity: %v", err)
	}
	dst.VsockCID = ident.VsockCID
	dst.VsockPath = ""
	for i := range dst.ExtraInterfaces {
		dst.ExtraInterfaces[i].MAC = state.MACForInterface(dst.Name, i+1)
		dst.ExtraInterfaces[i].IP = ""
	}
	var created []string
	fail := func(e error) error {
		for _, name := range created {
			_ = volume.Remove(name)
		}
		return e
	}
	for i := range dst.Mounts {
		oldVolume := dst.Mounts[i].Volume
		if oldVolume == "" {
			continue
		}
		original, err := volume.Load(oldVolume)
		if err != nil {
			return fail(err)
		}
		for _, attached := range VolumeAttachments(oldVolume) {
			if attached.Name != src.Name && (attached.State == "running" || attached.State == "paused") {
				return fail(errs.Fail(errs.ExitFailed, "volume %s is attached to running vm %s", oldVolume, attached.Name))
			}
		}
		newVolume := dst.Name + "-" + oldVolume
		if err := util.ValidName("volume", newVolume); err != nil {
			return fail(errs.Fail(errs.ExitUsage, "cannot clone volume %s as %s: %v", oldVolume, newVolume, err))
		}
		if util.FileExists(volume.Path(newVolume)) {
			return fail(errs.Fail(errs.ExitFailed, "volume %q already exists", newVolume))
		}
		if err := util.CopyFile(volume.Path(oldVolume), volume.Path(newVolume), 0o600); err != nil {
			return fail(errs.Fail(errs.ExitFailed, "clone volume %s: %v", oldVolume, err))
		}
		created = append(created, newVolume)
		cloneVol := *original
		cloneVol.ID = "" // cloned volume is a new object, fresh ID from Save
		cloneVol.Name = newVolume
		cloneVol.Created = util.NowStamp()
		if err := volume.Save(&cloneVol); err != nil {
			return fail(errs.Fail(errs.ExitFailed, "save cloned volume %s: %v", newVolume, err))
		}
		dst.Mounts[i].Volume = newVolume
	}
	var n *network.Network
	if dst.Network != "" && dst.Network != "none" {
		n, err = network.Load(dst.Network)
		if err != nil {
			return fail(err)
		}
		dst.IP, err = network.NextFreeIP(n, usedIPs(n.Name))
		if err != nil {
			return fail(err)
		}
		n.Members = util.AppendUnique(n.Members, dst.Name)
	}
	if err := ensureDir(Dir(dst.Name)); err != nil {
		return fail(errs.Fail(errs.ExitFailed, "%v", err))
	}
	// Clone copies whole offline disk files (stopped source checked
	// above); no guest file opened/edited in place.
	for _, disk := range []string{"rootfs.ext4", "overlay.ext4"} {
		srcDisk := filepath.Join(Dir(src.Name), disk)
		if util.FileExists(srcDisk) {
			if err := util.CloneFile(srcDisk, filepath.Join(Dir(dst.Name), disk), 0o600); err != nil {
				_ = os.RemoveAll(Dir(dst.Name))
				return fail(errs.Fail(errs.ExitFailed, "clone vm disk %s: %v", disk, err))
			}
		}
	}
	// Clone preserves the source record's jailer setting exactly; sync
	// the sidecar so a stale spec cannot override it.
	syncJailerSpec(dst.Name, dst.Jailer)
	if err := Save(&dst); err != nil {
		_ = os.RemoveAll(Dir(dst.Name))
		return fail(errs.Fail(errs.ExitFailed, "%v", err))
	}
	if n != nil {
		if err := network.Save(n); err != nil {
			_ = os.RemoveAll(Dir(dst.Name))
			return fail(errs.Fail(errs.ExitFailed, "save network membership: %v", err))
		}
	}
	stateEvent("vm", dst.Name, "clone", src.Name)
	util.Outf("%s", dst.Name)
	return nil
}
