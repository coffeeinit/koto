// Package snapshot holds the Firecracker v1.19.0 snapshots: create, list, inspect,
// restore, export, import, prune and remove. It does not import the vm package.
// The VM data and the network start come in through Hooks.
package snapshot

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Meta is the snapshot.json record of one snapshot.
type Meta struct {
	ID        string `json:"ID,omitempty"`
	VM        string `json:"VM,omitempty"`
	Label     string `json:"Label"`
	Type      string `json:"Type,omitempty"` // Full|Diff
	Created   string `json:"Created"`
	Image     string `json:"Image"`
	CPUs      int    `json:"CPUs"`
	MemoryMiB int    `json:"MemoryMiB"`
	Size      int64  `json:"Size"`
	// FirecrackerVersion is the pinned runtime the snapshot was taken with;
	// SnapshotVersion is its snapshot format (13.0.0 for Firecracker 1.19).
	FirecrackerVersion string `json:"FirecrackerVersion,omitempty"`
	SnapshotVersion    string `json:"SnapshotVersion,omitempty"`
}

// SnapshotFormatVersion is the Firecracker 1.19 snapshot format version.
const SnapshotFormatVersion = "13.0.0"

// VMInfo is the view of one VM that snapshot commands need.
type VMInfo struct {
	Name      string
	State     string
	Image     string
	CPUs      int
	MemoryMiB int
	Network   string
	IP        string
	// Passthrough is the count of attached device-passthrough devices;
	// Firecracker cannot snapshot a VM with one attached.
	Passthrough int
	// TrackDirtyPages mirrors machine-config track_dirty_pages;
	// diff snapshots require it. When the hook does not populate it,
	// create falls back to the vm.json record / live GET /vm/config.
	TrackDirtyPages bool
}

// Hooks gives snapshot commands the VM data and the VM actions they need.
type Hooks struct {
	// Load returns one VM record, or an error when it does not exist.
	Load func(name string) (*VMInfo, error)
	// Names returns the names of every VM.
	Names func() []string
	// PrepareRestore sets up the host network of a stopped VM before its supervisor starts.
	PrepareRestore func(name string) error
}

func vmDir(name string) string { return state.StatePath("vms", name) }

func snapDir(name, label string) string {
	return filepath.Join(vmDir(name), "snapshots", label)
}

func apiSock(name string) string { return filepath.Join(vmDir(name), "api.sock") }

func supLog(name string) string { return filepath.Join(vmDir(name), "supervisor.log") }

func restoreOptsPath(name string) string { return filepath.Join(vmDir(name), "restore-opts.json") }

func (h Hooks) names() []string {
	if h.Names == nil {
		return nil
	}
	return h.Names()
}

// listFor returns the snapshots of one VM.
func listFor(name string) []Meta {
	var out []Meta
	entries, _ := readDirNames(filepath.Join(vmDir(name), "snapshots"))
	for _, e := range entries {
		var m Meta
		if readMeta(filepath.Join(snapDir(name, e), "snapshot.json"), &m) == nil {
			if m.ID == "" {
				m.ID = util.NewID()
				_ = util.WriteJSON(filepath.Join(snapDir(name, e), "snapshot.json"), &m)
			}
			if m.VM == "" {
				m.VM = name
			}
			out = append(out, m)
		}
	}
	return out
}

// vhostDriveCount counts vhost-user (socket) drives on the VM record.
// The snapshot package does not import vm (Hooks carry the VM view and
// have no mount list), so it reads the record file directly, the same
// way the jailer cleanup reads vm.json for state.
func vhostDriveCount(vmName string) int {
	data, err := os.ReadFile(filepath.Join(vmDir(vmName), "vm.json"))
	if err != nil {
		return 0
	}
	var rec struct {
		Mounts []struct {
			Socket string `json:"Socket"`
		} `json:"Mounts"`
	}
	if json.Unmarshal(data, &rec) != nil {
		return 0
	}
	n := 0
	for _, m := range rec.Mounts {
		if m.Socket != "" {
			n++
		}
	}
	return n
}
