package fc

import "net/url"

// NetworkInterface maps Firecracker PUT /network-interfaces/{iface_id} (v1.19.0-dev).
type NetworkInterface struct {
	IfaceID       string       `json:"iface_id"`
	HostDevName   string       `json:"host_dev_name"`
	GuestMAC      string       `json:"guest_mac,omitempty"`
	MTU           int          `json:"mtu,omitempty"`
	Queues        int          `json:"queues,omitempty"`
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
	return c.Do("PUT", "/network-interfaces/"+url.PathEscape(iface.IfaceID), iface)
}

func (c *Client) PatchNetworkInterface(patch NetworkInterfacePatch) error {
	return c.Do("PATCH", "/network-interfaces/"+url.PathEscape(patch.IfaceID), patch)
}

// DeleteNetworkInterface hot-unplugs a network interface in Firecracker 1.19.0-dev.
func (c *Client) DeleteNetworkInterface(ifaceID string, force bool) error {
	path := "/network-interfaces/" + url.PathEscape(ifaceID)
	if force {
		path += "?force=true"
	}
	return c.Do("DELETE", path, nil)
}
