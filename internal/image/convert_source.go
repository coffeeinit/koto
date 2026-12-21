package image

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

type ociIndex struct {
	SchemaVersion int             `json:"schemaVersion"`
	Manifests     []ociDescriptor `json:"manifests"`
}

type dockerSaveEntry struct {
	Config   string   `json:"Config"`
	RepoTags []string `json:"RepoTags"`
	Layers   []string `json:"Layers"`
}

// unpackConvertSource resolves an exclusive OCI image (oci-layout dir, oci-archive tar, oci://)
// or Docker image (docker save tar, docker-archive:, docker://) or registry ref into bundleDir.
func unpackConvertSource(src, sourceFormat, bundleDir string, rep *progressReporter) (inferredTag, detectedType string, err error) {
	if sourceFormat == "" {
		sourceFormat = "auto"
	}
	if sourceFormat != "auto" && sourceFormat != "oci" && sourceFormat != "docker" {
		return "", "", errs.Fail(errs.ExitUsage, "invalid --source-format %q (want auto, oci, or docker)", sourceFormat)
	}

	switch {
	case strings.HasPrefix(src, "oci-dir:"):
		if sourceFormat == "docker" {
			return "", "", errs.Fail(errs.ExitUsage, "--source-format docker cannot be used with oci-dir source %s", src)
		}
		dir := strings.TrimPrefix(src, "oci-dir:")
		tag, err := unpackOCILayoutDir(dir, bundleDir, rep)
		return tag, "oci-layout", err

	case strings.HasPrefix(src, "oci-archive:"):
		if sourceFormat == "docker" {
			return "", "", errs.Fail(errs.ExitUsage, "--source-format docker cannot be used with oci-archive source %s", src)
		}
		file := strings.TrimPrefix(src, "oci-archive:")
		tag, err := unpackArchiveFile(file, "oci", bundleDir, rep)
		return tag, "oci-archive", err

	case strings.HasPrefix(src, "docker-archive:"):
		if sourceFormat == "oci" {
			return "", "", errs.Fail(errs.ExitUsage, "--source-format oci exclusively accepts OCI images; cannot load docker-archive %s", src)
		}
		file := strings.TrimPrefix(src, "docker-archive:")
		tag, err := unpackArchiveFile(file, "docker", bundleDir, rep)
		return tag, "docker-archive", err

	case strings.HasPrefix(src, "oci://"):
		if sourceFormat == "docker" {
			return "", "", errs.Fail(errs.ExitUsage, "--source-format docker cannot be used with oci:// URI %s", src)
		}
		rawRef := strings.TrimPrefix(src, "oci://")
		ref, rerr := ResolvePullRef(rawRef)
		if rerr != nil {
			return "", "", rerr
		}
		if _, err := pullOCINative(ref, bundleDir, rep); err != nil {
			return "", "", err
		}
		return ref.String(), "oci-registry", nil

	case strings.HasPrefix(src, "docker://"):
		if sourceFormat == "oci" {
			return "", "", errs.Fail(errs.ExitUsage, "--source-format oci exclusively accepts OCI images; cannot pull docker:// URI %s", src)
		}
		rawRef := strings.TrimPrefix(src, "docker://")
		ref, rerr := ResolvePullRef(rawRef)
		if rerr != nil {
			return "", "", rerr
		}
		if _, err := pullOCINative(ref, bundleDir, rep); err != nil {
			return "", "", err
		}
		return ref.String(), "docker-registry", nil
	}

	// Local directory (OCI image layout)?
	if info, serr := os.Stat(src); serr == nil {
		if info.IsDir() {
			if util.FileExists(filepath.Join(src, "oci-layout")) && util.FileExists(filepath.Join(src, "index.json")) {
				if sourceFormat == "docker" {
					return "", "", errs.Fail(errs.ExitUsage, "%s is an OCI image layout directory, not a Docker image", src)
				}
				tag, err := unpackOCILayoutDir(src, bundleDir, rep)
				return tag, "oci-layout", err
			}
			return "", "", errs.Fail(errs.ExitUsage, "directory %s is not an OCI image layout (missing oci-layout / index.json)", src)
		}
		tag, kind, err := unpackArchiveAuto(src, sourceFormat, bundleDir, rep)
		return tag, kind, err
	}

	// Fallback: remote OCI/Docker Distribution v2 registry reference.
	ref, rerr := ResolvePullRef(src)
	if rerr != nil {
		return "", "", rerr
	}
	if _, err := pullOCINative(ref, bundleDir, rep); err != nil {
		return "", "", err
	}
	return ref.String(), "registry", nil
}

