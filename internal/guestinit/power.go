package guestinit

import "syscall"

// powerOff ends the microVM. It asks for a restart, not a power-off, because
// with reboot=k Firecracker sees the reset and exits. A plain halt leaves the
// VMM running, and koto would then show the VM as running.
func powerOff() {
	_ = syscall.Reboot(syscall.LINUX_REBOOT_CMD_RESTART)
}
