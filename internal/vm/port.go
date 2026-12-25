package vm

import "github.com/coffeeinit/koto/internal/errs"

// PortGroup / PortForward: port publishing and host DNAT were
// removed (simpler surface, no silent no-op). Reach the guest at
// its own IP subject to the baked networking.firewall allow_in;
// change allow_in in firecracker.yml and rebuild the image.
func PortGroup(rest []string) error {
	return errs.Fail(errs.ExitUsage, "koto port removed: no host port publishing/DNAT; reach the guest at its IP (koto ps / koto inspect NAME) subject to baked networking.firewall allow_in in firecracker.yml (edit + rebuild to change), ssh root@<vm-ip> yourself")
}

func PortForward(rest []string) error {
	return errs.Fail(errs.ExitUsage, "koto port-forward removed: no host port publishing/DNAT; reach the guest at its IP (koto ps / koto inspect NAME) subject to baked networking.firewall allow_in in firecracker.yml (edit + rebuild to change), ssh root@<vm-ip> yourself")
}