func unpackArchiveFile(archivePath, requiredKind, bundleDir string, rep *progressReporter) (string, error) {
	tag, kind, err := unpackArchiveAuto(archivePath, requiredKind, bundleDir, rep)
	if err != nil {
		return "", err
	}
	if requiredKind == "oci" && kind != "oci-archive" {
		return "", errs.Fail(errs.ExitUsage, "%s is not a valid OCI image archive (missing oci-layout/index.json)", archivePath)
	}
	if requiredKind == "docker" && kind != "docker-archive" {
		return "", errs.Fail(errs.ExitUsage, "%s is not a valid Docker save archive (missing manifest.json)", archivePath)
	}
	return tag, nil
}

func unpackArchiveAuto(archivePath, sourceFormat, bundleDir string, rep *progressReporter) (string, string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", "", errs.Fail(errs.ExitFailed, "open archive %s: %v", archivePath, err)
	}
	defer f.Close()

	extractDir := state.StatePath("tmp", "convert-arch-"+util.RandSuffix(8))
	if err := os.MkdirAll(extractDir, 0o700); err != nil {
		return "", "", errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(extractDir)

	if err := util.ExtractTar(f, extractDir); err != nil {
		return "", "", errs.Fail(errs.ExitFailed, "extract %s: %v", archivePath, err)
	}

	hasOCI := util.FileExists(filepath.Join(extractDir, "oci-layout")) && util.FileExists(filepath.Join(extractDir, "index.json"))
	hasDocker := util.FileExists(filepath.Join(extractDir, "manifest.json"))

	if hasOCI {
		if sourceFormat == "docker" {
			return "", "", errs.Fail(errs.ExitUsage, "%s is an OCI archive, rejected by --source-format docker", archivePath)
		}
		tag, err := unpackOCILayoutDir(extractDir, bundleDir, rep)
		return tag, "oci-archive", err
	}
	if hasDocker {
		if sourceFormat == "oci" {
			return "", "", errs.Fail(errs.ExitUsage, "%s is a Docker save archive (manifest.json), rejected by --source-format oci", archivePath)
		}
		tag, err := unpackDockerArchiveDir(extractDir, bundleDir, rep)
		return tag, "docker-archive", err
	}
	return "", "", errs.Fail(errs.ExitFailed, "%s contains neither an OCI layout (oci-layout + index.json) nor a Docker manifest.json", archivePath)
}

