package image

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/state"
	"github.com/yourorg/koto/internal/util"
)

// BuildGroup implements koto build, including koto build cache ls|prune.
func BuildGroup(rest []string) error {
	if len(rest) > 0 && rest[0] == "cache" {
		if len(rest) == 1 {
			return errs.Fail(errs.ExitUsage, "usage: koto build cache <ls|prune>")
		}
		switch rest[1] {
		case "ls":
			entries, _ := os.ReadDir(state.StatePath("tmp"))
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), "build-") {
					util.Outf("%s", e.Name())
				}
			}
			return nil
		case "prune":
			entries, _ := os.ReadDir(state.StatePath("tmp"))
			count := 0
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), "build-") {
					_ = os.RemoveAll(filepath.Join(state.StatePath("tmp"), e.Name()))
					count++
				}
			}
			util.Outf("removed %d build cache entries", count)
			return nil
		default:
			return errs.Fail(errs.ExitUsage, "usage: koto build cache <ls|prune>")
		}
	}
	return Build(rest)
}

// Build implements koto build [flags] [CONTEXT].
func Build(rest []string) error {
	var dockerfile, tag, target string
	var buildArgs []string
	var noCache bool
	fs := cli.NewFlags()
	fs.Str("f,file", &dockerfile)
	fs.Str("t,tag", &tag)
	fs.Str("target", &target)
	fs.Slice("build-arg", &buildArgs)
	fs.Bool("no-cache", &noCache)
	fs.Plan("railpack", "Building straight from a git URL with Railpack is planned after v1.")
	args, err := fs.Parse(rest, cli.UsageByCmd["build"])
	if err != nil {
		return err
	}
	contextDir := "."
	if len(args) > 1 {
		return errs.Fail(errs.ExitUsage, "build takes at most one CONTEXT")
	}
	if len(args) == 1 {
		contextDir = args[0]
	}
	if strings.Contains(contextDir, "://") || strings.HasPrefix(contextDir, "github.com/") {
		return errs.NotBuilt("building from a git URL", "koto build github.com/OWNER/REPO --railpack is planned after v1.")
	}
	contextDir, err = filepath.Abs(contextDir)
	if err != nil {
		return errs.Fail(errs.ExitUsage, "bad context: %v", err)
	}
	var y *KotoYML
	if util.FileExists(filepath.Join(contextDir, "koto.yml")) {
		y, err = LoadKotoYML(filepath.Join(contextDir, "koto.yml"))
		if err != nil {
			return err
		}
		for _, s := range y.Unused {
			util.Logf("warning: koto.yml section %q is used by features that are not built yet; ignoring it", s)
		}
	}
	if dockerfile == "" {
		if y != nil && y.BuildDockerfile != "" {
			dockerfile = filepath.Join(contextDir, y.BuildDockerfile)
		} else {
			dockerfile = filepath.Join(contextDir, "Dockerfile")
		}
	}
	if !util.FileExists(dockerfile) {
		return errs.Fail(errs.ExitUsage, "no Dockerfile at %s. koto build needs a Dockerfile; koto convert (prebuilt images) is not built yet.", dockerfile)
	}
	if tag == "" && y != nil && y.Name != "" {
		tag = y.Name
		if y.Tag != "" {
			tag += ":" + y.Tag
		}
	}
	if tag == "" {
		return errs.Fail(errs.ExitUsage, "no image name: use -t NAME:TAG or set name/tag in koto.yml")
	}
	ref, err := ParseImageRef(tag)
	if err != nil {
		return err
	}
	if target == "" && y != nil {
		target = y.BuildTarget
	}

	// host tools
	builder := ""
	for _, b := range []string{"docker", "buildah"} {
		if p, err := exec.LookPath(b); err == nil {
			builder = p
			break
		}
	}
	if builder == "" {
		return errs.Fail(errs.ExitHost, "missing tool: koto build needs docker or buildah on the host (plus skopeo, umoci, mksquashfs); run koto doctor")
	}
	for _, t := range []string{"skopeo", "umoci", "mksquashfs"} {
		if _, err := util.LookTool(t); err != nil {
			return err
		}
	}
	if err := state.EnsureHome(); err != nil {
		return err
	}
	tmp := state.StatePath("tmp", "build-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	buildTag := "koto-build-" + util.RandSuffix(8)
	defer func() {
		_ = os.RemoveAll(tmp)
		if strings.HasSuffix(builder, "docker") {
			_ = exec.Command(builder, "rmi", buildTag).Run()
		}
	}()

	util.Outf("building %s from %s", ref.String(), dockerfile)
	bargs := []string{"build"}
	if strings.HasSuffix(builder, "buildah") {
		bargs = []string{"bud"}
	}
	if noCache {
		bargs = append(bargs, "--no-cache")
	}
	if target != "" {
		bargs = append(bargs, "--target", target)
	}
	for _, ba := range buildArgs {
		bargs = append(bargs, "--build-arg", ba)
	}
	bargs = append(bargs, "-t", buildTag, "-f", dockerfile, contextDir)
	bcmd := exec.Command(builder, bargs...)
	bcmd.Stdout, bcmd.Stderr = os.Stderr, os.Stderr
	if err := bcmd.Run(); err != nil {
		return errs.Fail(errs.ExitBuild, "build failed: %v", err)
	}

	util.Outf("unpacking layers")
	ociDir := filepath.Join(tmp, "oci")
	srcRef := "docker-daemon:" + buildTag + ":latest"
	if strings.HasSuffix(builder, "buildah") {
		srcRef = "containers-storage:localhost/" + buildTag + ":latest"
	}
	if err := util.RunTool("skopeo", "copy", srcRef, "oci:"+ociDir+":work"); err != nil {
		return err
	}
	cfgOut, err := util.RunToolOut("skopeo", "inspect", "--config", "oci:"+ociDir+":work")
	if err != nil {
		return err
	}
	var oc OCIConfig
	if err := json.Unmarshal([]byte(cfgOut), &oc); err != nil {
		return errs.Fail(errs.ExitBuild, "cannot read image config: %v", err)
	}
	bundle := filepath.Join(tmp, "bundle")
	if err := util.RunTool("umoci", "unpack", "--image", ociDir+":work", bundle); err != nil {
		return err
	}
	rootDir := filepath.Join(bundle, "rootfs")
	if y != nil && len(y.FilterRemove) > 0 {
		util.Outf("stripping %s", strings.Join(y.FilterRemove, " "))
		RemoveInRootfs(rootDir, y.FilterRemove, y.FilterKeep)
	}
	EnsureGuestDirs(rootDir)
	util.Outf("installing /koto-init")
	util.Outf("packing squashfs (zstd)")
	squash := filepath.Join(tmp, "rootfs.squashfs")
	digest, size, err := PackRootfs(rootDir, squash)
	if err != nil {
		return err
	}
	ic := ConfigFromOCI(oc)
	ApplyYMLRuntime(&ic, y)
	img := &Image{
		Name: ref.Repo, Registry: ref.Registry, Tag: ref.Tag,
		ID: util.ShortDigest(digest), Digest: digest, Size: size,
		Created: util.NowStamp(), Config: ic,
		History: []HistoryStep{
			{Step: "dockerfile build", Size: util.DirSize(rootDir)},
			{Step: "filter + /koto-init", Size: 0},
			{Step: "pack squashfs (zstd)", Size: size},
		},
	}
	_ = os.RemoveAll(img.Dir())
	if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	if err := util.CopyFile(squash, img.Rootfs(), 0o600); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	if err := SaveImage(img); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("image", img.Ref().String(), "build", "")
	util.Outf("%s  %s…  %s", img.Ref().String(), util.ShortDigest(digest), util.HumanSize(size))
	return nil
}
