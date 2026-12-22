package volume

import (
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// BackupFile writes a gzip copy of a volume image.
func BackupFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "open volume: %v", err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "create backup: %v", err)
	}
	zw := gzip.NewWriter(out)
	_, copyErr := io.Copy(zw, in)
	gzipErr := zw.Close()
	fileErr := out.Close()
	if copyErr != nil {
		return errs.Fail(errs.ExitFailed, "write backup: %v", copyErr)
	}
	if gzipErr != nil {
		return errs.Fail(errs.ExitFailed, "finish backup: %v", gzipErr)
	}
	if fileErr != nil {
		return errs.Fail(errs.ExitFailed, "close backup: %v", fileErr)
	}
	return nil
}

// RestoreFile writes a volume from a gzip backup. The filesystem is checked before the volume is installed.
func RestoreFile(name, input string, force bool, h Hooks) error {
	if err := util.ValidName("volume", name); err != nil {
		return err
	}
	// Replacing an existing volume keeps its identity (ID); a fresh
	// restore gets a new one from Save.
	keepID := ""
	if existing, err := Load(name); err == nil {
		name = existing.Name
		keepID = existing.ID
	} else if errs.IsAmbiguous(err) {
		return err
	}
	if _, err := os.Stat(Path(name)); err == nil {
		if !force {
			return errs.Fail(errs.ExitFailed, "volume %q already exists (use --force to replace it)", name)
		}
		if att := AttachedTo(h, name); len(att) > 0 {
			return errs.Fail(errs.ExitFailed, "volume %s is attached to %s; detach it before restore", name, att[0].Name)
		}
	} else if !os.IsNotExist(err) {
		return errs.Fail(errs.ExitFailed, "inspect target volume: %v", err)
	}
	file, err := os.Open(input)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "open backup: %v", err)
	}
	defer file.Close()
	zr, err := gzip.NewReader(file)
	if err != nil {
		return errs.Fail(errs.ExitUsage, "invalid gzip volume backup: %v", err)
	}
	defer zr.Close()
	if err := state.EnsureHome(); err != nil {
		return err
	}
	tmp := filepath.Join(state.StatePath("tmp"), "volume-restore-"+util.RandSuffix(8))
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "create restored volume: %v", err)
	}
	_, copyErr := io.Copy(out, zr)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return errs.Fail(errs.ExitFailed, "restore volume data: %v", copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return errs.Fail(errs.ExitFailed, "close restored volume: %v", closeErr)
	}
	info, err := os.Stat(tmp)
	if err != nil {
		_ = os.Remove(tmp)
		return errs.Fail(errs.ExitFailed, "inspect restored volume: %v", err)
	}
	if info.Size() < 16<<20 {
		_ = os.Remove(tmp)
		return errs.Fail(errs.ExitUsage, "backup is too small to be a valid volume")
	}
	if _, err := util.LookTool("e2fsck"); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	check, err := exec.Command("e2fsck", "-fn", tmp).CombinedOutput()
	if err != nil {
		_ = os.Remove(tmp)
		return errs.Fail(errs.ExitFailed, "restored filesystem check failed: %s", strings.TrimSpace(string(check)))
	}
	if err := os.Rename(tmp, Path(name)); err != nil {
		_ = os.Remove(tmp)
		return errs.Fail(errs.ExitFailed, "install restored volume: %v", err)
	}
	if err := Save(&Volume{ID: keepID, Name: name, Size: info.Size(), Created: util.NowStamp()}); err != nil {
		return errs.Fail(errs.ExitFailed, "save restored volume metadata: %v", err)
	}
	state.EmitEvent("volume", name, "restore", input)
	util.Outf("%s", name)
	return nil
}

