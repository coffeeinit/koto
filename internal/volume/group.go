package volume

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Group implements koto volume <verb>.
func Group(rest []string, h Hooks) error {
	if len(rest) == 0 {
		fmt.Print(cli.UsageByCmd["volume"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "create":
		return createCmd(args)
	case "ls", "list":
		return lsCmd(args, h)
	case "inspect":
		return inspectCmd(args, h)
	case "attach":
		return attachCmd(args, h)
	case "detach":
		return detachCmd(args, h)
	case "resize":
		return resizeCmd(args, h)
	case "clone":
		return cloneCmd(args, h)
	case "check":
		return checkCmd(args)
	case "format":
		return formatCmd(args, h)
	case "rm":
		return rmCmd(args, h)
	case "backup":
		return backupCmd(args, h)
	case "restore":
		return restoreCmd(args, h)
	case "snapshot":
		return snapshotCmd(args, h)
	case "mount", "unmount":
		return mountCmd(verb, args)
	case "usage":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto volume usage NAME")
		}
		if _, err := Load(args[0]); err != nil {
			return err
		}
		util.Outf("%s", util.HumanSize(UsedBytes(args[0])))
		return nil
	case "cp":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto volume cp SRC DST")
		}
		return CP(args[0], args[1], h)
	case "prune":
		return pruneCmd(args, h)
	case "-h", "--help", "help":
		fmt.Print(cli.UsageByCmd["volume"])
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown volume command %q. Run koto help volume.", verb)
}

func createCmd(args []string) error {
	var size, format, seed, label, mkfsOpts string
	var readOnly bool
	fs := cli.NewFlags()
	fs.Str("size", &size)
	fs.Str("format,fs", &format)
	fs.Str("seed", &seed)
	fs.Str("label", &label)
	fs.Str("mkfs-opts", &mkfsOpts)
	fs.Bool("read-only,ro", &readOnly)
	args, err := fs.Parse(args, "usage: koto volume create [--size 1g] [--format ext4|squashfs|raw] [--seed DIR] [--label LABEL] [--mkfs-opts OPTS] [--read-only] NAME\n")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto volume create [--size 1g] [--format ext4|squashfs|raw] [--seed DIR] NAME")
	}
	name := args[0]
	if err := util.ValidName("volume", name); err != nil {
		return err
	}
	if format == "" {
		format = "ext4"
	}
	format = strings.ToLower(format)
	if format != "ext4" && format != "squashfs" && format != "raw" {
		return errs.Fail(errs.ExitUsage, "invalid --format %q (want ext4, squashfs, or raw)", format)
	}
	if util.FileExists(Path(name)) {
		return errs.Fail(errs.ExitFailed, "volume %q already exists", name)
	}
	if seed != "" {
		st, err := os.Stat(seed)
		if err != nil || !st.IsDir() {
			return errs.Fail(errs.ExitUsage, "--seed %q must be an existing directory", seed)
		}
	}
	if err := state.EnsureHome(); err != nil {
		return err
	}

	outPath := PathFor(name, format)
	var bytesN int64

	switch format {
	case "squashfs":
		if seed == "" {
			return errs.Fail(errs.ExitUsage, "squashfs volumes require --seed DIR to pack read-only contents")
		}
		if _, err := util.LookTool("mksquashfs"); err != nil {
			return err
		}
		readOnly = true
		if err := util.RunTool("mksquashfs", seed, outPath, "-comp", "zstd", "-noappend", "-no-progress", "-quiet"); err != nil {
			_ = os.Remove(outPath)
			return err
		}
		if st, err := os.Stat(outPath); err == nil {
			bytesN = st.Size()
		}
	case "raw":
		if size == "" {
			size = "1g"
		}
		bytesN, err = util.ParseSize(size)
		if err != nil {
			return err
		}
		if bytesN < 1<<20 {
			return errs.Fail(errs.ExitUsage, "raw volume size must be at least 1MiB")
		}
		f, err := os.Create(outPath)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		if err := f.Truncate(bytesN); err != nil {
			f.Close()
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		f.Close()
	case "ext4":
		if size == "" {
			if seed != "" {
				needed := (util.DirSize(seed) >> 20) + 64
				if needed < 64 {
					needed = 64
				}
				size = fmt.Sprintf("%dM", needed)
			} else {
				size = "1g"
			}
		}
		bytesN, err = util.ParseSize(size)
		if err != nil {
			return err
		}
		if bytesN < 16<<20 {
			return errs.Fail(errs.ExitUsage, "volume size must be at least 16MiB")
		}
		if _, err := util.LookTool("mkfs.ext4"); err != nil {
			return err
		}
		f, err := os.Create(outPath)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		if err := f.Truncate(bytesN); err != nil {
			f.Close()
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		f.Close()
		mkArgs := []string{"-q", "-F"}
		if label != "" {
			mkArgs = append(mkArgs, "-L", label)
		}
		if seed != "" {
			mkArgs = append(mkArgs, "-d", seed)
		}
		if mkfsOpts != "" {
			mkArgs = append(mkArgs, strings.Fields(mkfsOpts)...)
		}
		mkArgs = append(mkArgs, outPath)
		if err := util.RunTool("mkfs.ext4", mkArgs...); err != nil {
			_ = os.Remove(outPath)
			return err
		}
	}

	if err := Save(&Volume{
		Name:     name,
		Format:   format,
		Label:    label,
		Seed:     seed,
		ReadOnly: readOnly,
		Size:     bytesN,
		Created:  util.NowStamp(),
	}); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("volume", name, "create", format+" "+util.HumanSize(bytesN))
	util.Outf("%s", name)
	return nil
}

func lsCmd(args []string, h Hooks) error {
	var lf cli.ListFlags
	fs := cli.NewFlags()
	cli.AddListFlags(fs, &lf)
	args, err := fs.Parse(args, "usage: koto volume ls\n")
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "volume ls takes no arguments")
	}
	var rows []map[string]any
	for _, vol := range List() {
		attached, mount := "", ""
		for _, v := range AttachedTo(h, vol.Name) {
			attached = v.Name
			break
		}
		rows = append(rows, map[string]any{
			"Name":       vol.Name,
			"Format":     vol.EffectiveFormat(),
			"Size":       util.HumanSize(vol.Size),
			"Used":       util.HumanSize(UsedBytes(vol.Name)),
			"AttachedTo": attached,
			"Mount":      mount,
		})
	}
	cols := []cli.Column{
		{Key: "Name", Header: "NAME"}, {Key: "Format", Header: "FORMAT"},
		{Key: "Size", Header: "SIZE"}, {Key: "Used", Header: "USED"},
		{Key: "AttachedTo", Header: "ATTACHED TO"}, {Key: "Mount", Header: "MOUNT"},
	}
	return cli.RenderRows(rows, cols, lf, "Name")
}

