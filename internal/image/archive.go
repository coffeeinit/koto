package image

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/coffeeinit/koto/internal/cli"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

func validateImportedImage(img *Image) error {
	if img == nil {
		return fmt.Errorf("missing image metadata")
	}

	if img.Name == "" || img.Tag == "" {
		return fmt.Errorf("image name and tag are required")
	}

	if img.Registry != "" &&
		(img.Registry == "." || img.Registry == ".." ||
			strings.ContainsAny(img.Registry, `/\?#@`)) {
		return fmt.Errorf("invalid image registry %q", img.Registry)
	}

	if !validRepoName(img.Name) {
		return fmt.Errorf("invalid image name %q", img.Name)
	}

	if !tagRe.MatchString(img.Tag) {
		return fmt.Errorf("invalid image tag %q", img.Tag)
	}

	return nil
}

// ExportImageArchive writes an image folder as one tar file.
func ExportImageArchive(img *Image, output string) error {
	f, err := os.Create(output)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "export image: %v", err)
	}
	tw := tar.NewWriter(f)
	err = filepath.WalkDir(img.Dir(), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(img.Dir(), p)
		if err != nil {
			return err
		}
		return util.TarAddFile(tw, rel, p)
	})
	closeErr := tw.Close()
	fileErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = fileErr
	}
	if err != nil {
		return errs.Fail(errs.ExitFailed, "export image: %v", err)
	}
	util.Outf("%s", output)
	return nil
}

// SaveCmd implements koto save IMAGE [-o FILE] [--format koto|oci].
// Default koto format round-trips the exact microVM rootfs; oci writes a
// standard OCI image layout tar any OCI tool (Docker, skopeo, GHCR
// uploaders) can load.
func SaveCmd(rest []string) error {
	var output, format string
	fs := newFlagsFor()
	fs.Str("o,output", &output)
	fs.Str("format", &format)
	args, err := fs.Parse(rest, cli.UsageSave)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageSave)
	}
	img, err := ResolveImage(args[0])
	if err != nil {
		return err
	}
	if output == "" {
		output = img.Name + "-" + img.Tag + ".tar"
	}
	switch strings.ToLower(format) {
	case "", "koto":
		return ExportImageArchive(img, output)
	case "oci":
		return ExportOCILayoutTar(img, output)
	default:
		return errs.Fail(errs.ExitUsage, "invalid --format %q (koto or oci)", format)
	}
}

// LoadCmd implements koto load FILE. Auto-detects the archive form:
// koto save tar (image.json), standard OCI layout tar (oci-layout +
// index.json, e.g. `koto save --format oci`) and Docker save tar
// (manifest.json) — the latter two go through the convert path, which
// repacks the rootfs and reinstalls /koto-init.
func LoadCmd(rest []string) error {
	if len(rest) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageLoad)
	}
	if kind := sniffArchiveKind(rest[0]); kind == "oci" || kind == "docker" {
		return convertSingleSource(rest[0], nil, nil, convertOptions{})
	}

	f, err := os.Open(rest[0])
	if err != nil {
		return errs.Fail(errs.ExitFailed, "load: %v", err)
	}
	defer f.Close()

	tmp := state.StatePath("tmp", "image-load-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "load: create temporary directory: %v", err)
	}
	defer os.RemoveAll(tmp)

	// Extract the archive.
	if err := util.ExtractTar(f, tmp); err != nil {
		return errs.Fail(errs.ExitFailed, "load: %v", err)
	}

	// Check image.json before reading it.
	imageJSON := filepath.Join(tmp, "image.json")

	info, err := os.Lstat(imageJSON)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "load: invalid image.json: %v", err)
	}
	if !info.Mode().IsRegular() {
		return errs.Fail(errs.ExitFailed, "load: image.json must be a regular file")
	}

	// Read and validate image metadata.
	var img Image
	if err := util.ReadJSON(imageJSON, &img); err != nil {
		return errs.Fail(errs.ExitFailed, "load: invalid image.json: %v", err)
	}

	if err := validateImportedImage(&img); err != nil {
		return errs.Fail(errs.ExitFailed, "load: invalid image metadata: %v", err)
	}
	// Policy travels with the image and is tamper-evident in
	// transit: a widened allowlist in the tar must be rejected
	// here, not re-digested by SaveImage into a "valid" policy.
	if err := VerifyPolicyDigest(&img); err != nil {
		return errs.Fail(errs.ExitFailed, "load: %v", err)
	}
	// Rootfs bytes must match the recorded digest.
	if img.Digest != "" {
		rootfsName := "rootfs.squashfs"
		if img.RootfsFormat == "ext4" {
			rootfsName = "rootfs.ext4"
		}
		f, err := os.Open(filepath.Join(tmp, rootfsName))
		if err != nil {
			return errs.Fail(errs.ExitFailed, "load: missing %s: %v", rootfsName, err)
		}
		h := sha256.New()
		_, copyErr := io.Copy(h, f)
		f.Close()
		if copyErr != nil {
			return errs.Fail(errs.ExitFailed, "load: read rootfs: %v", copyErr)
		}
		got := hex.EncodeToString(h.Sum(nil))
		want := strings.TrimPrefix(strings.ToLower(img.Digest), "sha256:")
		if got != want {
			return errs.Fail(errs.ExitFailed, "load: rootfs digest mismatch (recorded %s, archive contains %s); refusing tampered or corrupt image", want, got)
		}
	}

	// Reject an existing image.
	if _, err := LoadImage(img.Ref()); err == nil {
		return errs.Fail(errs.ExitFailed, "image %s already exists", img.Ref().String())
	}

	// Validate the destination path.
	imageRoot := state.StatePath("images")
	dest := img.Dir()

	rel, err := filepath.Rel(imageRoot, dest)
	if err != nil ||
		rel == "." ||
		rel == ".." ||
		strings.HasPrefix(rel, ".."+string(os.PathSeparator)) ||
		filepath.IsAbs(rel) {
		return errs.Fail(errs.ExitFailed, "load: image path escapes image storage")
	}

	// Create the destination directory.
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "load: create image directory: %v", err)
	}

	// Copy the extracted image files.
	if err := util.CopyTree(tmp, dest); err != nil {
		return errs.Fail(errs.ExitFailed, "load: copy image files: %v", err)
	}

	// Save image metadata.
	if err := SaveImage(&img); err != nil {
		return errs.Fail(errs.ExitFailed, "load: save image metadata: %v", err)
	}

	util.Outf("%s", img.Ref().String())
	return nil
}
