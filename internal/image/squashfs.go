package image

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
)

// Deterministic squashfs packing: rebuilding the same rootfs tree
// must give the same image digest, so a digest identifies content,
// not build time or build host. squashfsArgs pins every input
// mksquashfs would otherwise take from the environment:
//
//   - -mkfs-time/-all-time: filesystem and per-file timestamps are
//     the epoch below, not wall-clock / file mtimes;
//   - -no-xattrs: host xattrs (SELinux labels, ACLs set by the
//     extracting host) are not baked in;
//   - -b 131072 and an explicit compression level: block size and
//     level do not drift with tool defaults;
//   - -processors 1: compression work is not split across a
//     host-dependent number of workers.
//
// File ownership (uid/gid) and modes are preserved on purpose:
// they are image semantics (nonroot users, setuid binaries), so
// digest stability is per identical tree including owners.
// Directory entry order is already sorted by mksquashfs.
//
// The epoch is SOURCE_DATE_EPOCH when set (reproducible-builds
// convention), else 0.
func squashfsEpoch() (string, error) {
	s := strings.TrimSpace(os.Getenv("SOURCE_DATE_EPOCH"))
	if s == "" {
		return "0", nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return "", errs.Fail(errs.ExitUsage, "invalid SOURCE_DATE_EPOCH %q (want non-negative unix seconds)", s)
	}
	return strconv.FormatInt(n, 10), nil
}

// squashfsArgs builds the full mksquashfs argument list for packing
// rootDir to outFile with the given compression.
func squashfsArgs(rootDir, outFile, comp, epoch string) []string {
	args := []string{rootDir, outFile, "-comp", comp}
	// Pin the level so a tool-default change cannot change digests.
	// lz4 has no numeric level in mksquashfs (only -Xhc), so it is
	// left at its single default mode.
	switch comp {
	case "zstd":
		args = append(args, "-Xcompression-level", "3")
	case "gzip":
		args = append(args, "-Xcompression-level", "9")
	case "xz":
		args = append(args, "-Xcompression-level", "6")
	}
	return append(args,
		"-b", "131072",
		"-noappend", "-no-progress", "-quiet",
		"-mkfs-time", epoch,
		"-all-time", epoch,
		"-root-time", epoch,
		"-no-xattrs",
		"-processors", "1",
	)
}

// squashfsOptionalFlags are the determinism flags older
// squashfs-tools may not support; each takes exactly one value.
// They are dropped (with their value) when the installed
// mksquashfs -help does not list them, so packing still works on
// old hosts — with a digest that is then only as stable as that
// tool allows, never a hard failure.
var squashfsOptionalFlags = map[string]bool{
	"-mkfs-time":          true,
	"-all-time":           true,
	"-root-time":          true,
	"-no-xattrs":          true, // takes no value; see filter below
	"-processors":         true,
	"-Xcompression-level": true,
}

// filterSquashfsArgs drops optional flags absent from helpText.
func filterSquashfsArgs(args []string, helpText string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if squashfsOptionalFlags[a] && !strings.Contains(helpText, a) {
			if a != "-no-xattrs" && i+1 < len(args) {
				i++ // drop the flag's value too
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

var (
	mksquashfsHelpOnce sync.Once
	mksquashfsHelpText string
)

// mksquashfsHelp returns the installed tool's -help text (probed
// once). On probe failure it returns a text listing every optional
// flag, i.e. assume a modern tool: a genuinely old tool then fails
// loudly at pack time instead of silently packing non-deterministically.
func mksquashfsHelp() string {
	mksquashfsHelpOnce.Do(func() {
		out, err := exec.Command("mksquashfs", "-help").CombinedOutput()
		if err != nil && len(out) == 0 {
			mksquashfsHelpText = "-mkfs-time -all-time -root-time -no-xattrs -processors -Xcompression-level"
			return
		}
		mksquashfsHelpText = string(out)
	})
	return mksquashfsHelpText
}

// DeterministicSquashfsArgs is the exported form for other pack
// paths (volumes) so every squashfs koto writes is reproducible.
func DeterministicSquashfsArgs(rootDir, outFile, comp string) ([]string, error) {
	epoch, err := squashfsEpoch()
	if err != nil {
		return nil, err
	}
	return filterSquashfsArgs(squashfsArgs(rootDir, outFile, comp, epoch), mksquashfsHelp()), nil
}

// normalizeTreeTimes sets every mtime under root to epoch. Fallback
// for mksquashfs builds without -all-time: without it file mtimes
// leak into the image and rebuild digests change. Symlinks are not
// followed (their own timestamps are not stored by squashfs).
func normalizeTreeTimes(root, epoch string) error {
	n, err := strconv.ParseInt(epoch, 10, 64)
	if err != nil {
		return err
	}
	t := time.Unix(n, 0)
	return filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		return os.Chtimes(path, t, t)
	})
}

// squashfsAllTimeSupported reports whether help lists -all-time.
func squashfsAllTimeSupported(helpText string) bool {
	return strings.Contains(helpText, "-all-time")
}
