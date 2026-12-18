package guestinit

import (
	"fmt"
	"os"
	"syscall"
)

// mountWritableRoot creates a writable OverlayFS root over the immutable
// SquashFS image. Its upper layer is temporary and stored in /run
// (tmpfs), or on the persistent overlay volume when one is attached.
//
// The overlay mountpoint lives on tmpfs (/run/koto-overlay/newroot),
// NOT in the image: the squashfs root is read-only and most images
// have no /workspace to mount over, which made the overlay fail and
// left apps hitting read-only /var/cache etc.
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
	newroot := "/run/koto-overlay/newroot"

	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("make root mounts private: %w", err)
	}

	for _, dir := range []string{lower, upper, work, newroot} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create overlay directory %s: %w", dir, err)
		}
	}

	if err := syscall.Mount("/", lower, "", syscall.MS_BIND, ""); err != nil {
		return fmt.Errorf("bind rootfs as overlay lower layer: %w", err)
	}

	// userxattr: upper on tmpfs has no trusted.* xattrs; without it
	// the overlay mount fails on tmpfs-backed upper layers.
	opts := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s,userxattr", lower, upper, work)
	if err := syscall.Mount("overlay", newroot, "overlay", 0, opts); err != nil {
		plain := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s", lower, upper, work)
		if err2 := syscall.Mount("overlay", newroot, "overlay", 0, plain); err2 != nil {
			return fmt.Errorf("mount writable overlay: %w", err)
		}
	}

	if err := os.MkdirAll(newroot+"/oldroot", 0o755); err != nil {
		return fmt.Errorf("create old root mountpoint: %w", err)
	}

	if err := syscall.PivotRoot(newroot, newroot+"/oldroot"); err != nil {
		return fmt.Errorf("switch to writable root: %w", err)
	}

	if err := syscall.Chdir("/"); err != nil {
		return fmt.Errorf("change to new root: %w", err)
	}

	// Fresh base mounts in the new root. The old /run tmpfs (holding
	// the overlay upper/work) stays alive through the overlay mount
	// itself; a fresh tmpfs /run + writable paths are mounted by
	// mountWritableTmpfs right after this returns.
	_ = syscall.Mount("proc", "/proc", "proc", 0, "")
	_ = syscall.Mount("sysfs", "/sys", "sysfs", 0, "")
	_ = syscall.Mount("devtmpfs", "/dev", "devtmpfs", 0, "")

	if err := syscall.Unmount("/oldroot", syscall.MNT_DETACH); err != nil {
		guestLogf("detach old root: %v (continuing)", err)
	}

	guestLogf("mounted writable OverlayFS root")
	return nil
}
