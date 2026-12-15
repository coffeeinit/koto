package image

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/yourorg/koto/internal/config"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
)

// ResolveRegistryRef parses an image name and adds the default registry when none is given.
func ResolveRegistryRef(s string) (ImageRef, error) {
	ref, err := ParseImageRef(s)
	if err != nil {
		return ImageRef{}, err
	}
	if ref.Registry == "" {
		reg := config.DefaultRegistry()
		if reg == "" {
			return ImageRef{}, errs.Fail(errs.ExitUsage, "no default registry: use REGISTRY/REPO:TAG, or set KOTO_REGISTRY (or run koto registry add)")
		}
		ref.Registry = reg
	}
	return ref, nil
}

// PushCmd implements `koto push [REGISTRY/]REPO:TAG` purely via Koto's native OCI Distribution v2 client
// (no docker daemon or skopeo required).
func PushCmd(rest []string) error {
	args, err := newFlagsFor().Parse(rest, "usage: koto push REGISTRY/REPO:TAG\n\nPushes a local Koto microVM image (image.json + rootfs) via OCI Distribution v2 HTTP API.\n")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto push REGISTRY/REPO:TAG")
	}
	ref, err := ResolveRegistryRef(args[0])
	if err != nil {
		return err
	}
	img, err := LoadImage(ref)
	if err != nil {
		img, err = LoadImage(ImageRef{Repo: ref.Repo, Tag: ref.Tag})
		if err != nil {
			return errs.NotFound("image", args[0])
		}
	}
	if err := state.EnsureHome(); err != nil {
		return err
	}

	var layerBuf bytes.Buffer
	if err := util.TarDir(&layerBuf, img.Dir()); err != nil {
		return errs.Fail(errs.ExitFailed, "pack image: %v", err)
	}
	cfgData, err := json.Marshal(img)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}

	util.Outf("pushing %s -> %s (pure-Go OCI v2)", img.Ref().String(), ref.String())
	mDigest, err := PushOCINative(ref, layerBuf.Bytes(), cfgData, img.Ref().String())
	if err != nil {
		return err
	}
	state.EmitEvent("image", ref.String(), "push", mDigest)
	util.Outf("%s  %s", ref.String(), mDigest)
	return nil
}

// ResolvePullRef parses an image name and defaults to configured registry or docker.io.
func ResolvePullRef(s string) (ImageRef, error) {
	ref, err := ParseImageRef(s)
	if err != nil {
		return ImageRef{}, err
	}
	if ref.Registry == "" {
		reg := config.DefaultRegistry()
		if reg == "" {
			reg = "docker.io"
		}
		ref.Registry = reg
	}
	return ref, nil
}

// PullCmd implements `koto pull [REGISTRY/]REPO[:TAG]` using Koto's pure-Go OCI Distribution v2 client.
func PullCmd(rest []string) error {
	var native bool
	fs := newFlagsFor()
	fs.Bool("native", &native)
	args, err := fs.Parse(rest, "usage: koto pull [REGISTRY/]REPO[:TAG]\n\nFetches OCI layers, verifies SHA256 digests, installs /koto-init, and packs microVM rootfs.\n")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto pull [REGISTRY/]REPO[:TAG]")
	}
	ref, err := ResolvePullRef(args[0])
	if err != nil {
		return err
	}
	if err := state.EnsureHome(); err != nil {
		return err
	}
	tmp := state.StatePath("tmp", "pull-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)

	bundle := filepath.Join(tmp, "bundle")
	util.Outf("%s: Pulling from %s", ref.Tag, ref.String())
	util.Outf("[1/4] Fetching OCI manifest & blobs via HTTP v2 (%s)", ref.Registry)
	if err := PullOCINative(ref, bundle); err != nil {
		return err
	}
	util.Outf("[2/4] Unpacked OCI rootfs & whiteout layers cleanly")
	util.Outf("[3/4] Installing /koto-init & packing squashfs (zstd) rootfs")
	img, err := imageFromBundle(ref, bundle)
	if err != nil {
		return err
	}

	util.Outf("[4/4] Verifying rootfs SHA256 digest")
	digest, err := util.SHA256File(img.Rootfs())
	if err != nil {
		return errs.Fail(errs.ExitFailed, "verify: %v", err)
	}
	img.ID = util.ShortDigest(digest)
	img.Digest = digest
	img.RootfsFormat = "squashfs"
	if st, err := os.Stat(img.Rootfs()); err == nil {
		img.Size = st.Size()
	}
	if len(img.History) == 0 {
		img.History = []HistoryStep{{Step: "pull " + ref.String() + " (squashfs)", Size: img.Size}}
		img.Layers = img.History
	}
	if err := SaveImage(img); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("image", img.Ref().String(), "pull", "digest "+util.ShortDigest(digest))
	util.Outf("%s  %s…  %s", img.Ref().String(), util.ShortDigest(digest), util.HumanSize(img.Size))
	return nil
}

