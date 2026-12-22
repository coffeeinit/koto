package image

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// ImageGroup implements koto image <verb>.
func ImageGroup(rest []string, deps Deps) error {
	if len(rest) == 0 {
		fmt.Print(cli.UsageByCmd["image"])
		return nil
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "build":
		return Build(args)
	case "ls", "list":
		return ImagesCmd(args)
	case "inspect":
		if len(args) == 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageImageInspect)
		}
		var objs []any
		for _, a := range args {
			img, err := ResolveImage(a)
			if err != nil {
				return err
			}
			objs = append(objs, img)
		}
		return cli.InspectObjects(objs, "")
	case "verify":
		return verifyImage(args)
	case "prune":
		return pruneImages(args, deps)
	case "tag":
		return TagCmd(args)
	case "rm":
		return RmiCmd(args, deps)
	case "pull":
		return PullCmd(args)
	case "push":
		return PushCmd(args)
	case "history":
		return historyCmd(args)
	case "diff":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageImageDiff)
		}
		a, err := ResolveImage(args[0])
		if err != nil {
			return err
		}
		b, err := ResolveImage(args[1])
		if err != nil {
			return err
		}
		util.Outf("%s -> %s: %s", a.Ref().String(), b.Ref().String(), util.HumanSize(b.Size-a.Size))
		return nil
	case "export":
		var output, format string
		fs := cli.NewFlags()
		fs.Str("o,output", &output)
		fs.Str("format", &format)
		args, err := fs.Parse(args, cli.UsageImageExport)
		if err != nil {
			return err
		}
		if len(args) != 1 || output == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageImageExport)
		}
		img, err := ResolveImage(args[0])
		if err != nil {
			return err
		}
		switch format {
		case "", "koto":
			return ExportImageArchive(img, output)
		case "oci":
			return ExportOCILayoutTar(img, output)
		default:
			return errs.Fail(errs.ExitUsage, "invalid --format %q (koto or oci)", format)
		}
	case "import":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageImageImport)
		}
		return LoadCmd(args)
	case "save":
		return SaveCmd(args)
	case "load":
		return LoadCmd(args)
	case "mount", "unmount":
		return mountImage(verb, args)
	case "convert":
		return ConvertCmd(args)
	case "instances":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageImageInstances)
		}
		img, err := ResolveImage(args[0])
		if err != nil {
			return err
		}
		for _, v := range deps.vms() {
			if v.Image == img.Ref().String() {
				util.Outf("%s", v.Name)
			}
		}
		return nil
	case "config", "inspect-config", "size", "digest", "ref", "layers":
		return imageField(verb, args)
	case "label", "unlabel", "annotate":
		return imageLabel(verb, args)
	case "promote", "deprecate":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageImage72F4, verb)
		}
		img, err := ResolveImage(args[0])
		if err != nil {
			return err
		}
		if img.Config.Labels == nil {
			img.Config.Labels = map[string]string{}
		}
		img.Config.Labels["koto."+verb] = util.NowStamp()
		if err := SaveImage(img); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", img.Ref().String())
		return nil
	case "cat", "ls-files":
		return imageFileCmd(verb, args)
	case "export-rootfs":
		var output string
		fs := cli.NewFlags()
		fs.Str("o,output", &output)
		args, err := fs.Parse(args, cli.UsageImageExportRootfs)
		if err != nil {
			return err
		}
		if len(args) != 1 || output == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageImageExportRootfs)
		}
		img, err := ResolveImage(args[0])
		if err != nil {
			return err
		}
		if err := util.CopyFile(img.Rootfs(), output, 0o600); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", output)
		return nil
	case "rebuild":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageImageRebuild)
		}
		img, err := ResolveImage(args[0])
		if err != nil {
			return err
		}
		if img.SourceDigest == "" {
			return errs.Fail(errs.ExitUsage, "image %s was built locally (no registry source); rebuild with: koto build -f firecracker.yml -t %s .", args[0], img.Ref())
		}
		util.Outf("rebuilding %s from %s (force re-pull, layers deduped)", img.Ref(), img.Ref().Registry)
		return PullCmd([]string{"--force", img.Ref().String()})
	case "cache":
		if len(args) >= 1 && args[0] == "clear" {
			if len(args) == 2 {
				if _, err := ResolveImage(args[1]); err != nil {
					return err
				}
			} else if len(args) != 1 {
				return errs.Fail(errs.ExitUsage, cli.UsageImageCacheClear)
			}
			var freed int64
			var files int
			for _, dir := range []string{state.StatePath("blobs", "sha256"), state.StatePath("blobs", "packer")} {
				entries, _ := os.ReadDir(dir)
				for _, e := range entries {
					if e.IsDir() {
						continue
					}
					if info, ierr := e.Info(); ierr == nil {
						freed += info.Size()
					}
					if os.Remove(filepath.Join(dir, e.Name())) == nil {
						files++
					}
				}
			}
			util.Outf("cleared %d cached blob/packer files (%s); images untouched, next pull/build re-downloads layers", files, util.HumanSize(freed))
			return nil
		}
		return errs.Fail(errs.ExitUsage, cli.UsageImageCacheClear)
	case "-h", "--help", "help":
		fmt.Print(cli.UsageByCmd["image"])
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown image command %q. usage: koto image <inspect|verify|prune>", verb)
}

