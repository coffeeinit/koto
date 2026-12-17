package image

import (
	"archive/tar"
	"fmt"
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

// SaveCmd implements koto save IMAGE [-o FILE].
func SaveCmd(rest []string) error {
	var output string
	fs := newFlagsFor()
	fs.Str("o,output", &output)
	args, err := fs.Parse(rest, "usage: koto save IMAGE [-o FILE]")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto save IMAGE [-o FILE]")
	}
	img, err := ResolveImage(args[0])
	if err != nil {
		return err
	}
	if output == "" {
		output = img.Name + "-" + img.Tag + ".tar"
	}
	return ExportImageArchive(img, output)
}

// LoadCmd implements koto load FILE.
func LoadCmd(rest []string) error {
	if len(rest) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto load FILE")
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
