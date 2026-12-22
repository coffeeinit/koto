// Package osbase lists/imports minimal guest base images (koto os ls|import).
// Bases from local archives or pulled from public registries.
package osbase

import (
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/util"
)

// Group implements koto os import|ls.
func Group(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageOs)
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "import":
		if len(args) < 1 || len(args) > 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageOsImport)
		}
		return importBase(args)
	case "pull":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageOsPull)
		}
		return image.PullCmd(args)
	case "ls", "list":
		return ls(args)
	case "-h", "--help", "help":
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown os command %q. "+cli.UsageOs, verb)
}

// importBase converts a local docker-save/OCI archive into os/<name>.
func importBase(args []string) error {
	archive := args[0]
	name := ""
	if len(args) == 2 {
		name = args[1]
	} else {
		base := filepath.Base(archive)
		name = strings.TrimSuffix(strings.TrimSuffix(base, ".tar"), ".tgz")
	}
	if !strings.Contains(name, ":") {
		name += ":latest"
	}
	return image.ConvertCmd([]string{"-t", "os/" + name, archive})
}

func ls(args []string) error {
	var lf cli.ListFlags
	fs := cli.NewFlags()
	cli.AddListFlags(fs, &lf)
	args, err := fs.Parse(args, cli.UsageOsLs)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "os ls takes no arguments")
	}
	var rows []map[string]any
	for _, img := range image.ListImages() {
		if !strings.HasPrefix(img.Name, "os/") {
			continue
		}
		rows = append(rows, map[string]any{
			"Name": img.Name, "Tag": img.Tag, "Size": util.HumanSize(img.Size), "Created": util.Ago(img.Created),
		})
	}
	cols := []cli.Column{{Key: "Name", Header: "NAME"}, {Key: "Tag", Header: "TAG"}, {Key: "Size", Header: "SIZE"}, {Key: "Created", Header: "CREATED"}}
	return cli.RenderRows(rows, cols, lf, "Name")
}
