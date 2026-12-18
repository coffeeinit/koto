package image

import (
	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// ImagesCmd implements koto images.
func ImagesCmd(rest []string) error {
	var digests bool
	var lf cli.ListFlags
	fs := cli.NewFlags()
	fs.Bool("digests", &digests)
	cli.AddListFlags(fs, &lf)
	args, err := fs.Parse(rest, cli.UsageByCmd["images"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "images takes no arguments")
	}
	var rows []map[string]any
	cols := []cli.Column{{Key: "Repository", Header: "REPOSITORY"}, {Key: "Tag", Header: "TAG"}, {Key: "ImageID", Header: "IMAGE ID"}, {Key: "Size", Header: "SIZE"}, {Key: "Created", Header: "CREATED"}}
	if digests {
		cols = append(cols[:2], append([]cli.Column{{Key: "Digest", Header: "DIGEST"}}, cols[2:]...)...)
	}
	for _, img := range ListImages() {
		rows = append(rows, map[string]any{
			"Repository": img.Name,
			"Tag":        img.Tag,
			"ImageID":    img.ID,
			"Digest":     img.Digest,
			"Size":       util.HumanSize(img.Size),
			"size_bytes": img.Size,
			"format":     img.RootfsFormat,
			"read_only":  img.RootfsFormat != "ext4",
			"Created":    util.Ago(img.Created),
			"Labels":     img.Config.Labels,
		})
	}
	return cli.RenderRows(rows, cols, lf, "ImageID")
}