func verifyImage(args []string) error {
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageImageVerify)
	}
	img, err := ResolveImage(args[0])
	if err != nil {
		return err
	}
	ok := true
	digest, err := util.SHA256File(img.Rootfs())
	if err != nil || digest != img.Digest {
		util.Logf("FAIL  rootfs sha256 does not match the recorded digest")
		ok = false
	} else {
		util.Outf("ok  rootfs sha256 matches")
	}
	kernel := kernelPathFn()
	if util.FileExists(kernel) {
		util.Outf("ok  kernel present")
	} else {
		util.Logf("FAIL  kernel missing (%s); run koto kernel install", kernel)
		ok = false
	}
	if img.RootfsFormat == "ext4" || strings.HasSuffix(img.Rootfs(), ".ext4") {
		if p, err := util.LookTool("debugfs"); err == nil {
			out, err := util.RunToolOut(p, "-R", "stat /koto-init", img.Rootfs())
			if err == nil && strings.Contains(out, "Type: regular") {
				util.Outf("ok  /koto-init present (ext4)")
			} else {
				util.Logf("FAIL  /koto-init missing from ext4 rootfs")
				ok = false
			}
		} else {
			util.Outf("ok  ext4 rootfs present (%s)", util.HumanSize(img.Size))
		}
	} else {
		if _, err := util.LookTool("unsquashfs"); err != nil {
			return err
		}
		out, err := util.RunToolOut("unsquashfs", "-l", img.Rootfs())
		if err != nil {
			return err
		}
		hasInit := false
		for _, line := range strings.Split(out, "\n") {
			if strings.HasSuffix(strings.TrimSpace(line), "/koto-init") {
				hasInit = true
			}
		}
		if hasInit {
			util.Outf("ok  /koto-init present")
		} else {
			util.Logf("FAIL  /koto-init missing from the rootfs")
			ok = false
		}
	}
	if !ok {
		return errs.Fail(errs.ExitFailed, "image %s failed verification", img.Ref().String())
	}
	return nil
}

func pruneImages(args []string, deps Deps) error {
	var force bool
	fs := cli.NewFlags()
	fs.Bool("f,force", &force)
	args, err := fs.Parse(args, cli.UsageImagePrune)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "image prune takes no arguments")
	}
	used := map[string]bool{}
	for _, v := range deps.vms() {
		used[v.Image] = true
		if ref, err := ParseImageRef(v.Image); err == nil {
			used[ref.Repo+":"+ref.Tag] = true
			used[ref.String()] = true
		}
	}
	var unused []*Image
	var reclaimed int64
	for _, img := range ListImages() {
		if !used[img.Ref().String()] && !used[img.Name+":"+img.Tag] {
			unused = append(unused, img)
			if util.LinkCount(img.Rootfs()) <= 1 {
				reclaimed += util.AllocatedBytes(img.Rootfs())
			}
		}
	}
	if len(unused) == 0 {
		util.Outf("nothing to prune")
		return nil
	}
	if err := util.Confirm(force, fmt.Sprintf("remove %d unused images (%s)", len(unused), util.HumanSize(reclaimed))); err != nil {
		return err
	}
	for _, img := range unused {
		if err := os.RemoveAll(img.Dir()); err != nil {
			return errs.Fail(errs.ExitFailed, "remove %s: %v", img.Ref().String(), err)
		}
		state.EmitEvent("image", img.Ref().String(), "prune", "")
		util.Outf("%s", img.Ref().String())
	}
	util.Outf("reclaimed %s", util.HumanSize(reclaimed))
	return nil
}