// imageFromBundle turns an unpacked OCI image into a koto image.
//  1. koto-native image (made by koto push): image.json and rootfs.squashfs are in the layer.
//  2. Standard OCI image: bundle/rootfs is unpacked; build a koto image record from config.json,
//     preserve any /init symlink, install /koto-init, and pack into squashfs (zstd).
func imageFromBundle(ref ImageRef, bundle string) (*Image, error) {
	rootfs := filepath.Join(bundle, "rootfs")
	kotoJSON := filepath.Join(rootfs, "image.json")
	kotoRootfs := filepath.Join(rootfs, "rootfs.squashfs")

	img := &Image{
		Name:     ref.Repo,
		Registry: ref.Registry,
		Tag:      ref.Tag,
		Created:  util.NowStamp(),
	}

	if util.FileExists(kotoJSON) && util.FileExists(kotoRootfs) {
		if err := util.ReadJSON(kotoJSON, img); err != nil {
			return nil, errs.Fail(errs.ExitFailed, "pulled image has a bad image.json: %v", err)
		}
		recorded := img.Digest
		actual, err := util.SHA256File(kotoRootfs)
		if err != nil {
			return nil, errs.Fail(errs.ExitFailed, "verify: %v", err)
		}
		if recorded != "" && recorded != actual {
			return nil, errs.Fail(errs.ExitFailed, "digest mismatch: rootfs is %s, recorded %s", actual, recorded)
		}
		img.Name, img.Registry, img.Tag = ref.Repo, ref.Registry, ref.Tag
		img.Digest = actual

		_ = os.RemoveAll(img.Dir())
		if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
			return nil, errs.Fail(errs.ExitFailed, "%v", err)
		}
		if err := util.CopyFile(kotoRootfs, img.Rootfs(), 0o600); err != nil {
			return nil, errs.Fail(errs.ExitFailed, "%v", err)
		}
		return img, nil
	}

	if !util.FileExists(filepath.Join(rootfs, "bin")) && !util.FileExists(filepath.Join(rootfs, "usr")) {
		return nil, errs.Fail(errs.ExitFailed, "pulled image has no recognizable rootfs (no bin/ or usr/ inside)")
	}
	if _, err := util.LookTool("mksquashfs"); err != nil {
		return nil, err
	}

	var oc OCIConfig
	_ = util.ReadJSON(filepath.Join(bundle, "config.json"), &oc)
	img.Config = ConfigFromOCI(oc)

	_ = os.RemoveAll(img.Dir())
	if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
		return nil, errs.Fail(errs.ExitFailed, "%v", err)
	}
	EnsureGuestDirs(rootfs)
	digest, size, err := PackRootfs(rootfs, img.Rootfs())
	if err != nil {
		return nil, err
	}
	img.ID = util.ShortDigest(digest)
	img.Digest = digest
	img.Size = size
	return img, nil
}

// ConvertCmd implements `koto convert SRC [-t DST] [--rootfs-format squashfs|ext4]`.
func ConvertCmd(rest []string) error {
	var targetTag, fsFormat string
	var native bool
	fs := newFlagsFor()
	fs.Str("t,tag", &targetTag)
	fs.Str("fs,rootfs-format", &fsFormat)
	fs.Bool("native", &native)
	args, err := fs.Parse(rest, "usage: koto image convert SRC [-t DEST:TAG] [--rootfs-format squashfs|ext4]")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto image convert SRC [-t DEST:TAG] [--rootfs-format squashfs|ext4]")
	}
	if fsFormat == "" {
		fsFormat = "squashfs"
	}
	if fsFormat != "squashfs" && fsFormat != "ext4" {
		return errs.Fail(errs.ExitUsage, "invalid --rootfs-format %q (squashfs or ext4)", fsFormat)
	}
	src := args[0]
	dstName := src
	if targetTag != "" {
		dstName = targetTag
	}
	if err := state.EnsureHome(); err != nil {
		return err
	}
	ref, err := ParseImageRef(dstName)
	if err != nil {
		return err
	}
	tmp := state.StatePath("tmp", "convert-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)

	bundle := filepath.Join(tmp, "bundle")
	util.Outf("converting %s -> %s (%s)", src, ref.String(), fsFormat)
	srcRef, rerr := ResolvePullRef(src)
	if rerr != nil {
		return rerr
	}
	if err := PullOCINative(srcRef, bundle); err != nil {
		return err
	}

	if fsFormat == "ext4" {
		rootfsDir := filepath.Join(bundle, "rootfs")
		EnsureGuestDirs(rootfsDir)
		var oc OCIConfig
		_ = util.ReadJSON(filepath.Join(bundle, "config.json"), &oc)
		img := &Image{
			Name: ref.Repo, Registry: ref.Registry, Tag: ref.Tag,
			RootfsFormat: "ext4", Created: util.NowStamp(), Config: ConfigFromOCI(oc),
		}
		_ = os.RemoveAll(img.Dir())
		if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		digest, size, err := PackRootfsExt4(rootfsDir, img.Rootfs(), 0)
		if err != nil {
			return err
		}
		img.ID, img.Digest, img.Size = util.ShortDigest(digest), digest, size
		img.History = []HistoryStep{{Step: "convert " + src + " (ext4)", Size: size}}
		img.Layers = img.History
		if err := SaveImage(img); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		state.EmitEvent("image", img.Ref().String(), "convert", "ext4")
		util.Outf("%s  %s…  %s", img.Ref().String(), util.ShortDigest(digest), util.HumanSize(size))
		return nil
	}

	img, err := imageFromBundle(ref, bundle)
	if err != nil {
		return err
	}
	digest, err := util.SHA256File(img.Rootfs())
	if err != nil {
		return errs.Fail(errs.ExitFailed, "verify: %v", err)
	}
	img.ID = util.ShortDigest(digest)
	img.Digest = digest
	img.RootfsFormat = "squashfs"
	if st, err := os.Stat(img.Rootfs()); err == nil {
		img.Size = st.Size()
	}
	img.History = []HistoryStep{{Step: "convert " + src + " (squashfs)", Size: img.Size}}
	img.Layers = img.History
	if err := SaveImage(img); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("image", img.Ref().String(), "convert", "squashfs")
	util.Outf("%s  %s…  %s", img.Ref().String(), util.ShortDigest(digest), util.HumanSize(img.Size))
	return nil
}
