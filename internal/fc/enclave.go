package fc

import "net/url"

// Enclave maps Firecracker /enclave (v1.19.0-dev).
type Enclave struct {
	Enabled bool           `json:"enabled"`
	Config  map[string]any `json:"config,omitempty"`
	Vsock   map[string]any `json:"vsock,omitempty"`
}

func (c *Client) GetEnclave() (*Enclave, error) {
	var out Enclave
	if err := c.GetJSON("/enclave", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PutEnclave(e Enclave) error {
	return c.Do("PUT", "/enclave", e)
}

// Pmem maps Firecracker PUT /pmem/{id} (v1.19.0-dev).
type Pmem struct {
	ID          string       `json:"id"`
	PathOnHost  string       `json:"path_on_host"`
	RootDevice  bool         `json:"root_device,omitempty"`
	ReadOnly    bool         `json:"read_only,omitempty"`
	RateLimiter *RateLimiter `json:"rate_limiter,omitempty"`
}

// PmemPatch maps PATCH /pmem/{id}.
type PmemPatch struct {
	ID          string       `json:"id"`
	RateLimiter *RateLimiter `json:"rate_limiter,omitempty"`
}

func (c *Client) PutPmem(p Pmem) error {
	return c.Do("PUT", "/pmem/"+url.PathEscape(p.ID), p)
}

func (c *Client) PatchPmem(p PmemPatch) error {
	return c.Do("PATCH", "/pmem/"+url.PathEscape(p.ID), p)
}

func (c *Client) DeletePmem(id string, force bool) error {
	path := "/pmem/" + url.PathEscape(id)
	if force {
		path += "?force=true"
	}
	return c.Do("DELETE", path, nil)
}

// DevicePassthrough maps Firecracker PUT /device-passthrough/{id} (v1.19.0-dev).
type DevicePassthrough struct {
	ID         string         `json:"id"`
	Type       string         `json:"type,omitempty"`
	HostDevice string         `json:"host_device,omitempty"`
	PCIAddress string         `json:"pci_address,omitempty"`
	IOMMUGroup string         `json:"iommu_group,omitempty"`
	MSIVectors int            `json:"msi_vectors,omitempty"`
	BarSizeMiB int            `json:"bar_size_mib,omitempty"`
	Config     map[string]any `json:"config,omitempty"`
}

func (c *Client) PutDevicePassthrough(dev DevicePassthrough) error {
	return c.Do("PUT", "/device-passthrough/"+url.PathEscape(dev.ID), dev)
}

func (c *Client) DeleteDevicePassthrough(id string, force bool) error {
	path := "/device-passthrough/" + url.PathEscape(id)
	if force {
		path += "?force=true"
	}
	return c.Do("DELETE", path, nil)
}