// TagCmd implements koto tag SRC DST.
func TagCmd(rest []string) error {
	if len(rest) != 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageTag)
	}
	src, err := ResolveImage(rest[0])
	if err != nil {
		return err
	}
	dstRef, err := ParseImageRef(rest[1])
	if err != nil {
		return err
	}
	if _, err := LoadImage(dstRef); err == nil {
		return errs.Fail(errs.ExitFailed, "image %s already exists", dstRef.String())
	}
	dst := &Image{}
	*dst = *src
	dst.Name, dst.Registry, dst.Tag = dstRef.Repo, dstRef.Registry, dstRef.Tag
	// A tag is a new name for the same image: hardlink the one
	// physical rootfs file, copy no bytes.
	if err := os.MkdirAll(dst.Dir(), 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "tag: %v", err)
	}
	if err := util.LinkOrClone(src.Rootfs(), dst.Rootfs(), 0o600); err != nil {
		return errs.Fail(errs.ExitFailed, "tag: %v", err)
	}
	if err := SaveImage(dst); err != nil {
		return errs.Fail(errs.ExitFailed, "tag: %v", err)
	}
	state.EmitEvent("image", dst.Ref().String(), "tag", "from "+src.Ref().String())
	util.Outf("%s", dst.Ref().String())
	return nil
}

// RmiCmd implements koto rmi [-f] IMAGE...
// IMAGE may be name[:tag] or an image ID (short/full digest, as
// printed by `koto images -q`), like Docker. Removing by ID removes
// every tag of that image (needs -f when several tags share the ID).
// Every argument is attempted; failures are reported per image and
// the first error is returned at the end, so
// `koto images -q | xargs koto rmi -f` cleans up everything it can.
func RmiCmd(rest []string, deps Deps) error {
	var force bool
	fs := cli.NewFlags()
	fs.Bool("f,force", &force)
	args, err := fs.Parse(rest, cli.UsageByCmd["rmi"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageRmi)
	}
	var firstErr error
	removed := map[string]bool{} // image dirs already removed (duplicate IDs/refs)
	done := map[string]bool{}    // args already removed (images -q repeats IDs per tag)
	for _, a := range args {
		if done[a] {
			continue
		}
		if err := rmiOne(a, force, deps, removed); err != nil {
			util.Outf("rmi: %v", err)
			if firstErr == nil {
				firstErr = err
			}
		} else {
			done[a] = true
		}
	}
	return firstErr
}

func rmiOne(a string, force bool, deps Deps, removed map[string]bool) error {
	// ID form expands to all tags sharing the digest; name form is
	// exactly one image. Name lookup wins over ID when both match.
	var imgs []*Image
	if img, err := ResolveImage(a); err == nil {
		imgs = []*Image{img}
		if byID, isID, ierr := ResolveImagesByID(a); ierr == nil && isID && len(byID) > 0 {
			// a was an ID (ResolveImage fell back to it), not a name:
			// only treat as ID when no image is literally named a.
			ref := mustRef(a)
			literal := false
			for _, other := range ListImages() {
				if other.Name == ref.Repo && other.Tag == ref.Tag {
					literal = true
				}
			}
			if !literal {
				imgs = byID
			}
		}
	} else {
		return err
	}
	var pending []*Image
	for _, img := range imgs {
		if !removed[img.Dir()] {
			pending = append(pending, img)
		}
	}
	if len(pending) == 0 {
		return nil // duplicate ID/ref: already removed in this run
	}
	if len(pending) > 1 && !force {
		refs := make([]string, len(pending))
		for i, img := range pending {
			refs[i] = img.Ref().String()
		}
		return errs.Fail(errs.ExitFailed, "image ID %s has %d tags (%s); remove by name:tag or use -f to remove all", a, len(pending), strings.Join(refs, ", "))
	}
	for _, img := range pending {
		for _, v := range deps.vms() {
			if v.Image == img.Ref().String() || v.Image == img.Name+":"+img.Tag {
				if !force {
					return errs.Fail(errs.ExitFailed, "image %s is used by vm %s (use -f to force)", img.Ref().String(), v.Name)
				}
			}
		}
	}
	names := make([]string, len(pending))
	for i, img := range pending {
		names[i] = img.Ref().String()
	}
	if err := util.Confirm(force, "remove image "+strings.Join(names, ", ")); err != nil {
		return err
	}
	for _, img := range pending {
		if err := os.RemoveAll(img.Dir()); err != nil {
			return errs.Fail(errs.ExitFailed, "rmi %s: %v", img.Ref().String(), err)
		}
		removed[img.Dir()] = true
		state.EmitEvent("image", img.Ref().String(), "delete", "")
		util.Outf("%s", img.Ref().String())
	}
	return nil
}