// unpackOCILayoutDir extracts an OCI Image Layout (oci-layout + index.json + blobs/sha256/...) into bundleDir.
func unpackOCILayoutDir(layoutDir, bundleDir string, rep *progressReporter) (string, error) {
	if !util.FileExists(filepath.Join(layoutDir, "oci-layout")) {
		return "", errs.Fail(errs.ExitFailed, "OCI layout %s missing oci-layout marker", layoutDir)
	}
	var idx ociIndex
	if err := util.ReadJSON(filepath.Join(layoutDir, "index.json"), &idx); err != nil {
		return "", errs.Fail(errs.ExitFailed, "read OCI index.json: %v", err)
	}
	if len(idx.Manifests) == 0 {
		return "", errs.Fail(errs.ExitFailed, "OCI index.json in %s has no manifests", layoutDir)
	}

	desc := idx.Manifests[0]
	for _, d := range idx.Manifests {
		if d.Platform != nil && d.Platform.OS == "linux" && d.Platform.Architecture == runtime.GOARCH {
			desc = d
			break
		}
	}

	mData, err := readOCIBlob(layoutDir, desc.Digest)
	if err != nil {
		return "", err
	}
	var m ociManifest
	if err := json.Unmarshal(mData, &m); err != nil {
		return "", errs.Fail(errs.ExitFailed, "decode OCI manifest: %v", err)
	}
	// Resolve nested OCI Image Index if present.
	if len(m.Manifests) > 0 {
		chosen := pickPlatformManifest(m.Manifests)
		subData, err := readOCIBlob(layoutDir, chosen)
		if err != nil {
			return "", err
		}
		m = ociManifest{}
		if err := json.Unmarshal(subData, &m); err != nil {
			return "", errs.Fail(errs.ExitFailed, "decode nested OCI manifest: %v", err)
		}
	}

	rootfs := filepath.Join(bundleDir, "rootfs")
	if err := os.MkdirAll(rootfs, 0o755); err != nil {
		return "", errs.Fail(errs.ExitFailed, "%v", err)
	}
	if m.Config.Digest != "" {
		cfgBytes, err := readOCIBlob(layoutDir, m.Config.Digest)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(bundleDir, "config.json"), cfgBytes, 0o600); err != nil {
			return "", errs.Fail(errs.ExitFailed, "%v", err)
		}
	}
	for i, layer := range m.Layers {
		rep.step("layer", i+1, len(m.Layers), fmt.Sprintf("  layer %d/%d  %s (%s)", i+1, len(m.Layers), util.ShortDigest(layer.Digest), util.HumanSize(layer.Size)))
		blobPath, err := ociBlobPath(layoutDir, layer.Digest)
		if err != nil {
			return "", err
		}
		if err := extractLayerFile(blobPath, rootfs); err != nil {
			return "", err
		}
	}
	// The image name travels in the index annotation (koto OCI
	// export writes it); without this, load renamed the image
	// after the tar filename and its policy looked lost.
	return desc.Annotations["org.opencontainers.image.ref.name"], nil
}

// unpackDockerArchiveDir extracts a `docker save` layout (manifest.json + config json + layer tars) into bundleDir.
func unpackDockerArchiveDir(archDir, bundleDir string, rep *progressReporter) (string, error) {
	var entries []dockerSaveEntry
	if err := util.ReadJSON(filepath.Join(archDir, "manifest.json"), &entries); err != nil {
		return "", errs.Fail(errs.ExitFailed, "read Docker manifest.json: %v", err)
	}
	if len(entries) == 0 {
		return "", errs.Fail(errs.ExitFailed, "Docker manifest.json has no image entries")
	}
	entry := entries[0]
	rootfs := filepath.Join(bundleDir, "rootfs")
	if err := os.MkdirAll(rootfs, 0o755); err != nil {
		return "", errs.Fail(errs.ExitFailed, "%v", err)
	}
	if entry.Config != "" {
		cfgSrc := filepath.Clean(filepath.Join(archDir, entry.Config))
		if strings.HasPrefix(cfgSrc, filepath.Clean(archDir)+string(os.PathSeparator)) && util.FileExists(cfgSrc) {
			if err := util.CopyFile(cfgSrc, filepath.Join(bundleDir, "config.json"), 0o600); err != nil {
				return "", errs.Fail(errs.ExitFailed, "copy Docker config: %v", err)
			}
		}
	}
	for i, layerRel := range entry.Layers {
		layerPath := filepath.Clean(filepath.Join(archDir, layerRel))
		if !strings.HasPrefix(layerPath, filepath.Clean(archDir)+string(os.PathSeparator)) {
			return "", errs.Fail(errs.ExitFailed, "unsafe Docker layer path %q", layerRel)
		}
		rep.step("layer", i+1, len(entry.Layers), fmt.Sprintf("  layer %d/%d  %s", i+1, len(entry.Layers), layerRel))
		if err := extractLayerFile(layerPath, rootfs); err != nil {
			return "", err
		}
	}
	if len(entry.RepoTags) > 0 {
		return entry.RepoTags[0], nil
	}
	return "", nil
}