func inspectCmd(args []string, h Hooks) error {
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto volume inspect NAME...")
	}
	var objs []any
	for _, name := range args {
		vol, err := Load(name)
		if err != nil {
			return err
		}
		free, ok := FreeBytes(name)
		freeStr := "unknown (dumpe2fs missing)"
		if vol.EffectiveFormat() != "ext4" {
			freeStr = "0B (" + vol.EffectiveFormat() + ")"
		} else if ok {
			freeStr = util.HumanSize(free)
		}
		var attached []string
		for _, v := range AttachedTo(h, name) {
			attached = append(attached, v.Name)
		}
		objs = append(objs, struct {
			*Volume
			Used        string   `json:"Used"`
			Free        string   `json:"Free"`
			AttachedVMs []string `json:"AttachedVMs"`
			Path        string   `json:"Path"`
		}{vol, util.HumanSize(UsedBytes(name)), freeStr, attached, Path(name)})
	}
	return cli.InspectObjects(objs, "")
}

func attachCmd(args []string, h Hooks) error {
	var mount string
	var readOnly bool
	fs := cli.NewFlags()
	fs.Str("mount", &mount)
	fs.Bool("read-only,ro", &readOnly)
	args, err := fs.Parse(args, "usage: koto volume attach NAME VM --mount /PATH [--read-only]\n")
	if err != nil {
		return err
	}
	if len(args) != 2 || mount == "" || !strings.HasPrefix(mount, "/") {
		return errs.Fail(errs.ExitUsage, "usage: koto volume attach NAME VM --mount /PATH [--read-only]")
	}
	vol, err := Load(args[0])
	if err != nil {
		return err
	}
	if vol.ReadOnly || vol.EffectiveFormat() == "squashfs" {
		readOnly = true
	}
	if h.Attach == nil {
		return errs.Fail(errs.ExitHost, "volume attach needs the VM package hooks")
	}
	return h.Attach(args[0], args[1], mount, readOnly)
}