// mustRef parses a as an image ref, returning a zero ref on error
// (LoadImage on it simply misses).
func mustRef(a string) ImageRef {
	ref, _ := ParseImageRef(a)
	return ref
}

func historyCmd(args []string) error {
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageImageHistory)
	}
	img, err := ResolveImage(args[0])
	if err != nil {
		return err
	}
	rows := []map[string]any{}
	for n, h := range img.History {
		rows = append(rows, map[string]any{"Step": n, "Command": h.Step, "Size": util.HumanSize(h.Size)})
	}
	if len(rows) == 0 {
		util.Outf("<none>")
		return nil
	}
	return cli.RenderRows(rows, []cli.Column{{Key: "Step", Header: "STEP"}, {Key: "Command", Header: "COMMAND"}, {Key: "Size", Header: "SIZE"}}, cli.ListFlags{}, "Step")
}

func mountImage(verb string, args []string) error {
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageImage72F4, verb)
	}
	img, err := ResolveImage(args[0])
	if err != nil {
		return err
	}
	mountDir := filepath.Join(state.StatePath("tmp"), "image-"+img.ID)
	if verb == "mount" {
		if err := os.MkdirAll(mountDir, 0o700); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		if err := util.RunTool("mount", "-t", "squashfs", "-o", "loop,ro", img.Rootfs(), mountDir); err != nil {
			return err
		}
		util.Outf("%s", mountDir)
		return nil
	}
	if err := util.RunTool("umount", mountDir); err != nil {
		return err
	}
	_ = os.Remove(mountDir)
	util.Outf("%s", mountDir)
	return nil
}

func imageField(verb string, args []string) error {
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageImage72F4, verb)
	}
	img, err := ResolveImage(args[0])
	if err != nil {
		return err
	}
	switch verb {
	case "config", "inspect-config":
		return cli.InspectObjects([]any{img.Config}, "")
	case "size":
		util.Outf("%s", util.HumanSize(img.Size))
	case "digest":
		util.Outf("%s", img.Digest)
	case "ref":
		util.Outf("%s", img.Ref().String())
	case "layers":
		for _, h := range img.History {
			util.Outf("%s", h.Step)
		}
	}
	return nil
}

func imageLabel(verb string, args []string) error {
	if len(args) < 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageImage2F27, verb)
	}
	img, err := ResolveImage(args[0])
	if err != nil {
		return err
	}
	if img.Config.Labels == nil {
		img.Config.Labels = map[string]string{}
	}
	if verb == "unlabel" {
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageImageUnlabel)
		}
		delete(img.Config.Labels, args[1])
	} else if len(args) == 2 {
		k, v, ok := strings.Cut(args[1], "=")
		if !ok {
			return errs.Fail(errs.ExitUsage, "invalid metadata %q (want KEY=VALUE)", args[1])
		}
		img.Config.Labels[k] = v
	} else {
		return errs.Fail(errs.ExitUsage, cli.UsageImage, verb)
	}
	if err := SaveImage(img); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	util.Outf("%s", img.Ref().String())
	return nil
}

func imageFileCmd(verb string, args []string) error {
	if len(args) != 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageImage8825, verb)
	}
	img, err := ResolveImage(args[0])
	if err != nil {
		return err
	}
	p, err := util.LookTool("unsquashfs")
	if err != nil {
		return err
	}
	if verb == "cat" {
		tmp := state.StatePath("tmp", "image-cat-"+util.RandSuffix(6))
		if err := util.RunTool(p, "-d", tmp, "-q", img.Rootfs(), strings.TrimPrefix(args[1], "/")); err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		data, err := os.ReadFile(filepath.Join(tmp, strings.TrimPrefix(args[1], "/")))
		if err != nil {
			return errs.Fail(errs.ExitNotFound, "path %q not found in %s", args[1], img.Ref().String())
		}
		_, err = os.Stdout.Write(data)
		return err
	}
	out, err := util.RunToolOut(p, "-ll", img.Rootfs(), strings.TrimPrefix(args[1], "/"))
	if err != nil {
		return err
	}
	fmt.Print(out)
	return nil
}
