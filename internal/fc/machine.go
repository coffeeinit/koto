package fc

// MachineConfiguration maps Firecracker /machine-config (v1.19.0).
type MachineConfiguration struct {
	VcpuCount        int         `json:"vcpu_count"`
	MemSizeMiB       int         `json:"mem_size_mib"`
	SMT              bool        `json:"smt"`                    // explicit false must be sent on PUT
	CPUTemplate      string      `json:"cpu_template,omitempty"` // None|C3|T2|T2S|T2CL|T2A|V1N1
	HugePages        string      `json:"huge_pages,omitempty"`   // None|Transparent|2M
	TrackDirtyPages  bool        `json:"track_dirty_pages"`      // dirty page tracking for diff snapshots
	PCIeHotplugPorts int         `json:"pcie_hotplug_ports"`     // explicit 0 disables hotplug // 0..31 (new in 1.19.0)
	MemBackend       *MemBackend `json:"mem_backend,omitempty"`  // SharedMemfd only here; File is snapshot-load
}

// MachineConfigPatch maps PATCH /machine-config updates.
type MachineConfigPatch struct {
	VcpuCount        *int        `json:"vcpu_count,omitempty"`
	MemSizeMiB       *int        `json:"mem_size_mib,omitempty"`
	SMT              *bool       `json:"smt,omitempty"`
	CPUTemplate      *string     `json:"cpu_template,omitempty"`
	HugePages        *string     `json:"huge_pages,omitempty"`
	TrackDirtyPages  *bool       `json:"track_dirty_pages,omitempty"`
	PCIeHotplugPorts *int        `json:"pcie_hotplug_ports,omitempty"`
	MemBackend       *MemBackend `json:"mem_backend,omitempty"`
}

// CpuConfig maps Firecracker /cpu-config custom CPU templates.
type CpuConfig struct {
	KvmCapabilities []string              `json:"kvm_capabilities,omitempty"`
	CpuidModifiers  []CpuidLeafModifier   `json:"cpuid_modifiers,omitempty"`
	MsrModifiers    []MsrModifier         `json:"msr_modifiers,omitempty"`
	RegModifiers    []ArmRegisterModifier `json:"reg_modifiers,omitempty"`
	VcpuFeatures    []VcpuFeatures        `json:"vcpu_features,omitempty"`
}

// CpuidLeafModifier maps swagger CpuidLeafModifier.
type CpuidLeafModifier struct {
	Leaf      string                  `json:"leaf"`
	Subleaf   string                  `json:"subleaf"`
	Flags     int                     `json:"flags"`
	Modifiers []CpuidRegisterModifier `json:"modifiers"`
}

// CpuidRegisterModifier maps swagger CpuidRegisterModifier.
type CpuidRegisterModifier struct {
	Register string `json:"register"`
	Bitmap   string `json:"bitmap"`
}

// MsrModifier maps swagger MsrModifier.
type MsrModifier struct {
	Addr   string `json:"addr"`
	Bitmap string `json:"bitmap"`
}

// ArmRegisterModifier maps swagger ArmRegisterModifier.
type ArmRegisterModifier struct {
	Addr   string `json:"addr"`
	Bitmap string `json:"bitmap"`
}

// VcpuFeatures maps swagger VcpuFeatures.
type VcpuFeatures struct {
	Index  int    `json:"index"`
	Bitmap string `json:"bitmap"`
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

// ValidCPUTemplates lists all CPU template enums supported in Firecracker 1.19.0.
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
	return InEnum(HugePagesValues, s)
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

// GetCpuConfig: official /cpu-config is PUT-only; read via GET /vm/config.
func (c *Client) GetCpuConfig() (*CpuConfig, error) {
	cfg, err := c.GetVmConfig()
	if err != nil {
		return nil, err
	}
	return cfg.CpuConfig, nil
}

func (c *Client) PutCpuConfig(cfg CpuConfig) error {
	return c.Do("PUT", "/cpu-config", cfg)
}

// GetBootSource: official /boot-source is PUT-only; read via GET /vm/config.
func (c *Client) GetBootSource() (*BootSource, error) {
	cfg, err := c.GetVmConfig()
	if err != nil {
		return nil, err
	}
	return cfg.BootSource, nil
}

func (c *Client) PutBootSource(bs BootSource) error {
	return c.Do("PUT", "/boot-source", bs)
}

func (c *Client) PutAction(actionType string) error {
	return c.Do("PUT", "/actions", InstanceActionInfo{ActionType: actionType})
}

// GetVersion maps GET /version.
func (c *Client) GetVersion() (*FirecrackerVersion, error) {
	var out FirecrackerVersion
	if err := c.GetJSON("/version", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// FullVmConfiguration maps GET /vm/config (swagger FullVmConfiguration).
type FullVmConfiguration struct {
	Balloon           *Balloon              `json:"balloon,omitempty"`
	Drives            []Drive               `json:"drives,omitempty"`
	BootSource        *BootSource           `json:"boot-source,omitempty"`
	CpuConfig         *CpuConfig            `json:"cpu-config,omitempty"`
	Enclave           *EnclaveConfig        `json:"enclave,omitempty"`
	Logger            *Logger               `json:"logger,omitempty"`
	MachineConfig     *MachineConfiguration `json:"machine-config,omitempty"`
	Metrics           *Metrics              `json:"metrics,omitempty"`
	MemoryHotplug     *HotplugMemory        `json:"memory-hotplug,omitempty"`
	MmdsConfig        *MmdsConfig           `json:"mmds-config,omitempty"`
	NetworkInterfaces []NetworkInterface    `json:"network-interfaces,omitempty"`
	Pmem              []Pmem                `json:"pmem,omitempty"`
	Vsock             *Vsock                `json:"vsock,omitempty"`
	Entropy           *EntropyDevice        `json:"entropy,omitempty"`
	DevicePassthrough []DevicePassthrough   `json:"device-passthrough,omitempty"`
}

// GetVmConfig maps GET /vm/config.
func (c *Client) GetVmConfig() (*FullVmConfiguration, error) {
	var out FullVmConfiguration
	if err := c.GetJSON("/vm/config", &out); err != nil {
		return nil, err
	}
	return &out, nil
}
