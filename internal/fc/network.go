package fc

import "net/url"

// NetworkInterface maps Firecracker PUT /network-interfaces/{iface_id} (v1.19.0).
type NetworkInterface struct {
	IfaceID       string       `json:"iface_id"`
	HostDevName   string       `json:"host_dev_name"`
	GuestMAC      string       `json:"guest_mac,omitempty"`
	MTU           int          `json:"mtu,omitempty"`
	DmbSizeMiB    int          `json:"dmb_size_mib,omitempty"`
	RxRateLimiter *RateLimiter `json:"rx_rate_limiter,omitempty"`
	TxRateLimiter *RateLimiter `json:"tx_rate_limiter,omitempty"`
}

// NetworkInterfacePatch maps PATCH /network-interfaces/{iface_id}.
type NetworkInterfacePatch struct {
	IfaceID       string       `json:"iface_id"`
	RxRateLimiter *RateLimiter `json:"rx_rate_limiter,omitempty"`
	TxRateLimiter *RateLimiter `json:"tx_rate_limiter,omitempty"`
}

func (c *Client) PutNetworkInterface(iface NetworkInterface) error {
	iface.IfaceID = SanitizeID(iface.IfaceID)
	return c.Do("PUT", "/network-interfaces/"+url.PathEscape(iface.IfaceID), iface)
}

func (c *Client) PatchNetworkInterface(patch NetworkInterfacePatch) error {
	patch.IfaceID = SanitizeID(patch.IfaceID)
	return c.Do("PATCH", "/network-interfaces/"+url.PathEscape(patch.IfaceID), patch)
}

// DeleteNetworkInterface hot-unplugs a network interface in Firecracker 1.19.0.
// Graceful unplug polls GET /vm/config until the interface is gone.
func (c *Client) DeleteNetworkInterface(ifaceID string, force bool) error {
	ifaceID = SanitizeID(ifaceID)
	if err := c.Do("DELETE", "/network-interfaces/"+url.PathEscape(ifaceID), UnplugParams{Force: force}); err != nil {
		return err
	}
	if force {
		return nil
	}
	return c.waitDeviceGone("network interface", ifaceID, func(cfg *FullVmConfiguration) bool {
		for _, n := range cfg.NetworkInterfaces {
			if n.IfaceID == ifaceID {
				return false
			}
		}
		return true
	})
}
