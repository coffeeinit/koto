// Package agentproto holds the JSON messages between the host and the guest agent.
// The guest binary imports this package. It must not import the engine packages.
package agentproto

// Msg is one message on the vsock stream. Field names are part of the protocol.
type Msg struct {
	Op      string   `json:"Op,omitempty"`
	Argv    []string `json:"Argv,omitempty"`
	Env     []string `json:"Env,omitempty"`
	Dir     string   `json:"Dir,omitempty"`
	Path    string   `json:"Path,omitempty"`
	Signal  string   `json:"Signal,omitempty"`
	Type    string   `json:"Type,omitempty"`
	Data    string   `json:"Data,omitempty"` // base64
	Code    int      `json:"Code,omitempty"`
	Message string   `json:"Message,omitempty"`
	Stats   *Stats   `json:"Stats,omitempty"`
	Stdin   bool     `json:"Stdin,omitempty"`
	TTY     bool     `json:"TTY,omitempty"`
	User    string   `json:"User,omitempty"`
	Rows    int      `json:"Rows,omitempty"`
	Cols    int      `json:"Cols,omitempty"`
	Procs   []Proc   `json:"Procs,omitempty"`
}

// Stats is one resource sample from the guest.
type Stats struct {
	CPUPercent float64 `json:"CPUPercent"`
	MemUsed    uint64  `json:"MemUsed"`
	MemTotal   uint64  `json:"MemTotal"`
	DiskRead   uint64  `json:"DiskRead"`
	DiskWrite  uint64  `json:"DiskWrite"`
	NetRX      uint64  `json:"NetRX"`
	NetTX      uint64  `json:"NetTX"`
	// Expanded sample (additive; older guest inits omit these).
	CPUUserPercent   float64 `json:"CPUUserPercent,omitempty"`
	CPUSystemPercent float64 `json:"CPUSystemPercent,omitempty"`
	CPUIdlePercent   float64 `json:"CPUIdlePercent,omitempty"`
	CPUIOWaitPercent float64 `json:"CPUIOWaitPercent,omitempty"`
	MemAvailable     uint64  `json:"MemAvailable,omitempty"`
	MemFree          uint64  `json:"MemFree,omitempty"`
	MemBuffers       uint64  `json:"MemBuffers,omitempty"`
	MemCached        uint64  `json:"MemCached,omitempty"`
	SwapTotal        uint64  `json:"SwapTotal,omitempty"`
	SwapFree         uint64  `json:"SwapFree,omitempty"`
	Load1            float64 `json:"Load1,omitempty"`
	Load5            float64 `json:"Load5,omitempty"`
	Load15           float64 `json:"Load15,omitempty"`
	UptimeSeconds    float64 `json:"UptimeSeconds,omitempty"`
	ProcsRunning     uint64  `json:"ProcsRunning,omitempty"`
	ProcsTotal       uint64  `json:"ProcsTotal,omitempty"`
	NetRXPackets     uint64  `json:"NetRXPackets,omitempty"`
	NetTXPackets     uint64  `json:"NetTXPackets,omitempty"`
	NetRXErrors      uint64  `json:"NetRXErrors,omitempty"`
	NetTXErrors      uint64  `json:"NetTXErrors,omitempty"`
	NetRXDrops       uint64  `json:"NetRXDrops,omitempty"`
	NetTXDrops       uint64  `json:"NetTXDrops,omitempty"`
	DiskReadOps      uint64  `json:"DiskReadOps,omitempty"`
	DiskWriteOps     uint64  `json:"DiskWriteOps,omitempty"`
	RootFSTotal      uint64  `json:"RootFSTotal,omitempty"`
	RootFSUsed       uint64  `json:"RootFSUsed,omitempty"`
	RootFSAvail      uint64  `json:"RootFSAvail,omitempty"`
}

// Proc is one process in the guest.
type Proc struct {
	PID     int    `json:"PID"`
	PPID    int    `json:"PPID"`
	User    string `json:"User"`
	Time    string `json:"Time"`
	Command string `json:"Command"`
}