func detachCmd(args []string, h Hooks) error {
	args, err := cli.NewFlags().Parse(args, "usage: koto volume detach NAME VM\n")
	if err != nil {
		return err
	}
	if len(args) != 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto volume detach NAME VM")
	}
	if h.Detach == nil {
		return errs.Fail(errs.ExitHost, "volume detach needs the VM package hooks")
	}
	return h.Detach(args[0], args[1])
}

func resizeCmd(args []string, h Hooks) error {
	var size string
	fs := cli.NewFlags()
	fs.Str("size", &size)
	args, err := fs.Parse(args, "usage: koto volume resize NAME --size SIZE\n")
	if err != nil {
		return err
	}
	if len(args) != 1 || size == "" {
		return errs.Fail(errs.ExitUsage, "usage: koto volume resize NAME --size SIZE")
	}
	vol, err := Load(args[0])
	if err != nil {
		return err
	}
	if vol.EffectiveFormat() != "ext4" {
		return errs.Fail(errs.ExitUsage, "resize is only supported for ext4 volumes (got %s)", vol.EffectiveFormat())
	}
	newSize, err := util.ParseSize(size)
	if err != nil {
		return err
	}
	if newSize <= vol.Size {
		return errs.Fail(errs.ExitUsage, "volumes only grow, never shrink (%s -> %s requested)", util.HumanSize(vol.Size), util.HumanSize(newSize))
	}
	for _, other := range AttachedTo(h, vol.Name) {
		if running(other) {
			return errs.Fail(errs.ExitFailed, "volume %s is attached to running vm %s; stop it first", vol.Name, other.Name)
		}
	}
	for _, t := range []string{"e2fsck", "resize2fs"} {
		if _, err := util.LookTool(t); err != nil {
			return err
		}
	}
	if err := util.RunTool("e2fsck", "-fy", Path(vol.Name)); err != nil {
		return err
	}
	if err := os.Truncate(Path(vol.Name), newSize); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	if err := util.RunTool("resize2fs", Path(vol.Name)); err != nil {
		return err
	}
	old := vol.Size
	vol.Size = newSize
	if err := Save(vol); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("volume", vol.Name, "resize", util.HumanSize(newSize))
	util.Outf("%s  %s -> %s  (ext4 checked)", vol.Name, util.HumanSize(old), util.HumanSize(newSize))
	return nil
}

func cloneCmd(args []string, h Hooks) error {
	args, err := cli.NewFlags().Parse(args, "usage: koto volume clone SOURCE DEST\n")
	if err != nil {
		return err
	}
	if len(args) != 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto volume clone SOURCE DEST")
	}
	return CloneVolume(args[0], args[1], h)
}

