package image

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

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
			return ImageRef{}, errs.Fail(errs.ExitUsage, "no default registry: use REGISTRY/REPO:TAG, or set KOTO_REGISTRY (koto config set is not built yet)")
		}
		ref.Registry = reg
	}
	return ref, nil
}

func ociBlob(dir, digest string) string {
	return filepath.Join(dir, "blobs", "sha256", trimSHA(digest))
}

func trimSHA(d string) string {
	const p = "sha256:"
	if len(d) >= len(p) && d[:len(p)] == p {
		return d[len(p):]
	}
	return d
}

func writeOCIBlob(dir string, data []byte) (string, int64) {
	sum := sha256.Sum256(data)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	p := ociBlob(dir, digest)
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	_ = os.WriteFile(p, data, 0o600)
	return digest, int64(len(data))
}

// PushCmd implements koto push REGISTRY/REPO:TAG.
// The image travels as an OCI image with one layer: image.json plus rootfs.squashfs.
func PushCmd(rest []string) error {
	args, err := newFlagsFor().Parse(rest, "usage: koto push REGISTRY/REPO:TAG\n\nThere is no default registry. Set one in the name, KOTO_REGISTRY, or koto config.\n")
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
		// try without the registry part (local name)
		img, err = LoadImage(ImageRef{Repo: ref.Repo, Tag: ref.Tag})
		if err != nil {
			return errs.NotFound("image", args[0])
		}
	}
	if _, err := util.LookTool("skopeo"); err != nil {
		return err
	}
	if err := state.EnsureHome(); err != nil {
		return err
	}
	tmp := state.StatePath("tmp", "push-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)

	// one tar layer with image.json + rootfs.squashfs
	var layerBuf bytes.Buffer
	if err := util.TarDir(&layerBuf, img.Dir()); err != nil {
		return errs.Fail(errs.ExitFailed, "pack image: %v", err)
	}
	layerDigest, layerSize := writeOCIBlob(tmp, layerBuf.Bytes())
	cfgData, err := json.Marshal(img)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	cfgDigest, cfgSize := writeOCIBlob(tmp, cfgData)
	manifest := map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config": map[string]any{
			"mediaType": "application/vnd.oci.image.config.v1+json",
			"digest":    cfgDigest, "size": cfgSize,
		},
		"layers": []any{map[string]any{
			"mediaType": "application/vnd.oci.image.layer.v1.tar",
			"digest":    layerDigest, "size": layerSize,
		}},
		"annotations": map[string]string{"org.koto.image": img.Ref().String()},
	}
	mData, _ := json.Marshal(manifest)
	mDigest, mSize := writeOCIBlob(tmp, mData)
	index := map[string]any{
		"schemaVersion": 2,
		"manifests": []any{map[string]any{
			"mediaType": "application/vnd.oci.image.manifest.v1+json",
			"digest":    mDigest, "size": mSize,
			"annotations": map[string]string{"org.opencontainers.image.ref.name": ref.Tag},
		}},
	}
	iData, _ := json.Marshal(index)
	_ = os.WriteFile(filepath.Join(tmp, "index.json"), iData, 0o600)
	_ = os.WriteFile(filepath.Join(tmp, "oci-layout"), []byte(`{"imageLayoutVersion":"1.0.0"}`), 0o600)

	sargs := []string{"copy"}
	if u, t, ok := state.RegistryCreds(ref.Registry); ok {
		sargs = append(sargs, "--dest-creds", u+":"+t)
	}
	sargs = append(sargs, "oci:"+tmp+":"+ref.Tag, "docker://"+ref.String())
	if err := util.RunTool("skopeo", sargs...); err != nil {
		return err
	}
	state.EmitEvent("image", ref.String(), "push", "")
	util.Outf("%s  %s", ref.String(), mDigest)
	return nil
}

