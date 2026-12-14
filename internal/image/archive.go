package image

import (
	"archive/tar"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
)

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
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)
	if err := util.ExtractTar(f, tmp); err != nil {
		return errs.Fail(errs.ExitFailed, "load: %v", err)
	}
	var img Image
	if err := util.ReadJSON(filepath.Join(tmp, "image.json"), &img); err != nil {
		return errs.Fail(errs.ExitFailed, "load: archive has no image.json")
	}
	if _, err := LoadImage(img.Ref()); err == nil {
		return errs.Fail(errs.ExitFailed, "image %s already exists", img.Ref().String())
	}
	_ = os.MkdirAll(img.Dir(), 0o700)
	if err := util.CopyTree(tmp, img.Dir()); err != nil {
		return errs.Fail(errs.ExitFailed, "load: %v", err)
	}
	if err := SaveImage(&img); err != nil {
		return errs.Fail(errs.ExitFailed, "load: %v", err)
	}
	util.Outf("%s", img.Ref().String())
	return nil
}
