package fc

// Vsock maps Firecracker PUT /vsock (v1.19.0-dev).
type Vsock struct {
	VsockID    string `json:"vsock_id,omitempty"`
	GuestCID   int    `json:"guest_cid"`
	UDSPath    string `json:"uds_path"`
	DmbSizeMiB int    `json:"dmb_size_mib,omitempty"`
}

func (c *Client) PutVsock(v Vsock) error {
	return c.Do("PUT", "/vsock", v)
}
