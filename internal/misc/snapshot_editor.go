package misc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// SnapshotEditorCmd implements koto snapshot-editor [args...]: a validated
// passthrough to Firecracker's snapshot-editor companion binary. Snapshot
// file arguments must exist; without the binary it fails clearly.
func SnapshotEditorCmd(rest []string) error {
	bin, err := exec.LookPath("snapshot-editor")
	if err != nil {
		if p := os.Getenv("KOTO_SNAPSHOT_EDITOR"); p != "" {
			bin = p
		} else {
			return errs.Fail(errs.ExitHost, "snapshot-editor binary not found on PATH (install it from the Firecracker %s release or set KOTO_SNAPSHOT_EDITOR)", "1.19.0")
		}
	}
	for _, a := range rest {
		if strings.HasSuffix(a, ".snap") || strings.HasSuffix(a, ".mem") || strings.Contains(a, string(filepath.Separator)) {
			if _, err := os.Stat(a); err != nil {
				return errs.Fail(errs.ExitNotFound, "snapshot file %s not found", a)
			}
		}
	}
	cmd := exec.Command(bin, rest...)
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return errs.Fail(ee.ExitCode(), "snapshot-editor exited %d", ee.ExitCode())
		}
		return errs.Fail(errs.ExitHost, "run snapshot-editor: %v", err)
	}
	_ = util.Outf
	return nil
}
