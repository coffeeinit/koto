// Package volume holds the ext4, squashfs, and raw volume records, volume commands, and copy helpers.
// It does not import the vm package. VM data comes in through Hooks.
package volume

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Volume is one volume record.
type Volume struct {
	ID       string `json:"ID,omitempty"`
	Name     string `json:"Name"`
	Format   string `json:"Format,omitempty"` // ext4 | squashfs | raw (default ext4)
	Label    string `json:"Label,omitempty"`
	Seed     string `json:"Seed,omitempty"`
	ReadOnly bool   `json:"ReadOnly,omitempty"`
	Size     int64  `json:"Size"`
	Created  string `json:"Created"`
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

// Path returns the host backing file path for a volume, checking stored format if present.
func Path(name string) string {
	var vol Volume
	if util.ReadJSON(metaPath(name), &vol) == nil && vol.Format != "" {
		return PathFor(name, vol.Format)
	}
	for _, ext := range []string{"ext4", "squashfs", "raw"} {
		p := state.StatePath("volumes", name+"."+ext)
		if util.FileExists(p) {
			return p
		}
	}
	return state.StatePath("volumes", name+".ext4")
}

// PathFor returns the host backing file path for a specific volume format.
func PathFor(name, format string) string {
	switch strings.ToLower(format) {
	case "squashfs":
		return state.StatePath("volumes", name+".squashfs")
	case "raw":
		return state.StatePath("volumes", name+".raw")
	default:
		return state.StatePath("volumes", name+".ext4")
	}
}

// EffectiveFormat returns the volume format ("ext4" when unset).
func (v *Volume) EffectiveFormat() string {
	if v == nil || v.Format == "" {
		return "ext4"
	}
	return strings.ToLower(v.Format)
}

func metaPath(name string) string { return state.StatePath("volumes", name+".json") }

// Load reads a volume record by canonical name or unique ID
// prefix. An exact name always wins over a prefix match; an
// ambiguous prefix is an error naming every candidate. Callers
// must use the returned Name (canonical), never the raw reference.
// When the metadata is missing, it uses the file size.
func Load(name string) (*Volume, error) {
	if err := util.ValidName("volume", name); err != nil {
		return nil, err
	}
	var vol Volume
	if err := util.ReadJSON(metaPath(name), &vol); err == nil {
		vol.Name = name // the file name is canonical, not a stale field
		if vol.Format == "" {
			vol.Format = "ext4"
		}
		return &vol, nil
	}
	// Exact backing file without metadata beats a prefix match on
	// some other volume's ID.
	if p := Path(name); util.FileExists(p) {
		vol = Volume{Name: name}
		switch {
		case strings.HasSuffix(p, ".squashfs"):
			vol.Format = "squashfs"
			vol.ReadOnly = true
		case strings.HasSuffix(p, ".raw"):
			vol.Format = "raw"
		default:
			vol.Format = "ext4"
		}
		if st, err := os.Stat(p); err == nil {
			vol.Size = st.Size()
		}
		return &vol, nil
	}
	byName := map[string]*Volume{}
	var refs []util.IDRef
	for _, cand := range List() {
		byName[cand.Name] = cand
		refs = append(refs, util.IDRef{Name: cand.Name, ID: cand.ID})
	}
	match, found, err := util.ResolveID("volume", name, refs)
	if err != nil {
		return nil, err
	}
	if found {
		return byName[match.Name], nil
	}
	return nil, errs.NotFound("volume", name)
}

// Save writes the metadata of a volume.
func Save(vol *Volume) error {
	if vol.ID == "" {
		vol.ID = util.NewID()
	}
	return util.WriteJSON(metaPath(vol.Name), vol)
}

// Remove deletes the image file and the metadata of a volume.
func Remove(name string) error {
	for _, ext := range []string{"ext4", "squashfs", "raw"} {
		if err := os.Remove(PathFor(name, ext)); err != nil && !os.IsNotExist(err) {
			return err
		}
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
			vol.Name = strings.TrimSuffix(e.Name(), ".json")
			if vol.ID == "" {
				_ = Save(&vol)
			}
			if vol.Format == "" {
				vol.Format = "ext4"
			}
			out = append(out, &vol)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

// UsedBytes returns the disk blocks that the image file uses.
func UsedBytes(name string) int64 {
	if vol, err := Load(name); err == nil {
		name = vol.Name
	}
	var st syscall.Stat_t
	if err := syscall.Stat(Path(name), &st); err != nil {
		return 0
	}
	return st.Blocks * 512
}

// FreeBytes returns the free space in the filesystem, read with dumpe2fs.
func FreeBytes(name string) (int64, bool) {
	vol, err := Load(name)
	if err != nil {
		return 0, false
	}
	if vol.EffectiveFormat() != "ext4" {
		return 0, true
	}
	out, err := util.RunToolOut("dumpe2fs", "-h", Path(vol.Name))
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

// running reports whether a VM is starting, running or paused (holds its volumes).
func running(v VMStatus) bool {
	return v.State == "starting" || v.State == "running" || v.State == "paused"
}

func vmsOf(h Hooks) []VMStatus {
	if h.VMs == nil {
		return nil
	}
	out := h.VMs()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
