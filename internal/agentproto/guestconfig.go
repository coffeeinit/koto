package agentproto

// GuestMount is one mount that the guest init performs at boot.
type GuestMount struct {
	Device    string `json:"Device"` // /dev/vdc... or "tmpfs"
	Path      string `json:"Path"`
	RO        bool   `json:"RO,omitempty"`
	FSType    string `json:"FSType"` // ext4 | squashfs | tmpfs
	SizeBytes int64  `json:"SizeBytes,omitempty"`
	Mode      string `json:"Mode,omitempty"` // octal mode for tmpfs (e.g. "1777", "0755")
}

// GuestConfig is the koto.json file on the config drive. The guest init reads it at boot.
type GuestConfig struct {
	Hostname     string       `json:"Hostname"`
	Command      []string     `json:"Command"`
	User         string       `json:"User,omitempty"`
	WorkingDir   string       `json:"WorkingDir,omitempty"`
	Env          []string     `json:"Env,omitempty"`
	Mounts       []GuestMount `json:"Mounts,omitempty"`
	DNS          []string     `json:"DNS,omitempty"`
	StopSignal   string       `json:"StopSignal,omitempty"`
	RootfsFormat string       `json:"RootfsFormat,omitempty"` // squashfs | ext4
	// WritableOverlayDevice is an ext4 volume device holding the overlay
	// upper/work dirs for persistent writes on a squashfs root.
	WritableOverlayDevice string `json:"WritableOverlayDevice,omitempty"`
	// KeepAlive: VM stays up (agent serving exec) after workload exits,
	// until koto stop. MicroVM semantics, not container semantics:
	// alpine /bin/sh exiting must not kill the VM.
	KeepAlive  bool             `json:"KeepAlive,omitempty"`
	Interfaces []GuestInterface `json:"Interfaces,omitempty"`
}

// GuestInterface is a secondary NIC (eth1+) configured by guest init.
type GuestInterface struct {
	Name   string `json:"Name"`
	IP     string `json:"IP"`
	Prefix int    `json:"Prefix"`
}

// Vsock constants shared by the host and the guest.
const (
	AgentVsockPort = 5000
	GuestCID       = 3
)
