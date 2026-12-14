// Package volume holds the ext4 volume records, volume commands, and copy helpers.
// It does not import the vm package. VM data comes in through Hooks.
package volume

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
)

// Volume is one ext4 volume record.
type Volume struct {
	Name    string `json:"Name"`
	Size    int64  `json:"Size"`
	Created string `json:"Created"`
}

// VMStatus is the view of one VM that volume commands need.
type VMStatus struct {
	Name    string
	State   string
	Volumes []string // volume names this VM mounts
}

// Hooks gives volume commands the VM data and the VM actions they need.
type Hooks struct {
	// VMs returns every VM, sorted by name.
	VMs func() []VMStatus
	// Attach mounts a volume into a VM. The vm package does the record change.
	Attach func(volName, vmName, dest string, readOnly bool) error
	// Detach removes a volume mount from a VM.
	Detach func(volName, vmName string) error
}

// Path returns the ext4 image file of a volume.
func Path(name string) string { return state.StatePath("volumes", name+".ext4") }

func metaPath(name string) string { return state.StatePath("volumes", name+".json") }

// Load reads a volume record. When the metadata is missing, it uses the file size.
func Load(name string) (*Volume, error) {
	if err := util.ValidName("volume", name); err != nil {
		return nil, err
	}
	var vol Volume
	if err := util.ReadJSON(metaPath(name), &vol); err != nil {
		if !util.FileExists(Path(name)) {
			return nil, errs.NotFound("volume", name)
		}
		vol = Volume{Name: name}
		if st, err := os.Stat(Path(name)); err == nil {
			vol.Size = st.Size()
		}
	}
	return &vol, nil
}

// Save writes the metadata of a volume.
func Save(vol *Volume) error {
	return util.WriteJSON(metaPath(vol.Name), vol)
}

// Remove deletes the image file and the metadata of a volume.
func Remove(name string) error {
	if err := os.Remove(Path(name)); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Remove(metaPath(name)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// List returns every volume record, sorted by name.
func List() []*Volume {
	var out []*Volume
	entries, _ := os.ReadDir(state.StatePath("volumes"))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var vol Volume
		if util.ReadJSON(filepath.Join(state.StatePath("volumes"), e.Name()), &vol) == nil {
			out = append(out, &vol)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

// UsedBytes returns the disk blocks that the image file uses.
func UsedBytes(name string) int64 {
	var st syscall.Stat_t
	if err := syscall.Stat(Path(name), &st); err != nil {
		return 0
	}
	return st.Blocks * 512
}

// FreeBytes returns the free space in the filesystem, read with dumpe2fs.
func FreeBytes(name string) (int64, bool) {
	out, err := util.RunToolOut("dumpe2fs", "-h", Path(name))
	if err != nil {
		return 0, false
	}
	var free, bs int64
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "Free blocks":
			free = parseInt64(v)
		case "Block size":
			bs = parseInt64(v)
		}
	}
	if bs == 0 {
		return 0, false
	}
	return free * bs, true
}

// AttachedTo returns the VMs that mount a volume.
func AttachedTo(h Hooks, name string) []VMStatus {
	var out []VMStatus
	for _, v := range vmsOf(h) {
		for _, m := range v.Volumes {
			if m == name {
				out = append(out, v)
				break
			}
		}
	}
	return out
}

// running reports whether a VM is running or paused.
func running(v VMStatus) bool { return v.State == "running" || v.State == "paused" }

func vmsOf(h Hooks) []VMStatus {
	if h.VMs == nil {
		return nil
	}
	out := h.VMs()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
