// Package osbase builds minimal guest base images from a public registry (koto os pull).
package osbase

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/image"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
)

// Group implements koto os pull|ls.
func Group(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto os <pull|ls>")
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "pull":
		args, err := cli.NewFlags().Parse(args, "usage: koto os pull IMAGE (e.g. alpine:3.20)\n")
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto os pull IMAGE")
		}
		return pull(args[0])
	case "ls", "list":
		return ls(args)
	case "-h", "--help", "help":
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown os command %q. usage: koto os <pull|ls>", verb)
}

func pull(name string) error {
	ref, err := image.ParseImageRef(name)
	if err != nil {
		return err
	}
	for _, t := range []string{"skopeo", "umoci", "mksquashfs"} {
		if _, err := util.LookTool(t); err != nil {
			return err
		}
	}
	src := ref.String()
	if ref.Registry == "" {
		if strings.Contains(ref.Repo, "/") {
			src = "docker.io/" + ref.Repo + ":" + ref.Tag
		} else {
			src = "docker.io/library/" + ref.Repo + ":" + ref.Tag
		}
	}
	if err := state.EnsureHome(); err != nil {
		return err
	}
	tmp := state.StatePath("tmp", "os-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)
	util.Outf("pulling %s", src)
	if err := util.RunTool("skopeo", "copy", "docker://"+src, "oci:"+tmp+":base"); err != nil {
		return err
	}
	util.Outf("unpacking layers")
	bundle := filepath.Join(tmp, "bundle")
	if err := util.RunTool("umoci", "unpack", "--image", tmp+":base", bundle); err != nil {
		return err
	}
	rootDir := filepath.Join(bundle, "rootfs")
	util.Outf("stripping /usr/share/man /usr/share/doc package caches")
	image.RemoveInRootfs(rootDir, []string{"/usr/share/man", "/usr/share/doc", "/usr/share/info", "/var/cache/apk", "/var/lib/apt/lists", "/var/cache/apt"}, nil)
	image.EnsureGuestDirs(rootDir)
	util.Outf("installing /koto-init")
	util.Outf("packing squashfs (zstd)")
	squash := filepath.Join(tmp, "rootfs.squashfs")
	digest, size, err := image.PackRootfs(rootDir, squash)
	if err != nil {
		return err
	}
	base := ref.Repo
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	img := &image.Image{
		Name: "os/" + base, Tag: ref.Tag,
		ID: util.ShortDigest(digest), Digest: digest, Size: size, Created: util.NowStamp(),
		Config: image.ImageConfig{Cmd: []string{"/bin/sh"}, Env: []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}},
	}
	_ = os.RemoveAll(img.Dir())
	if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	if err := util.CopyFile(squash, img.Rootfs(), 0o600); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	if err := image.SaveImage(img); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("image", img.Ref().String(), "os-pull", src)
	util.Outf("%s  %s…  %s", img.Ref().String(), util.ShortDigest(digest), util.HumanSize(size))
	return nil
}

func ls(args []string) error {
	var lf cli.ListFlags
	fs := cli.NewFlags()
	cli.AddListFlags(fs, &lf)
	args, err := fs.Parse(args, "usage: koto os ls\n")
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
