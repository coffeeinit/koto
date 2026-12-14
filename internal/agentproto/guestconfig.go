package agentproto

// GuestMount is one mount that the guest init performs at boot.
type GuestMount struct {
	Device    string `json:"Device"` // /dev/vdc... or "tmpfs"
	Path      string `json:"Path"`
	RO        bool   `json:"RO,omitempty"`
	FSType    string `json:"FSType"` // ext4 | tmpfs
	SizeBytes int64  `json:"SizeBytes,omitempty"`
}

// GuestConfig is the koto.json file on the config drive. The guest init reads it at boot.
type GuestConfig struct {
	Hostname   string       `json:"Hostname"`
	Command    []string     `json:"Command"`
	User       string       `json:"User,omitempty"`
	WorkingDir string       `json:"WorkingDir,omitempty"`
	Env        []string     `json:"Env,omitempty"`
	Mounts     []GuestMount `json:"Mounts,omitempty"`
	DNS        []string     `json:"DNS,omitempty"`
	StopSignal string       `json:"StopSignal,omitempty"`
}

// Vsock constants shared by the host and the guest.
const (
	AgentVsockPort = 5000
	GuestCID       = 3
)
