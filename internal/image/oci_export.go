package image

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Standard OCI export (pre-freeze major, v1.0): a koto image can leave
// koto as a plain OCI image — rootfs files as one tar layer plus an OCI
// image config — so Docker/GHCR/any OCI tool can pull, load and run it,
// and `koto load`/`koto pull` can bring it back (repacking + reinstalling
// /koto-init). The koto-native form (image.json + rootfs.squashfs layer)
// stays the default for push/save because it round-trips the exact
// microVM rootfs format; --oci/--format oci selects the standard form.

// buildOCILayer extracts the image rootfs and tars it as one OCI layer.
// /koto-init is removed: it is koto's guest PID 1, not part of the app
// image, and koto reinstalls it on pull/load.
func buildOCILayer(img *Image) (layerTar []byte, diffID string, err error) {
	tmp := state.StatePath("tmp", "oci-export-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return nil, "", errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)
	rootfs := filepath.Join(tmp, "rootfs")
	if err := extractRootfsFile(img.Rootfs(), img.RootfsFormat, rootfs); err != nil {
		return nil, "", err
	}
	_ = os.Remove(filepath.Join(rootfs, "koto-init"))
	var buf bytes.Buffer
	if err := util.TarDir(&buf, rootfs); err != nil {
		return nil, "", errs.Fail(errs.ExitFailed, "pack OCI layer: %v", err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), "sha256:" + hex.EncodeToString(sum[:]), nil
}

// ociConfigJSON renders the OCI image config for img with the given
// uncompressed layer diff_id.
func ociConfigJSON(img *Image, diffID string) []byte {
	exposed := map[string]any{}
	for _, p := range img.Config.Exposed {
		if !strings.Contains(p, "/") {
			p += "/tcp"
		}
		exposed[p] = map[string]any{}
	}
	volumes := map[string]any{}
	for _, v := range img.Config.Volumes {
		volumes[v] = map[string]any{}
	}
	labels := map[string]string{}
	for k, v := range img.Config.Labels {
		labels[k] = v
	}
	labels["org.koto.image"] = img.Ref().String()
	labels["org.koto.rootfs-format"] = img.RootfsFormat
	cfg := map[string]any{
		"architecture": runtime.GOARCH,
		"os":           "linux",
		"created":      time.Now().UTC().Format(time.RFC3339),
		"config": map[string]any{
			"Env":          img.Config.Env,
			"Entrypoint":   img.Config.Entrypoint,
			"Cmd":          img.Config.Cmd,
			"User":         img.Config.User,
			"WorkingDir":   img.Config.WorkingDir,
			"ExposedPorts": exposed,
			"Volumes":      volumes,
			"Labels":       labels,
			"StopSignal":   img.Config.StopSignal,
		},
		"rootfs": map[string]any{
			"type":     "layers",
			"diff_ids": []string{diffID},
		},
		"history": []map[string]any{
			{"created": time.Now().UTC().Format(time.RFC3339),
				"created_by": "koto export " + img.Ref().String(), "empty_layer": false},
		},
	}
	data, _ := json.Marshal(cfg)
	return data
}

func blobDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ExportOCILayoutTar writes img as an OCI image layout tar
// (oci-layout + index.json + blobs/sha256/*), loadable by
// `koto load`, Docker/buildah/skopeo and any OCI tool.
func ExportOCILayoutTar(img *Image, output string) error {
	layerTar, diffID, err := buildOCILayer(img)
	if err != nil {
		return err
	}
	cfgData := ociConfigJSON(img, diffID)
	cfgDigest := blobDigest(cfgData)
	layerDigest := blobDigest(layerTar)
	manifest := map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config": map[string]any{
			"mediaType": "application/vnd.oci.image.config.v1+json",
			"digest":    cfgDigest, "size": len(cfgData),
		},
		"layers": []any{map[string]any{
			"mediaType": "application/vnd.oci.image.layer.v1.tar",
			"digest":    layerDigest, "size": len(layerTar),
		}},
		"annotations": map[string]string{"org.koto.image": img.Ref().String()},
	}
	manifestData, _ := json.Marshal(manifest)
	manifestDigest := blobDigest(manifestData)
	index := map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.index.v1+json",
		"manifests": []any{map[string]any{
			"mediaType": "application/vnd.oci.image.manifest.v1+json",
			"digest":    manifestDigest, "size": len(manifestData),
			"platform":    map[string]any{"architecture": runtime.GOARCH, "os": "linux"},
			"annotations": map[string]string{"org.opencontainers.image.ref.name": img.Ref().String()},
		}},
	}
	indexData, _ := json.Marshal(index)

	f, err := os.Create(output)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "export OCI image: %v", err)
	}
	tw := tar.NewWriter(f)
	add := func(name string, data []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	blob := func(digest string, data []byte) error {
		return add("blobs/sha256/"+strings.TrimPrefix(digest, "sha256:"), data)
	}
	for _, e := range []struct {
		name string
		data []byte
	}{
		{"oci-layout", []byte(`{"imageLayoutVersion":"1.0.0"}`)},
		{"index.json", indexData},
	} {
		if err := add(e.name, e.data); err != nil {
			_ = f.Close()
			return errs.Fail(errs.ExitFailed, "export OCI image: %v", err)
		}
	}
	for _, b := range []struct {
		digest string
		data   []byte
	}{{cfgDigest, cfgData}, {layerDigest, layerTar}, {manifestDigest, manifestData}} {
		if err := blob(b.digest, b.data); err != nil {
			_ = f.Close()
			return errs.Fail(errs.ExitFailed, "export OCI image: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		_ = f.Close()
		return errs.Fail(errs.ExitFailed, "export OCI image: %v", err)
	}
	if err := f.Close(); err != nil {
		return errs.Fail(errs.ExitFailed, "export OCI image: %v", err)
	}
	util.Outf("%s", output)
	return nil
}
