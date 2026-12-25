package fc

import "net/url"

// Enclave maps Firecracker /enclave (v1.19.0).
// EnclaveConfig maps swagger EnclaveConfig (PUT/GET /enclave).
type EnclaveConfig struct {
	CPUIDs        []int             `json:"cpu_ids,omitempty"`
	DebugMode     bool              `json:"debug_mode"`
	DirectMode    bool              `json:"direct_mode"`
	CPUOvercommit bool              `json:"cpu_overcommit"`
	CPUAccounting bool              `json:"cpu_accounting"`
	HotplugMode   bool              `json:"hotplug_mode"`
	NumaNodes     []EnclaveNumaNode `json:"numa_nodes,omitempty"`
}

// EnclaveNumaNode maps swagger EnclaveNumaNode.
type EnclaveNumaNode struct {
	ParentNuma int `json:"parent_numa"`
	VcpuCount  int `json:"vcpu_count"`
	MemSizeMiB int `json:"mem_size_mib"`
}

// Enclave is kept as an alias for the swagger type.
type Enclave = EnclaveConfig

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

// Pmem maps Firecracker PUT /pmem/{id} (v1.19.0).
type Pmem struct {
	ID          string       `json:"id"`
	PathOnHost  string       `json:"path_on_host"`
	RootDevice  bool         `json:"root_device"`
	ReadOnly    bool         `json:"read_only"`
	RateLimiter *RateLimiter `json:"rate_limiter,omitempty"`
}

// PmemPatch maps PATCH /pmem/{id}.
type PmemPatch struct {
	ID          string       `json:"id"`
	RateLimiter *RateLimiter `json:"rate_limiter,omitempty"`
}

func (c *Client) PutPmem(p Pmem) error {
	p.ID = SanitizeID(p.ID)
	return c.Do("PUT", "/pmem/"+url.PathEscape(p.ID), p)
}

func (c *Client) PatchPmem(p PmemPatch) error {
	p.ID = SanitizeID(p.ID)
	return c.Do("PATCH", "/pmem/"+url.PathEscape(p.ID), p)
}

// DeletePmem hot-unplugs a pmem device; graceful unplug polls
// GET /vm/config until it is gone.
func (c *Client) DeletePmem(id string, force bool) error {
	id = SanitizeID(id)
	if err := c.Do("DELETE", "/pmem/"+url.PathEscape(id), UnplugParams{Force: force}); err != nil {
		return err
	}
	if force {
		return nil
	}
	return c.waitDeviceGone("pmem", id, func(cfg *FullVmConfiguration) bool {
		for _, d := range cfg.Pmem {
			if d.ID == id {
				return false
			}
		}
		return true
	})
}

// DevicePassthrough maps Firecracker PUT /device-passthrough/{id} (v1.19.0).
// DevicePassthrough maps swagger DevicePassthrough: id + sbdf only.
type DevicePassthrough struct {
	ID   string `json:"id"`
	SBDF string `json:"sbdf"`
}

func (c *Client) PutDevicePassthrough(dev DevicePassthrough) error {
	dev.ID = SanitizeID(dev.ID)
	return c.Do("PUT", "/device-passthrough/"+url.PathEscape(dev.ID), dev)
}

// DeleteDevicePassthrough hot-unplugs a passthrough device; graceful
// unplug polls GET /vm/config until it is gone.
func (c *Client) DeleteDevicePassthrough(id string, force bool) error {
	id = SanitizeID(id)
	if err := c.Do("DELETE", "/device-passthrough/"+url.PathEscape(id), UnplugParams{Force: force}); err != nil {
		return err
	}
	if force {
		return nil
	}
	return c.waitDeviceGone("device-passthrough", id, func(cfg *FullVmConfiguration) bool {
		for _, d := range cfg.DevicePassthrough {
			if d.ID == id {
				return false
			}
		}
		return true
	})
}
