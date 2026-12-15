package fc

// MachineConfiguration maps Firecracker /machine-config (v1.19.0-dev).
type MachineConfiguration struct {
	VcpuCount        int    `json:"vcpu_count"`
	MemSizeMiB       int    `json:"mem_size_mib"`
	SMT              bool   `json:"smt,omitempty"`
	CPUTemplate      string `json:"cpu_template,omitempty"`      // None|C3|T2|T2S|T2CL|T2A|V1N1
	HugePages        string `json:"huge_pages,omitempty"`        // None|Transparent|2M
	TrackDirtyPages  bool   `json:"track_dirty_pages,omitempty"` // dirty page tracking for diff snapshots
	PCIeHotplugPorts int    `json:"pcie_hotplug_ports,omitempty"` // 0..31 (new in 1.19.0-dev)
}

// MachineConfigPatch maps PATCH /machine-config updates.
type MachineConfigPatch struct {
	VcpuCount        *int    `json:"vcpu_count,omitempty"`
	MemSizeMiB       *int    `json:"mem_size_mib,omitempty"`
	SMT              *bool   `json:"smt,omitempty"`
	CPUTemplate      *string `json:"cpu_template,omitempty"`
	HugePages        *string `json:"huge_pages,omitempty"`
	TrackDirtyPages  *bool   `json:"track_dirty_pages,omitempty"`
	PCIeHotplugPorts *int    `json:"pcie_hotplug_ports,omitempty"`
}

// CpuConfig maps Firecracker /cpu-config custom CPU templates.
type CpuConfig struct {
	KvmCapabilities []string `json:"kvm_capabilities,omitempty"`
	CpuidModifiers  []any    `json:"cpuid_modifiers,omitempty"`
	MsrModifiers    []any    `json:"msr_modifiers,omitempty"`
	RegModifiers    []any    `json:"reg_modifiers,omitempty"`
	VcpuFeatures    []any    `json:"vcpu_features,omitempty"`
}

// BootSource maps Firecracker /boot-source.
type BootSource struct {
	KernelImagePath string `json:"kernel_image_path"`
	BootArgs        string `json:"boot_args,omitempty"`
	InitrdPath      string `json:"initrd_path,omitempty"`
}

// InstanceInfo maps GET /.
type InstanceInfo struct {
	ID         string `json:"id"`
	State      string `json:"state"`
	VmmVersion string `json:"vmm_version"`
	AppName    string `json:"app_name"`
}

// FirecrackerVersion maps GET /version.
type FirecrackerVersion struct {
	FirecrackerVersion string `json:"firecracker_version"`
}

// InstanceActionInfo maps PUT /actions.
type InstanceActionInfo struct {
	ActionType string `json:"action_type"` // FlushMetrics|InstanceStart|SendCtrlAltDel
}

// VmState maps PATCH /vm.
type VmState struct {
	State string `json:"state"` // Paused|Resumed
}

// ValidCPUTemplates lists all CPU template enums supported in Firecracker 1.19.0-dev.
var ValidCPUTemplates = []string{"None", "C3", "T2", "T2S", "T2CL", "T2A", "V1N1"}

// IsValidCPUTemplate reports whether s is a valid Firecracker CPU template enum.
func IsValidCPUTemplate(s string) bool {
	for _, t := range ValidCPUTemplates {
		if t == s {
			return true
		}
	}
	return false
}

// IsValidHugePages reports whether s is a valid Firecracker huge_pages enum.
func IsValidHugePages(s string) bool {
	return s == "None" || s == "Transparent" || s == "2M"
}

func (c *Client) GetInstanceInfo() (*InstanceInfo, error) {
	var out InstanceInfo
	if err := c.GetJSON("/", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) GetMachineConfig() (*MachineConfiguration, error) {
	var out MachineConfiguration
	if err := c.GetJSON("/machine-config", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PutMachineConfig(cfg MachineConfiguration) error {
	return c.Do("PUT", "/machine-config", cfg)
}

func (c *Client) PatchMachineConfig(patch MachineConfigPatch) error {
	return c.Do("PATCH", "/machine-config", patch)
}

func (c *Client) GetCpuConfig() (*CpuConfig, error) {
	var out CpuConfig
	if err := c.GetJSON("/cpu-config", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PutCpuConfig(cfg CpuConfig) error {
	return c.Do("PUT", "/cpu-config", cfg)
}

func (c *Client) GetBootSource() (*BootSource, error) {
	var out BootSource
	if err := c.GetJSON("/boot-source", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PutBootSource(bs BootSource) error {
	return c.Do("PUT", "/boot-source", bs)
}

func (c *Client) PutAction(actionType string) error {
	return c.Do("PUT", "/actions", InstanceActionInfo{ActionType: actionType})
}
