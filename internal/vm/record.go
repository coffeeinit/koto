// Package vm holds the microVM records, their paths, and the VM commands.
package vm

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yourorg/koto/internal/config"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/network"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
)

// VMMount is one volume or host folder attached to a VM.
type VMMount struct {
	Volume   string `json:"Volume,omitempty"`   // koto volume name
	HostPath string `json:"HostPath,omitempty"` // host folder, packed at start
	Dest     string `json:"Dest"`
	RO       bool   `json:"RO,omitempty"`
}

// TmpfsMount is a memory-backed folder inside the guest.
type TmpfsMount struct {
	Path      string `json:"Path"`
	SizeBytes int64  `json:"SizeBytes,omitempty"`
}

// KotoVM is the record of one microVM. The JSON names are part of the v1 contract.
type KotoVM struct {
	Name          string            `json:"Name"`
	Hostname      string            `json:"Hostname"`
	Image         string            `json:"Image"`
	State         string            `json:"State"` // created|running|paused|exited
	CPUs          int               `json:"CPUs"`
	MemoryMiB     int               `json:"MemoryMiB"`
	Env           []string          `json:"Env,omitempty"`
	Command       []string          `json:"Command,omitempty"`
	Labels        map[string]string `json:"Labels,omitempty"`
	Annotations   map[string]string `json:"Annotations,omitempty"`
	Kernel        string            `json:"Kernel,omitempty"`
	BootArgs      string            `json:"BootArgs,omitempty"`
	VsockPath     string            `json:"VsockPath,omitempty"`
	HealthCheck   string            `json:"HealthCheck,omitempty"`
	Protected     bool              `json:"Protected,omitempty"`
	Locked        bool              `json:"Locked,omitempty"`
	Preset        string            `json:"Preset,omitempty"`
	Ports         []network.PortMap `json:"Ports,omitempty"`
	Mounts        []VMMount         `json:"Mounts,omitempty"`
	Tmpfs         []TmpfsMount      `json:"Tmpfs,omitempty"`
	Network       string            `json:"Network"`
	IP            string            `json:"IP,omitempty"`
	MAC           string            `json:"MAC,omitempty"`
	Restart       string            `json:"Restart"`
	AutoRemove    bool              `json:"AutoRemove,omitempty"`
	PID           int               `json:"PID,omitempty"`   // supervisor pid
	FCPID         int               `json:"FCPID,omitempty"` // firecracker pid
	ExitCode      *int              `json:"ExitCode,omitempty"`
	StopRequested bool              `json:"StopRequested,omitempty"`
	CreatedAt     string            `json:"CreatedAt"`
	StartedAt     string            `json:"StartedAt,omitempty"`
	FinishedAt    string            `json:"FinishedAt,omitempty"`
}

// Dir returns the folder of one VM.
func Dir(name string) string { return state.StatePath("vms", name) }

// JSONPath returns the path of vm.json.
func JSONPath(name string) string { return filepath.Join(Dir(name), "vm.json") }

// ConsolePath returns the path of console.log.
func ConsolePath(name string) string { return filepath.Join(Dir(name), "console.log") }

// APIPath returns the Firecracker API socket path.
func APIPath(name string) string { return filepath.Join(Dir(name), "api.sock") }

// VsockPathOf returns the vsock socket path of a VM.
func VsockPathOf(v *KotoVM) string {
	if v.VsockPath != "" {
		return v.VsockPath
	}
	return filepath.Join(Dir(v.Name), "vsock.sock")
}

// ConfigDrive returns the path of the config drive image.
func ConfigDrive(name string) string { return filepath.Join(Dir(name), "config.ext4") }

// SupLogPath returns the path of the supervisor log.
func SupLogPath(name string) string { return filepath.Join(Dir(name), "supervisor.log") }

// SnapDir returns the folder of one snapshot.
func SnapDir(name, label string) string {
	return filepath.Join(Dir(name), "snapshots", label)
}

// ReadRecord reads vm.json without the state refresh. The supervisor uses it.
func ReadRecord(name string) (*KotoVM, error) {
	var v KotoVM
	if err := util.ReadJSON(JSONPath(name), &v); err != nil {
		return nil, errs.NotFound("vm", name)
	}
	return &v, nil
}

// Load reads a VM record and fixes the state when its supervisor has died.
func Load(name string) (*KotoVM, error) {
	if err := util.ValidName("vm", name); err != nil {
		return nil, err
	}
	v, err := ReadRecord(name)
	if err != nil {
		return nil, err
	}
	v.Refresh()
	return v, nil
}

// Refresh sets the state to exited when the supervisor process is gone.
func (v *KotoVM) Refresh() {
	if (v.State == "running" || v.State == "paused") && !util.PidAlive(v.PID) {
		v.State = "exited"
		v.FCPID = 0
		if v.ExitCode == nil {
			c := 137
			v.ExitCode = &c
		}
		if v.FinishedAt == "" {
			v.FinishedAt = util.NowStamp()
		}
		_ = Save(v)
	}
}

// Save writes vm.json.
func Save(v *KotoVM) error { return util.WriteJSON(JSONPath(v.Name), v) }

// List returns every VM record, sorted by name.
func List() []*KotoVM {
	var out []*KotoVM
	entries, _ := os.ReadDir(state.StatePath("vms"))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		var v KotoVM
		if util.ReadJSON(JSONPath(e.Name()), &v) == nil {
			v.Refresh()
			out = append(out, &v)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

// TapName returns the host tap device name for a VM (at most 15 characters).
func (v *KotoVM) TapName() string {
	n := v.Name
	if len(n) > 12 {
		n = n[:12]
	}
	return "kt-" + n
}

// PortsString lists the published ports for display.
func (v *KotoVM) PortsString() string {
	var ps []string
	for _, p := range v.Ports {
		ps = append(ps, p.String())
	}
	return strings.Join(ps, ", ")
}

// KernelPathFor returns the kernel that a VM boots: its own setting, or the host default.
func KernelPathFor(v *KotoVM) string {
	if v.Kernel != "" {
		return v.Kernel
	}
	return config.KernelPath()
}

// MacFor returns a stable MAC address for a VM name.
func MacFor(name string) string {
	h := sha256.Sum256([]byte("koto-mac:" + name))
	return fmt.Sprintf("AA:FC:00:%02X:%02X:%02X", h[0], h[1], h[2])
}

// VolumeAttachments returns the VMs that mount a volume.
func VolumeAttachments(name string) []*KotoVM {
	var out []*KotoVM
	for _, v := range List() {
		for _, m := range v.Mounts {
			if m.Volume == name {
				out = append(out, v)
				break
			}
		}
	}
	return out
}

// RestartableNames returns VMs whose restart policy should start them at host boot.
func RestartableNames() []string {
	var names []string
	for _, v := range List() {
		if v.Restart != "" && v.Restart != "no" && !v.StopRequested &&
			v.State != "running" && v.State != "paused" {
			names = append(names, v.Name)
		}
	}
	return names
}

// CleanupVM removes the host resources and the folder of a stopped VM.
func CleanupVM(v *KotoVM) {
	v.Ports = network.PortsDown(v.Ports)
	if v.Network != "none" {
		network.VMNetDown(v.TapName())
		if n, err := network.Load(v.Network); err == nil {
			n.Members = util.RemoveString(n.Members, v.Name)
			_ = network.Save(n)
		}
	}
	_ = os.RemoveAll(Dir(v.Name))
	state.EmitEvent("vm", v.Name, "rm", "")
}
