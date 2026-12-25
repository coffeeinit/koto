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
