package image

import (
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

// WritablePaths are guaranteed writable in every guest, whatever the
// rootfs format: tmpfs mounts plus the overlay upper layer. Apps that
// log to /var/log or scratch in /tmp must never hit a read-only error
// on a squashfs image.
var WritablePaths = []string{"/tmp", "/run", "/var/log", "/var/tmp", "/var/cache"}

// NormalizeFormat validates an image format flag value. "" means default.
func NormalizeFormat(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "", "squashfs", "ext4":
		return s, nil
	}
	return "", errs.Fail(errs.ExitUsage, "invalid --format %q (want ext4 or squashfs; or use --ext4 / --squashfs)", s)
}

// FormatNotice is the human line printed after pull/build/convert so the
// user always knows which format they got and what is writable.
func FormatNotice(format string) string {
	if format == "ext4" {
		return "rootfs format: ext4 (writable root filesystem; writes persist in the VM rootfs)"
	}
	return "rootfs format: squashfs (read-only image; writable: " +
		strings.Join(WritablePaths, ", ") +
		" via tmpfs + overlay upper layer, lost on VM removal; " +
		"use --format ext4 for a writable root, or --writable-overlay VOLUME at run time for persistent writes; " +
		"warning: apps writing outside those paths rely on the overlay and may fail if it is unavailable)"
}

// FormatWarning is the short warning for JSON progress events ("" for ext4).
func FormatWarning(format string) string {
	if format == "ext4" {
		return ""
	}
	return "squashfs rootfs is read-only; writable paths are " + strings.Join(WritablePaths, ", ") +
		" (tmpfs/overlay, not persistent). Use --format ext4 or --writable-overlay for persistent writes."
}