// CP copies files between the host and a volume. One side must be VOLUME:/path.
// A volume that is attached to a VM cannot be copied: it would be mounted twice.
func CP(source, destination string, h Hooks) error {
	srcVol, srcIsVol, err := parseCopySide(source)
	if err != nil {
		return err
	}
	dstVol, dstIsVol, err := parseCopySide(destination)
	if err != nil {
		return err
	}
	if !srcIsVol && !dstIsVol {
		return errs.Fail(errs.ExitUsage, "at least one path must use VOLUME:/path syntax")
	}
	var names []string
	if srcIsVol {
		names = append(names, srcVol.volume)
	}
	if dstIsVol && (!srcIsVol || dstVol.volume != srcVol.volume) {
		names = append(names, dstVol.volume)
	}
	mounts := map[string]string{}
	var mounted []string
	unmountAll := func() error {
		var first error
		for i := len(mounted) - 1; i >= 0; i-- {
			if err := util.RunTool("umount", mounted[i]); err != nil && first == nil {
				first = err
			}
			_ = os.Remove(mounted[i])
		}
		return first
	}
	for _, name := range names {
		vol, err := Load(name)
		if err != nil {
			return err
		}
		if len(AttachedTo(h, name)) > 0 {
			return errs.Fail(errs.ExitFailed, "detach volume %s from its VM before copying directly", name)
		}
		mountDir, err := os.MkdirTemp(state.StatePath("tmp"), "volume-cp-")
		if err != nil {
			return errs.Fail(errs.ExitFailed, "create volume mountpoint: %v", err)
		}
		if err := util.RunTool("mount", "-o", "loop", Path(vol.Name), mountDir); err != nil {
			_ = os.Remove(mountDir)
			_ = unmountAll()
			return err
		}
		mounts[name] = mountDir
		mounted = append(mounted, mountDir)
	}
	var copyErr error
	var src, dst string
	if srcIsVol {
		src, copyErr = pathInsideVolume(mounts[srcVol.volume], srcVol.path, false)
	} else {
		src, copyErr = filepath.Abs(source)
	}
	if copyErr == nil {
		if dstIsVol {
			dst, copyErr = pathInsideVolume(mounts[dstVol.volume], dstVol.path, true)
		} else {
			dst, copyErr = filepath.Abs(destination)
		}
	}
	if copyErr == nil {
		copyErr = copyRegularOrDirectory(src, dst)
	}
	unmountErr := unmountAll()
	if copyErr != nil {
		return copyErr
	}
	if unmountErr != nil {
		return unmountErr
	}
	util.Outf("%s", destination)
	return nil
}

type copySide struct {
	volume string
	path   string
}

func parseCopySide(value string) (copySide, bool, error) {
	name, path, ok := strings.Cut(value, ":")
	if !ok || path == "" || !strings.HasPrefix(path, "/") {
		return copySide{}, false, nil
	}
	if util.ValidName("volume", name) != nil {
		return copySide{}, false, nil
	}
	vol, err := Load(name)
	if err != nil {
		if errs.IsAmbiguous(err) {
			return copySide{}, false, err
		}
		return copySide{}, false, nil
	}
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		return copySide{}, false, nil
	}
	// Canonical name: cp by ID prefix mounts/attaches-checks the
	// real volume, not a prefix-named ghost.
	return copySide{volume: vol.Name, path: clean}, true, nil
}

// pathInsideVolume maps a guest path onto the mounted volume. Symlinks are refused.
func pathInsideVolume(root, path string, create bool) (string, error) {
	rel := strings.TrimPrefix(filepath.Clean(path), string(filepath.Separator))
	current := root
	if rel == "." || rel == "" {
		return root, nil
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if os.IsNotExist(err) && create && i < len(parts)-1 {
			if err := os.Mkdir(current, 0o755); err != nil && !os.IsExist(err) {
				return "", err
			}
			info, err = os.Lstat(current)
		}
		if err != nil {
			if os.IsNotExist(err) && i == len(parts)-1 {
				return current, nil
			}
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", errs.Fail(errs.ExitFailed, "refusing to follow symlink in volume path %q", path)
		}
		if i < len(parts)-1 && !info.IsDir() {
			return "", errs.Fail(errs.ExitFailed, "volume path component %q is not a directory", part)
		}
	}
	return current, nil
}

func copyRegularOrDirectory(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errs.Fail(errs.ExitFailed, "refusing to copy symlink %q", src)
	}
	if info.IsDir() {
		return copyTreeNoSymlinks(src, dst)
	}
	if !info.Mode().IsRegular() {
		return errs.Fail(errs.ExitFailed, "unsupported file type: %s", src)
	}
	if target, err := os.Stat(dst); err == nil && target.IsDir() {
		dst = filepath.Join(dst, filepath.Base(src))
	}
	return util.CopyFile(src, dst, info.Mode().Perm())
}

func copyTreeNoSymlinks(src, dst string) error {
	return filepath.WalkDir(src, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return errs.Fail(errs.ExitFailed, "refusing to copy symlink %q", path)
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errs.Fail(errs.ExitFailed, "unsupported file type: %s", path)
		}
		return util.CopyFile(path, target, info.Mode().Perm())
	})
}

func runCombined(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return string(out), err
}

func exitCode(err error) (int, bool) {
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), true
	}
	return 0, false
}

func timeStamp() string { return time.Now().UTC().Format("20060102-150405") }