// CloneVolume copies a stopped volume to a new name.
func CloneVolume(src, dstName string, h Hooks) error {
	source, err := Load(src)
	if err != nil {
		return err
	}
	if err := util.ValidName("volume", dstName); err != nil {
		return err
	}
	if util.FileExists(Path(dstName)) {
		return errs.Fail(errs.ExitFailed, "volume %q already exists", dstName)
	}
	for _, other := range AttachedTo(h, source.Name) {
		if running(other) {
			return errs.Fail(errs.ExitFailed, "volume %s is attached to running vm %s; stop it first for a consistent clone", source.Name, other.Name)
		}
	}
	dstPath := PathFor(dstName, source.EffectiveFormat())
	if err := util.CopyFile(Path(source.Name), dstPath, 0o600); err != nil {
		return errs.Fail(errs.ExitFailed, "clone: %v", err)
	}
	if err := Save(&Volume{
		Name:     dstName,
		Format:   source.EffectiveFormat(),
		Label:    source.Label,
		ReadOnly: source.ReadOnly,
		Size:     source.Size,
		Created:  util.NowStamp(),
	}); err != nil {
		_ = Remove(dstName)
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("volume", dstName, "clone", "from "+source.Name)
	util.Outf("%s", dstName)
	return nil
}

func checkCmd(args []string) error {
	args, err := cli.NewFlags().Parse(args, "usage: koto volume check NAME\n")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto volume check NAME")
	}
	vol, err := Load(args[0])
	if err != nil {
		return err
	}
	if vol.EffectiveFormat() != "ext4" {
		util.Outf("%s: %s volume (%s)", vol.Name, vol.EffectiveFormat(), util.HumanSize(vol.Size))
		return nil
	}
	p, err := util.LookTool("e2fsck")
	if err != nil {
		return err
	}
	out, err := runCombined(p, "-fn", Path(args[0]))
	if err != nil {
		if code, ok := exitCode(err); ok && code == 1 {
			util.Outf("%s: clean (minor issues noted)\n%s", args[0], strings.TrimSpace(out))
			return nil
		}
		return errs.Fail(errs.ExitFailed, "%s: filesystem check failed\n%s", args[0], strings.TrimSpace(out))
	}
	util.Outf("%s: clean", args[0])
	return nil
}

func formatCmd(args []string, h Hooks) error {
	var force bool
	fs := cli.NewFlags()
	fs.Bool("force,f", &force)
	args, err := fs.Parse(args, "usage: koto volume format NAME [--force]\n")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto volume format NAME [--force]")
	}
	vol, err := Load(args[0])
	if err != nil {
		return err
	}
	if vol.EffectiveFormat() != "ext4" {
		return errs.Fail(errs.ExitUsage, "cannot re-format read-only %s volume %s", vol.EffectiveFormat(), vol.Name)
	}
	if att := AttachedTo(h, vol.Name); len(att) > 0 {
		return errs.Fail(errs.ExitFailed, "volume %s is attached to %s; detach it first", vol.Name, att[0].Name)
	}
	if err := util.Confirm(force, "format volume "+vol.Name+" (destroys all data)"); err != nil {
		return err
	}
	if err := util.RunTool("mkfs.ext4", "-q", "-F", Path(vol.Name)); err != nil {
		return err
	}
	state.EmitEvent("volume", vol.Name, "format", "")
	util.Outf("%s", vol.Name)
	return nil
}

func rmCmd(args []string, h Hooks) error {
	var force bool
	fs := cli.NewFlags()
	fs.Bool("f,force", &force)
	args, err := fs.Parse(args, "usage: koto volume rm [-f] NAME...\n")
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto volume rm NAME...")
	}
	for _, name := range args {
		if _, err := Load(name); err != nil {
			return err
		}
		if att := AttachedTo(h, name); len(att) > 0 {
			return errs.Fail(errs.ExitFailed, "volume %s is attached to %s; detach it first", name, att[0].Name)
		}
		if err := util.Confirm(force, "remove volume "+name); err != nil {
			return err
		}
		if err := Remove(name); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		state.EmitEvent("volume", name, "rm", "")
		util.Outf("%s", name)
	}
	return nil
}

func backupCmd(args []string, h Hooks) error {
	var output string
	fs := cli.NewFlags()
	fs.Str("o,output", &output)
	args, err := fs.Parse(args, "usage: koto volume backup NAME [-o FILE]")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto volume backup NAME [-o FILE]")
	}
	vol, err := Load(args[0])
	if err != nil {
		return err
	}
	for _, attached := range AttachedTo(h, vol.Name) {
		if running(attached) {
			return errs.Fail(errs.ExitFailed, "stop vm %s before backing up volume %s", attached.Name, vol.Name)
		}
	}
	if output == "" {
		output = vol.Name + "." + vol.EffectiveFormat() + ".gz"
	}
	srcAbs, srcErr := filepath.Abs(Path(vol.Name))
	dstAbs, dstErr := filepath.Abs(output)
	if srcErr != nil || dstErr != nil {
		return errs.Fail(errs.ExitFailed, "resolve backup paths: %v", joinErrs(srcErr, dstErr))
	}
	if srcAbs == dstAbs {
		return errs.Fail(errs.ExitUsage, "backup output must not overwrite the volume file")
	}
	if err := BackupFile(Path(vol.Name), output); err != nil {
		return err
	}
	util.Outf("%s", output)
	return nil
}

