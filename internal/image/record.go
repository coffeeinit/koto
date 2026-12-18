package image

import (
	"io/fs"
	"path/filepath"
	"sort"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// ImageConfig is the runtime config stored with an image.
type ImageConfig struct {
	Env        []string          `json:"Env,omitempty"`
	Cmd        []string          `json:"Cmd,omitempty"`
	Entrypoint []string          `json:"Entrypoint,omitempty"`
	User       string            `json:"User,omitempty"`
	WorkingDir string            `json:"WorkingDir,omitempty"`
	Exposed    []string          `json:"Exposed,omitempty"`
	StopSignal string            `json:"StopSignal,omitempty"`
	Volumes    []string          `json:"Volumes,omitempty"`
	Labels     map[string]string `json:"Labels,omitempty"`
}

// HistoryStep is one build step and its size.
type HistoryStep struct {
	Step string `json:"Step"`
	Size int64  `json:"Size"`
}

// Image is one koto image on disk.
type Image struct {
	Name            string        `json:"Name"` // repo/name, no registry
	Registry        string        `json:"Registry,omitempty"`
	Tag             string        `json:"Tag"`
	ID              string        `json:"ID"`
	Digest          string        `json:"Digest"`                    // sha256 of rootfs.squashfs or rootfs.ext4
	SourceDigest    string        `json:"SourceDigest,omitempty"`    // OCI manifest digest this image was pulled from
	GuestInitDigest string        `json:"GuestInitDigest,omitempty"` // sha256 of /koto-init baked into rootfs
	Size            int64         `json:"Size"`
	Kernel          string        `json:"Kernel,omitempty"`       // paired vmlinux path or named kernel
	RootfsFormat    string        `json:"RootfsFormat,omitempty"` // squashfs or ext4
	Created         string        `json:"Created"`
	Config          ImageConfig   `json:"Config"`
	History         []HistoryStep `json:"History,omitempty"`
	Layers          []HistoryStep `json:"Layers,omitempty"`
}

// Ref returns the image name as an ImageRef.
func (i *Image) Ref() ImageRef {
	return ImageRef{Registry: i.Registry, Repo: i.Name, Tag: i.Tag}
}

// Dir returns the folder that holds image.json and rootfs.squashfs.
func (i *Image) Dir() string {
	return state.StatePath("images", i.Ref().DirKey(), i.Tag)
}

// Rootfs returns the path of the root filesystem (rootfs.squashfs or rootfs.ext4).
func (i *Image) Rootfs() string {
	if i.RootfsFormat == "ext4" {
		return filepath.Join(i.Dir(), "rootfs.ext4")
	}
	return filepath.Join(i.Dir(), "rootfs.squashfs")
}

// LoadImage reads an image record by reference.
func LoadImage(ref ImageRef) (*Image, error) {
	var img Image
	if err := util.ReadJSON(filepath.Join(state.StatePath("images", ref.DirKey(), ref.Tag), "image.json"), &img); err != nil {
		return nil, errs.NotFound("image", ref.String())
	}
	return &img, nil
}

// ResolveImage accepts name or name:tag (default tag latest), checking local images first
// and falling back to images pulled under the configured default registry.
func ResolveImage(s string) (*Image, error) {
	ref, err := ParseImageRef(s)
	if err != nil {
		return nil, err
	}
	if img, lerr := LoadImage(ref); lerr == nil {
		return img, nil
	}
	if ref.Registry == "" {
		if pullRef, perr := ResolvePullRef(s); perr == nil && pullRef != ref {
			if img, lerr := LoadImage(pullRef); lerr == nil {
				return img, nil
			}
		}
		// Fall back to any local image with same repo:tag (e.g.
		// pulled as docker.io/alpine while a default registry is
		// configured): local lookup must never depend on registry
		// config. Prefer docker.io, then local, then first match.
		var fallback *Image
		for _, img := range ListImages() {
			if img.Name == ref.Repo && img.Tag == ref.Tag {
				if img.Registry == "docker.io" || img.Registry == "" {
					return img, nil
				}
				if fallback == nil {
					fallback = img
				}
			}
		}
		if fallback != nil {
			return fallback, nil
		}
	}
	return nil, errs.NotFound("image", ref.String())
}

// SaveImage writes image.json into the image folder. Before that it
// collapses a duplicate rootfs: when another image already stores the
// same digest, this image's rootfs becomes a hardlink to that single
// physical file and the duplicate bytes are dropped.
func SaveImage(img *Image) error {
	if img.Digest != "" && util.FileExists(img.Rootfs()) {
		for _, other := range ListImages() {
			if other.Digest == img.Digest && other.Dir() != img.Dir() && util.FileExists(other.Rootfs()) {
				if !util.SameFile(other.Rootfs(), img.Rootfs()) {
					_ = util.LinkOrClone(other.Rootfs(), img.Rootfs(), 0o600)
				}
				break
			}
		}
	}
	return util.WriteJSON(filepath.Join(img.Dir(), "image.json"), img)
}

// ListImages returns every image record, sorted by name.
func ListImages() []*Image {
	var out []*Image
	root := state.StatePath("images")
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "image.json" {
			return nil
		}
		var img Image
		if util.ReadJSON(p, &img) == nil {
			out = append(out, &img)
		}
		return nil
	})
	sort.Slice(out, func(a, b int) bool { return out[a].Ref().String() < out[b].Ref().String() })
	return out
}

// StoreRootfs puts src as img's single rootfs file. If an identical
// rootfs (same digest) is already stored for another image, the new
// image hardlinks to that one physical file instead of duplicating
// it; otherwise it reflink/sparse-clones. Layers are never stored
// per-VM: VMs reference the image rootfs read-only.
func StoreRootfs(src string, img *Image) error {
	if img.Digest != "" {
		for _, other := range ListImages() {
			if other.Digest == img.Digest && other.Dir() != img.Dir() && util.FileExists(other.Rootfs()) {
				return util.LinkOrClone(other.Rootfs(), img.Rootfs(), 0o600)
			}
		}
	}
	return util.CloneFile(src, img.Rootfs(), 0o600)
}

// SharedBytes returns rootfs bytes shared with another image name
// (hardlinked: charged once on disk, however many tags point at it).
func (i *Image) SharedBytes() int64 {
	if util.LinkCount(i.Rootfs()) > 1 {
		return util.AllocatedBytes(i.Rootfs())
	}
	return 0
}
