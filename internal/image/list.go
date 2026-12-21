package image

import (
	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// displayRepository is the REPOSITORY column value, Docker-style:
// the registry prefix shows for non-docker.io images so duplicate
// repo:tag rows from different registries stay distinguishable
// (localhost:5000/nginx vs nginx). docker.io and local images print
// bare, like Docker. Raw Name/Registry stay in the JSON row.
func displayRepository(img *Image) string {
	if img.Registry != "" && img.Registry != "docker.io" {
		return img.Registry + "/" + img.Name
	}
	return img.Name
}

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
	cols := []cli.Column{{Key: "Repository", Header: "REPOSITORY"}, {Key: "Tag", Header: "TAG"}, {Key: "ImageID", Header: "IMAGE ID"}, {Key: "Size", Header: "SIZE"}, {Key: "Firewall", Header: "FIREWALL"}, {Key: "Created", Header: "CREATED"}}
	if digests {
		cols = append(cols[:2], append([]cli.Column{{Key: "Digest", Header: "DIGEST"}}, cols[2:]...)...)
	}
	for _, img := range ListImages() {
		fw := "deny"
		if img.Config.Policy != nil {
			if img.Config.Policy.Default == "nat" {
				fw = "OPEN(nat)"
			} else if len(img.Config.Policy.AllowOut) > 0 {
				fw = "deny+allow_out"
			}
		}
		rows = append(rows, map[string]any{
			"Firewall":   fw,
			"Policy":     img.Config.Policy,
			"Repository": displayRepository(img),
			"Name":       img.Name,
			"Registry":   img.Registry,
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
