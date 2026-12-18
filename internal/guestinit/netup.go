package guestinit

import (
	"syscall"
	"unsafe"
)

// bringUpInterfaces raises lo (and eth0 if present). Kernel ip= config
// brings eth0 up but not loopback; without lo, nginx's entrypoint adds
// `listen [::]:80` (it sees /proc/net/if_inet6) and the master dies on
// bind, keep-alive hides it, and published ports refuse instantly.
func bringUpInterfaces() {
	for _, name := range []string{"lo", "eth0"} {
		if err := setInterfaceUp(name); err != nil {
			guestLogf("interface %s up: %v", name, err)
		}
	}
}

func setInterfaceUp(name string) error {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	var ifr [40]byte // struct ifreq
	copy(ifr[:16], name)
	// SIOCGIFFLAGS
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd),
		uintptr(0x8913), uintptr(unsafe.Pointer(&ifr[0]))); errno != 0 {
		return errno
	}
	flags := uint16(ifr[16]) | uint16(ifr[17])<<8
	flags |= syscall.IFF_UP | syscall.IFF_RUNNING
	ifr[16] = byte(flags)
	ifr[17] = byte(flags >> 8)
	// SIOCSIFFLAGS
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd),
		uintptr(0x8914), uintptr(unsafe.Pointer(&ifr[0]))); errno != 0 {
		return errno
	}
	return nil
}