func ociBlobPath(layoutDir, digest string) (string, error) {
	alg, hexDigest, ok := strings.Cut(digest, ":")
	if !ok || alg == "" || hexDigest == "" || strings.Contains(hexDigest, "/") || strings.Contains(hexDigest, "..") {
		return "", errs.Fail(errs.ExitFailed, "invalid OCI digest %q", digest)
	}
	p := filepath.Join(layoutDir, "blobs", alg, hexDigest)
	if !util.FileExists(p) {
		return "", errs.Fail(errs.ExitNotFound, "missing OCI blob %s", p)
	}
	return p, nil
}

func readOCIBlob(layoutDir, digest string) ([]byte, error) {
	p, err := ociBlobPath(layoutDir, digest)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, errs.Fail(errs.ExitFailed, "read blob %s: %v", digest, err)
	}
	if err := verifyDigest(b, digest); err != nil {
		return nil, err
	}
	return b, nil
}

func extractLayerFile(path, rootfs string) error {
	f, err := os.Open(path)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "open layer %s: %v", path, err)
	}
	defer f.Close()

	magic := make([]byte, 2)
	n, _ := f.Read(magic)
	_, _ = f.Seek(0, io.SeekStart)
	var r io.Reader = f
	if n == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, gerr := gzip.NewReader(f)
		if gerr != nil {
			return errs.Fail(errs.ExitFailed, "gzip layer %s: %v", path, gerr)
		}
		defer gz.Close()
		r = gz
	}
	return extractOCITar(r, rootfs)
}

// extractRootfsFile unpacks a rootfs file of the given format into destDir.
func extractRootfsFile(path, format, destDir string) error {
	_ = os.RemoveAll(destDir)
	if format == "ext4" {
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			return errs.Fail(errs.ExitBuild, "%v", err)
		}
		if p, err := util.LookTool("debugfs"); err == nil {
			if err := util.RunTool(p, "-R", "rdump / "+destDir, path); err == nil {
				return nil
			}
		}
		return errs.Fail(errs.ExitBuild, "unpack ext4 rootfs %s: debugfs (e2fsprogs) required to convert format; install e2fsprogs or pull without --format", path)
	}
	if _, err := util.LookTool("unsquashfs"); err != nil {
		return err
	}
	// unsquashfs creates destDir itself but not its parent
	// (/var/lib/koto/tmp/packer-XXX must exist first).
	if err := os.MkdirAll(filepath.Dir(destDir), 0o700); err != nil {
		return errs.Fail(errs.ExitBuild, "create extract parent: %v", err)
	}
	return util.RunTool("unsquashfs", "-d", destDir, "-q", path)
}

// extractRootfsToDir unpacks an existing Koto image (squashfs or ext4) into destDir for layered builds.
func extractRootfsToDir(img *Image, destDir string) error {
	_ = os.RemoveAll(destDir)
	if img.RootfsFormat == "ext4" || strings.HasSuffix(img.Rootfs(), ".ext4") {
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			return errs.Fail(errs.ExitBuild, "%v", err)
		}
		if p, err := util.LookTool("debugfs"); err == nil {
			if err := util.RunTool(p, "-R", "rdump / "+destDir, img.Rootfs()); err == nil {
				return nil
			}
		}
		mntDir := state.StatePath("tmp", "ext4-mnt-"+util.RandSuffix(6))
		if err := os.MkdirAll(mntDir, 0o700); err != nil {
			return errs.Fail(errs.ExitBuild, "%v", err)
		}
		defer os.RemoveAll(mntDir)
		if err := util.RunTool("mount", "-t", "ext4", "-o", "loop,ro", img.Rootfs(), mntDir); err != nil {
			return errs.Fail(errs.ExitBuild, "unpack ext4 base %s: %v", img.Ref().String(), err)
		}
		defer func() { _ = util.RunTool("umount", mntDir) }()
		return util.CopyTree(mntDir, destDir)
	}
	if _, err := util.LookTool("unsquashfs"); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destDir), 0o700); err != nil {
		return errs.Fail(errs.ExitBuild, "create extract parent: %v", err)
	}
	return util.RunTool("unsquashfs", "-d", destDir, "-q", img.Rootfs())
}
