package image

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// ImageConfig is the runtime config stored with an image.
type ImageConfig struct {
	Env         []string          `json:"Env,omitempty"`
	Cmd         []string          `json:"Cmd,omitempty"`
	Entrypoint  []string          `json:"Entrypoint,omitempty"`
	User        string            `json:"User,omitempty"`
	WorkingDir  string            `json:"WorkingDir,omitempty"`
	Exposed     []string          `json:"Exposed,omitempty"`
	StopSignal  string            `json:"StopSignal,omitempty"`
	Volumes     []string          `json:"Volumes,omitempty"`
	Healthcheck string            `json:"Healthcheck,omitempty"`
	Labels      map[string]string `json:"Labels,omitempty"`
	Policy      *ImagePolicy      `json:"Policy,omitempty"` // baked firewall/isolation policy
}

// HistoryStep is one build step and its size.
type HistoryStep struct {
	Step string `json:"Step"`
	Size int64  `json:"Size"`
}

// ImageSchemaVersion is the image.json schema version; absent = 0
// (pre-freeze records, read as-is), newer than supported is refused.
// See docs/COMPATIBILITY.md.
const ImageSchemaVersion = 1

// Image is one koto image on disk.
type Image struct {
	SchemaVersion   int           `json:"schema_version,omitempty"`
	Name            string        `json:"Name"` // repo/name, no registry
	Registry        string        `json:"Registry,omitempty"`
	Tag             string        `json:"Tag"`
	ID              string        `json:"ID"`
	Digest          string        `json:"Digest"`                    // sha256 of rootfs.squashfs or rootfs.ext4
	SourceDigest    string        `json:"SourceDigest,omitempty"`    // OCI manifest digest this image was pulled from
	GuestInitDigest string        `json:"GuestInitDigest,omitempty"` // sha256 of /koto-init baked into rootfs
	PolicyDigest    string        `json:"PolicyDigest,omitempty"`    // sha256(rootfs digest + canonical config/policy), tamper evidence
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
	if img.SchemaVersion > ImageSchemaVersion {
		return nil, errs.Fail(errs.ExitFailed, "image %s schema_version %d is newer than this koto understands (%d); upgrade koto", ref.String(), img.SchemaVersion, ImageSchemaVersion)
	}
	if err := VerifyPolicyDigest(&img); err != nil {
		return nil, errs.Fail(errs.ExitFailed, "%v", err)
	}
	return &img, nil
}

// imageIDHex reports whether s looks like an image ID: bare hex
// (short 12-char ID from `koto images -q`, or a longer prefix/full
// digest) or sha256:<hex>. Minimum 4 hex chars, like Docker prefixes.
func imageIDHex(s string) (string, bool) {
	h := strings.TrimPrefix(strings.ToLower(s), "sha256:")
	if len(h) < 4 || len(h) > 64 {
		return "", false
	}
	for _, c := range h {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return "", false
		}
	}
	return h, true
}

// ResolveImagesByID returns every tag whose image ID/digest matches
// the given ID prefix. ok=false means s is not ID-shaped. A prefix
// matching several distinct digests is an ambiguity error.
func ResolveImagesByID(s string) (imgs []*Image, ok bool, err error) {
	h, isID := imageIDHex(s)
	if !isID {
		return nil, false, nil
	}
	digests := map[string]bool{}
	for _, img := range ListImages() {
		digest := strings.TrimPrefix(strings.ToLower(img.Digest), "sha256:")
		id := strings.ToLower(img.ID)
		if id == "" {
			id = util.ShortDigest(digest)
		}
		if strings.HasPrefix(digest, h) || strings.HasPrefix(id, h) {
			imgs = append(imgs, img)
			digests[digest] = true
		}
	}
	if len(digests) > 1 {
		return nil, true, errs.Fail(errs.ExitFailed, "image ID %q is ambiguous: matches %d images, use a longer ID or name:tag", s, len(digests))
	}
	return imgs, true, nil
}

// ResolveImage accepts name or name:tag (default tag latest), checking local images first
// and falling back to images pulled under the configured default registry.
// It also accepts an image ID (short/full digest, as printed by
// `koto images -q`), like Docker.
func ResolveImage(s string) (*Image, error) {
	if strings.HasPrefix(strings.ToLower(s), "sha256:") {
		imgs, _, ierr := ResolveImagesByID(s)
		if ierr != nil {
			return nil, ierr
		}
		if len(imgs) > 0 {
			return imgs[0], nil
		}
		return nil, errs.NotFound("image", s)
	}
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
	// Name lookup failed: try image ID (koto images -q output).
	if imgs, isID, ierr := ResolveImagesByID(s); ierr != nil {
		return nil, ierr
	} else if isID && len(imgs) > 0 {
		return imgs[0], nil
	} else if isID {
		return nil, errs.NotFound("image", s)
	}
	return nil, errs.NotFound("image", ref.String())
}

// SaveImage writes image.json into the image folder. Before that it
// collapses a duplicate rootfs: when another image already stores the
// same digest, this image's rootfs becomes a hardlink to that single
// physical file and the duplicate bytes are dropped.
func SaveImage(img *Image) error {
	img.SchemaVersion = ImageSchemaVersion
	// Deny by default IN THE IMAGE ITSELF: every creation path
	// (firecracker.yml build, packer, OCI pull, convert, load) funnels
	// through SaveImage, so an image with no policy gets an
	// explicit deny policy stamped here — never a silent open
	// image, never a runtime-only default. Source labels carrying
	// a koto policy (OCI export of a koto image) are honoured.
	if img.Config.Policy == nil {
		if p := PolicyFromLabels(img.Config.Labels); p != nil {
			img.Config.Policy = p
		} else {
			img.Config.Policy = &ImagePolicy{
				Default: "deny", Jailer: true, Seccomp: "advanced",
				User: img.Config.User, RootfsFormat: img.RootfsFormat,
				Exposed: append([]string{}, img.Config.Exposed...),
			}
		}
	}
	mirrorPolicyLabels(img)
	if img.Config.Policy != nil {
		img.PolicyDigest = ComputePolicyDigest(img)
	}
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