// PullCmd implements koto pull REGISTRY/REPO:TAG.
func PullCmd(rest []string) error {
	args, err := newFlagsFor().Parse(rest, "usage: koto pull REGISTRY/REPO:TAG\n\nFetches and verifies digests.\n")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto pull REGISTRY/REPO:TAG")
	}
	ref, err := ResolveRegistryRef(args[0])
	if err != nil {
		return err
	}
	for _, tool := range []string{"skopeo", "umoci"} {
		if _, err := util.LookTool(tool); err != nil {
			return err
		}
	}
	if err := state.EnsureHome(); err != nil {
		return err
	}
	tmp := state.StatePath("tmp", "pull-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)
	util.Outf("pulling %s", ref.String())

	sargs := []string{"copy"}
	if u, t, ok := state.RegistryCreds(ref.Registry); ok {
		sargs = append(sargs, "--src-creds", u+":"+t)
	}
	sargs = append(sargs, "docker://"+ref.String(), "oci:"+tmp+":pull")
	if err := util.RunTool("skopeo", sargs...); err != nil {
		return err
	}

	// umoci handles gzip/zstd layers, whiteouts and multi-layer ordering.
	bundle := filepath.Join(tmp, "bundle")
	if err := util.RunTool("umoci", "unpack", "--image", tmp+":pull", bundle); err != nil {
		return err
	}

	img, err := imageFromBundle(ref, bundle)
	if err != nil {
		return err
	}

	digest, err := util.SHA256File(img.Rootfs())
	if err != nil {
		return errs.Fail(errs.ExitFailed, "verify: %v", err)
	}
	img.Digest = digest
	if st, err := os.Stat(img.Rootfs()); err == nil {
		img.Size = st.Size()
	}
	if err := SaveImage(img); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("image", img.Ref().String(), "pull", "digest "+util.ShortDigest(digest))
	util.Outf("%s  %s…  %s", img.Ref().String(), util.ShortDigest(digest), util.HumanSize(img.Size))
	return nil
}

// imageFromBundle turns an unpacked OCI image into a koto image.
//
// Two cases, decided by what umoci produced in bundle/rootfs:
//  1. koto-native image (made by koto push): image.json and rootfs.squashfs are in the layer.
//  2. Standard OCI/Docker image: bundle/rootfs is a full rootfs. Build a koto image record
//     from bundle/config.json, add /koto-init, and pack the rootfs into squashfs (zstd).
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

	// Case 1: koto-native image.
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

	// Case 2: standard OCI/Docker image.
	if !util.FileExists(filepath.Join(rootfs, "bin")) && !util.FileExists(filepath.Join(rootfs, "usr")) {
		return nil, errs.Fail(errs.ExitFailed, "pulled image has no recognizable rootfs (no bin/ or usr/ inside)")
	}
	if _, err := util.LookTool("mksquashfs"); err != nil {
		return nil, err
	}

	var ociCfg struct {
		Config struct {
			Env          []string            `json:"Env"`
			Entrypoint   []string            `json:"Entrypoint"`
			Cmd          []string            `json:"Cmd"`
			WorkingDir   string              `json:"WorkingDir"`
			User         string              `json:"User"`
			Labels       map[string]string   `json:"Labels"`
			ExposedPorts map[string]struct{} `json:"ExposedPorts"`
			StopSignal   string              `json:"StopSignal"`
		} `json:"config"`
	}
	_ = util.ReadJSON(filepath.Join(bundle, "config.json"), &ociCfg)

	img.Config = ImageConfig{
		Env:        ociCfg.Config.Env,
		Entrypoint: ociCfg.Config.Entrypoint,
		Cmd:        ociCfg.Config.Cmd,
		User:       ociCfg.Config.User,
		WorkingDir: ociCfg.Config.WorkingDir,
		Labels:     ociCfg.Config.Labels,
		StopSignal: ociCfg.Config.StopSignal,
	}
	for p := range ociCfg.Config.ExposedPorts {
		img.Config.Exposed = append(img.Config.Exposed, p)
	}
	sortStrings(img.Config.Exposed)

	_ = os.RemoveAll(img.Dir())
	if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
		return nil, errs.Fail(errs.ExitFailed, "%v", err)
	}

	// The guest needs /koto-init at the rootfs so it can boot as PID 1.
	if err := util.CopyFile(util.SelfPath(), filepath.Join(rootfs, "koto-init"), 0o755); err != nil {
		return nil, errs.Fail(errs.ExitFailed, "install koto-init: %v", err)
	}

	tmpSq := filepath.Join(bundle, "rootfs.squashfs.tmp")
	if err := util.RunTool("mksquashfs", rootfs, tmpSq, "-comp", "zstd", "-noappend", "-no-progress"); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpSq, img.Rootfs()); err != nil {
		// tmp and state paths may be on different filesystems.
		if err := util.CopyFile(tmpSq, img.Rootfs(), 0o600); err != nil {
			return nil, errs.Fail(errs.ExitFailed, "%v", err)
		}
	}
	return img, nil
}

// sortStrings sorts in place. It is a small wrapper so this file does not import sort twice.
func sortStrings(s []string) { sort.Strings(s) }
