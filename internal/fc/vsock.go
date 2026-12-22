package fc

// Vsock maps Firecracker PUT /vsock (v1.19.0).
type Vsock struct {
	// VsockID is kept for YAML/record/inspect round-trip only.
	// Firecracker deprecates vsock_id in PUT /vsock, so never send it.
	VsockID    string `json:"vsock_id,omitempty"`
	GuestCID   int    `json:"guest_cid"`
	UDSPath    string `json:"uds_path"`
	DmbSizeMiB int    `json:"dmb_size_mib,omitempty"`
}

func (c *Client) PutVsock(v Vsock) error {
	v.VsockID = "" // deprecated in Firecracker PUT /vsock: never send
	return c.Do("PUT", "/vsock", v)
}
