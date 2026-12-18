package guestinit

import (
	"net"
	"syscall"

	"github.com/coffeeinit/koto/internal/agentproto"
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

// configureInterfaces assigns IPs to secondary NICs (eth1+) from koto.json
// via SIOCSIFADDR/SIOCSIFNETMASK and raises them. No default route: eth0
// (kernel ip=) keeps the gateway.
func configureInterfaces(cfg agentproto.GuestConfig) {
	for _, iface := range cfg.Interfaces {
		if err := setInterfaceAddr(iface.Name, iface.IP, iface.Prefix); err != nil {
			guestLogf("interface %s addr %s/%d: %v", iface.Name, iface.IP, iface.Prefix, err)
			continue
		}
		if err := setInterfaceUp(iface.Name); err != nil {
			guestLogf("interface %s up: %v", iface.Name, err)
		} else {
			guestLogf("interface %s %s/%d up", iface.Name, iface.IP, iface.Prefix)
		}
	}
}

func setInterfaceAddr(name, ip string, prefix int) error {
	parsed := net.ParseIP(ip).To4()
	if parsed == nil || prefix < 0 || prefix > 32 {
		return net.InvalidAddrError(ip)
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	mask := net.CIDRMask(prefix, 32)
	for _, req := range []struct {
		code uintptr
		addr net.IP
	}{{0x8916, parsed}, {0x891c, net.IP(mask)}} { // SIOCSIFADDR, SIOCSIFNETMASK
		var ifr [40]byte
		copy(ifr[:16], name)
		ifr[16] = 2 // AF_INET
		copy(ifr[20:24], req.addr.To4())
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req.code, uintptr(unsafe.Pointer(&ifr[0]))); errno != 0 {
			return errno
		}
	}
	return nil
}
