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
}

// Proc is one process in the guest.
type Proc struct {
	PID     int    `json:"PID"`
	PPID    int    `json:"PPID"`
	User    string `json:"User"`
	Time    string `json:"Time"`
	Command string `json:"Command"`
}