func restoreCmd(args []string, h Hooks) error {
	var input string
	var force bool
	fs := cli.NewFlags()
	fs.Str("f,file", &input)
	fs.Bool("force", &force)
	args, err := fs.Parse(args, "usage: koto volume restore NAME -f BACKUP.gz [--force]")
	if err != nil {
		return err
	}
	if len(args) != 1 || input == "" {
		return errs.Fail(errs.ExitUsage, "usage: koto volume restore NAME -f BACKUP.gz [--force]")
	}
	return RestoreFile(args[0], input, force, h)
}

func snapshotCmd(args []string, h Hooks) error {
	if len(args) == 2 && args[0] == "create" {
		src, err := Load(args[1])
		if err != nil {
			return err
		}
		return CloneVolume(src.Name, src.Name+"-snapshot-"+timeStamp(), h)
	}
	if len(args) == 2 && args[0] == "ls" {
		if _, err := Load(args[1]); err != nil {
			return err
		}
		for _, vol := range List() {
			if strings.HasPrefix(vol.Name, args[1]+"-snapshot-") {
				util.Outf("%s", vol.Name)
			}
		}
		return nil
	}
	return errs.Fail(errs.ExitUsage, "usage: koto volume snapshot <create|ls> NAME")
}

func mountCmd(verb string, args []string) error {
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto volume %s NAME", verb)
	}
	vol, err := Load(args[0])
	if err != nil {
		return err
	}
	mountDir := filepath.Join(state.StatePath("tmp"), "volume-"+vol.Name)
	if verb == "mount" {
		if err := os.MkdirAll(mountDir, 0o700); err != nil {
			return errs.Fail(errs.ExitFailed, "create mountpoint: %v", err)
		}
		fstype := vol.EffectiveFormat()
		if fstype == "raw" {
			return errs.Fail(errs.ExitUsage, "raw volume %s has no formatted filesystem to mount on host", vol.Name)
		}
		opts := "loop"
		if vol.ReadOnly || fstype == "squashfs" {
			opts = "loop,ro"
		}
		if err := util.RunTool("mount", "-t", fstype, "-o", opts, Path(vol.Name), mountDir); err != nil {
			return err
		}
		util.Outf("%s", mountDir)
		return nil
	}
	if err := util.RunTool("umount", mountDir); err != nil {
		return err
	}
	_ = os.Remove(mountDir)
	util.Outf("%s", mountDir)
	return nil
}

func pruneCmd(args []string, h Hooks) error {
	var force bool
	fs := cli.NewFlags()
	fs.Bool("f,force", &force)
	args, err := fs.Parse(args, "usage: koto volume prune [-f]")
	if err != nil {
		return err
	}
	if len(args) != 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto volume prune [-f]")
	}
	var unused []*Volume
	var reclaimed int64
	for _, vol := range List() {
		if len(AttachedTo(h, vol.Name)) == 0 {
			unused = append(unused, vol)
			reclaimed += vol.Size
		}
	}
	if len(unused) == 0 {
		util.Outf("nothing to prune")
		return nil
	}
	if err := util.Confirm(force, fmt.Sprintf("remove %d unattached volumes (%s)", len(unused), util.HumanSize(reclaimed))); err != nil {
		return err
	}
	for _, vol := range unused {
		if err := Remove(vol.Name); err != nil {
			return errs.Fail(errs.ExitFailed, "remove volume %s: %v", vol.Name, err)
		}
		state.EmitEvent("volume", vol.Name, "prune", "")
		util.Outf("%s", vol.Name)
	}
	util.Outf("reclaimed %s", util.HumanSize(reclaimed))
	return nil
}

func joinErrs(a, b error) error {
	if a == nil {
		return b
	}
	return a
}
