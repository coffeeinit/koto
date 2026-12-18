package guestinit

import (
	"fmt"
	"os"
	"syscall"
)

// mountWritableRoot creates a writable OverlayFS root over the immutable
// SquashFS image. Its upper layer is temporary and stored in /run.
func mountWritableRoot(overlayDevice string) error {
	base := "/run/koto-overlay"
	if overlayDevice != "" {
		base = "/run/koto-overlay-disk"
		if err := os.MkdirAll(base, 0o755); err != nil {
			return fmt.Errorf("create overlay mountpoint: %w", err)
		}
		if err := syscall.Mount(overlayDevice, base, "ext4", 0, ""); err != nil {
			return fmt.Errorf("mount writable overlay volume %s: %w", overlayDevice, err)
		}
	}
	lower := "/run/koto-overlay/lower"
	upper := base + "/upper"
	work := base + "/work"

	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("make root mounts private: %w", err)
	}

	for _, dir := range []string{lower, upper, work} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create overlay directory %s: %w", dir, err)
		}
	}

	if err := syscall.Mount("/", lower, "", syscall.MS_BIND, ""); err != nil {
		return fmt.Errorf("bind rootfs as overlay lower layer: %w", err)
	}

	if err := os.MkdirAll("/workspace", 0o755); err != nil {
		return fmt.Errorf("create overlay mountpoint /workspace: %w", err)
	}
	opts := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s", lower, upper, work)
	if err := syscall.Mount("overlay", "/workspace", "overlay", 0, opts); err != nil {
		return fmt.Errorf("mount writable overlay: %w", err)
	}

	if err := os.MkdirAll("/workspace/oldroot", 0o755); err != nil {
		return fmt.Errorf("create old root mountpoint: %w", err)
	}

	if err := syscall.PivotRoot("/workspace", "/workspace/oldroot"); err != nil {
		return fmt.Errorf("switch to writable root: %w", err)
	}

	if err := syscall.Chdir("/"); err != nil {
		return fmt.Errorf("change to new root: %w", err)
	}

	// Preserve the base mounts after the root switch.
	for _, name := range []string{"proc", "sys", "dev", "tmp", "run", "var/log", "var/tmp"} {
		_ = os.MkdirAll("/"+name, 0o755)
		source := "/oldroot/" + name
		target := "/" + name

		if err := syscall.Mount(source, target, "", syscall.MS_MOVE, ""); err != nil {
			return fmt.Errorf("move %s mount into new root: %w", name, err)
		}
	}

	if err := syscall.Unmount("/oldroot", syscall.MNT_DETACH); err != nil {
		return fmt.Errorf("detach old root: %w", err)
	}

	guestLogf("mounted writable OverlayFS root")
	return nil
}
