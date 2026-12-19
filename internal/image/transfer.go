package image

import (
	"bytes"
	"encoding/json"
	"github.com/coffeeinit/koto/internal/cli"
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/config"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// DefaultLocalRegistry is where koto-registry listens by default.
const DefaultLocalRegistry = "localhost:5000"

// ResolveRegistryRef parses an image name and adds the default registry
// when none is given: configured registry, else local koto-registry.
func ResolveRegistryRef(s string) (ImageRef, error) {
	ref, err := ParseImageRef(s)
	if err != nil {
		return ImageRef{}, err
	}
	if ref.Registry == "" {
		reg := config.DefaultRegistry()
		if reg == "" {
			reg = DefaultLocalRegistry
		}
		ref.Registry = reg
	}
	return ref, nil
}

// loadImageForPush finds the local image to push to ref. The
// destination registry is not part of the local identity: an image
// pulled as docker.io/nginx:alpine must push to
// localhost:5000/nginx:alpine without a manual tag first, the same
// way ResolveImage finds it by unqualified name. Lookup order:
// exact registry record, then no-registry record, then any local
// image with the same repo:tag, preferring docker.io, then
// no-registry, then the first match.
func loadImageForPush(ref ImageRef) (*Image, error) {
	if img, err := LoadImage(ref); err == nil {
		return img, nil
	}
	if ref.Registry != "" {
		if img, err := LoadImage(ImageRef{Repo: ref.Repo, Tag: ref.Tag}); err == nil {
			return img, nil
		}
	}
	var local, fallback *Image
	for _, img := range ListImages() {
		if img.Name != ref.Repo || img.Tag != ref.Tag {
			continue
		}
		switch img.Registry {
		case "docker.io":
			return img, nil
		case "":
			if local == nil {
				local = img
			}
		default:
			if fallback == nil {
				fallback = img
			}
		}
	}
	if local != nil {
		return local, nil
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, errs.NotFound("image", ref.String())
}

// PushCmd implements `koto push [REGISTRY/]REPO:TAG` purely via Koto's native OCI Distribution v2 client
// (no docker daemon or skopeo required).
func PushCmd(rest []string) error {
	var oci bool
	pfs := newFlagsFor()
	pfs.Bool("oci", &oci)
	args, err := pfs.Parse(rest, cli.UsagePush774A)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsagePush)
	}
	ref, err := ResolveRegistryRef(args[0])
	if err != nil {
		return err
	}
	img, err := loadImageForPush(ref)
	if err != nil {
		return errs.Fail(errs.ExitNotFound,
			"image %q not found locally; pull it first (koto pull %s) or tag a local image as %s",
			args[0], ImageRef{Repo: ref.Repo, Tag: ref.Tag}.String(), args[0])
	}
	if err := state.EnsureHome(); err != nil {
		return err
	}

	var layerTar, cfgData []byte
	if oci {
		// Standard OCI image: rootfs files layer + OCI config, so
		// Docker/GHCR/any OCI client can pull and run it. koto pull
		// of the same ref repacks it as a microVM rootfs.
		var diffID string
		layerTar, diffID, err = buildOCILayer(img)
		if err != nil {
			return err
		}
		cfgData = ociConfigJSON(img, diffID)
	} else {
		// Koto-native: image.json + rootfs.squashfs/ext4 layer,
		// round-trips the exact microVM rootfs format.
		var layerBuf bytes.Buffer
		if err := util.TarDir(&layerBuf, img.Dir()); err != nil {
			return errs.Fail(errs.ExitFailed, "pack image: %v", err)
		}
		layerTar = layerBuf.Bytes()
		cfgData, err = json.Marshal(img)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
	}

	util.Outf("pushing %s -> %s (pure-Go OCI v2)", img.Ref().String(), ref.String())
	mDigest, err := PushOCINative(ref, layerTar, cfgData, img.Ref().String())
	if err != nil {
		return err
	}
	state.EmitEvent("image", ref.String(), "push", mDigest)
	util.Outf("%s  %s", ref.String(), mDigest)
	return nil
}

// ResolvePullRef parses an image name and defaults to configured registry or docker.io.
func ResolvePullRef(s string) (ImageRef, error) {
	ref, err := ParseImageRef(s)
	if err != nil {
		return ImageRef{}, err
	}
	if ref.Registry == "" {
		// Docker semantics: unqualified pull = docker.io. A
		// configured default registry is for push/search; only an
		// explicit KOTO_REGISTRY env overrides pull resolution, so
		// `registry add` can never break `pull alpine`.
		reg := os.Getenv("KOTO_REGISTRY")
		if reg == "" {
			reg = "docker.io"
		}
		ref.Registry = reg
	}
	return ref, nil
}

// PullCmd implements `koto pull [REGISTRY/]REPO[:TAG]` using Koto's pure-Go OCI Distribution v2 client.
func PullCmd(rest []string) error {
	var native, jsonProgress, wantExt4, wantSquash, force bool
	var format string
	fs := newFlagsFor()
	fs.Bool("native", &native)
	fs.Bool("json", &jsonProgress)
	fs.Str("format,fs,rootfs-format", &format)
	fs.Bool("ext4", &wantExt4)
	fs.Bool("squashfs", &wantSquash)
	fs.Bool("force,f", &force)
	args, err := fs.Parse(rest, cli.UsagePullD412)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsagePull)
	}
	ref, err := ResolvePullRef(args[0])
	if err != nil {
		return err
	}
	format, err = resolveFormatFlags(format, wantExt4, wantSquash)
	if err != nil {
		return err
	}
	rep := newProgressReporter("pull", jsonProgress)
	rep.image = ref.String()
	if err := pullWithProgressFormatForce(ref, rep, format, force); err != nil {
		rep.failed("pull", err)
		return err
	}
	return nil
}

func resolveFormatFlags(format string, ext4, squash bool) (string, error) {
	if ext4 && squash {
		return "", errs.Fail(errs.ExitUsage, "--ext4 and --squashfs are mutually exclusive")
	}
	f, err := NormalizeFormat(format)
	if err != nil {
		return "", err
	}
	if ext4 {
		if f == "squashfs" {
			return "", errs.Fail(errs.ExitUsage, "--ext4 conflicts with --format squashfs")
		}
		f = "ext4"
	}
	if squash {
		if f == "ext4" {
			return "", errs.Fail(errs.ExitUsage, "--squashfs conflicts with --format ext4")
		}
		f = "squashfs"
	}
	return f, nil
}

func pullWithProgress(ref ImageRef, rep *progressReporter) error {
	return pullWithProgressFormat(ref, rep, "")
}

func pullWithProgressFormat(ref ImageRef, rep *progressReporter, format string) error {
	return pullWithProgressFormatForce(ref, rep, format, false)
}

// pullWithProgressFormatForce is `koto pull`. When the image already
// exists locally with the current /koto-init, only the manifest
// digest is checked (HEAD, else manifest GET — no layers, no
// unpack/repack): unchanged prints "already up to date (cached)".
// A changed digest or outdated guest init re-pulls through the blob
// cache, so unchanged layers are still not re-downloaded. --force
// always re-pulls/repacks (layers still deduped from blob cache).
func pullWithProgressFormatForce(ref ImageRef, rep *progressReporter, format string, force bool) error {
	if err := state.EnsureHome(); err != nil {
		return err
	}
	if !force {
		if img, err := LoadImage(ref); err == nil && img.SourceDigest != "" &&
			util.FileExists(img.Rootfs()) &&
			(format == "" || format == img.RootfsFormat) {
			if img.GuestInitDigest != "" && img.GuestInitDigest == guestInitDigest() {
				remote, rerr := remoteManifestDigest(ref, img.SourceDigest)
				if rerr != nil {
					rep.stage("pull", "progress", "warning: cannot check "+ref.String()+" for updates ("+rerr.Error()+"); using cached image")
					remote = img.SourceDigest
				}
				if remote == img.SourceDigest {
					rep.stage("pull", "started", ref.Tag+": Pulling from "+ref.String())
					rep.emit(progressEvent{Stage: "pull", Status: "completed", Cached: true,
						Digest: img.Digest, Size: img.Size, Format: img.RootfsFormat,
						ReadOnly: img.RootfsFormat != "ext4", Writable: WritablePaths,
						Message: ref.String() + ": already up to date (cached)"})
					return nil
				}
				rep.stage("pull", "progress", ref.String()+": manifest changed ("+util.ShortDigest(img.SourceDigest)+" -> "+util.ShortDigest(remote)+"), updating...")
			} else {
				rep.stage("pull", "progress", ref.String()+": guest init updated since last pull, re-packing (layers cached)...")
			}
		}
	}
	tmp := state.StatePath("tmp", "pull-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)

	bundle := filepath.Join(tmp, "bundle")
	rep.stage("pull", "started", ref.Tag+": Pulling from "+ref.String())
	rep.step("fetch", 1, 4, "[1/4] Fetching OCI manifest & blobs via HTTP v2 ("+ref.Registry+")")
	manifestDigest, err := pullOCINative(ref, bundle, rep)
	if err != nil {
		return err
	}
	rep.step("unpack", 2, 4, "[2/4] Unpacked OCI rootfs & whiteout layers cleanly")
	rep.step("prepare", 3, 4, "[3/4] Preparing /koto-init & microVM rootfs")
	img, err := imageFromBundleFormat(ref, bundle, format)
	if err != nil {
		return err
	}
	img.SourceDigest = manifestDigest

	rep.step("verify", 4, 4, "[4/4] Verifying rootfs SHA256 digest")
	digest, err := util.SHA256File(img.Rootfs())
	if err != nil {
		return errs.Fail(errs.ExitFailed, "verify: %v", err)
	}
	img.ID = util.ShortDigest(digest)
	img.Digest = digest
	if img.RootfsFormat == "" {
		img.RootfsFormat = "squashfs"
	}
	if st, err := os.Stat(img.Rootfs()); err == nil {
		img.Size = st.Size()
	}
	if len(img.History) == 0 {
		img.History = []HistoryStep{{Step: "pull " + ref.String() + " (" + img.RootfsFormat + ")", Size: img.Size}}
		img.Layers = img.History
	}
	if err := SaveImage(img); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("image", img.Ref().String(), "pull", "digest "+util.ShortDigest(digest))
	rep.emit(formatEvent("pull", img.RootfsFormat, digest, img.Size,
		img.Ref().String()+"  "+util.ShortDigest(digest)+"…  "+util.HumanSize(img.Size)))
	return nil
}

// imageFromBundle turns an unpacked OCI image into a koto image.
//  1. koto-native image (made by koto push): image.json and rootfs.squashfs or rootfs.ext4 are in the layer.
//  2. Standard OCI image: bundle/rootfs is unpacked; build a koto image record from config.json,
//     preserve any /init symlink, install /koto-init, and pack into squashfs (zstd).
func imageFromBundle(ref ImageRef, bundle string) (*Image, error) {
	return imageFromBundleWithOpts(ref, bundle, "zstd")
}

func imageFromBundleFormat(ref ImageRef, bundle, format string) (*Image, error) {
	return imageFromBundleOpts(ref, bundle, "zstd", format)
}

func imageFromBundleWithOpts(ref ImageRef, bundle, comp string) (*Image, error) {
	return imageFromBundleOpts(ref, bundle, comp, "")
}

func imageFromBundleOpts(ref ImageRef, bundle, comp, wantFormat string) (*Image, error) {
	rootfs := filepath.Join(bundle, "rootfs")
	kotoJSON := filepath.Join(rootfs, "image.json")
	kotoSquash := filepath.Join(rootfs, "rootfs.squashfs")
	kotoExt4 := filepath.Join(rootfs, "rootfs.ext4")
	kotoRootfs := ""
	detectedFormat := ""
	if util.FileExists(kotoSquash) {
		kotoRootfs = kotoSquash
		detectedFormat = "squashfs"
	} else if util.FileExists(kotoExt4) {
		kotoRootfs = kotoExt4
		detectedFormat = "ext4"
	}

	img := &Image{
		Name:     ref.Repo,
		Registry: ref.Registry,
		Tag:      ref.Tag,
		Created:  util.NowStamp(),
	}

	if util.FileExists(kotoJSON) && kotoRootfs != "" {
		if err := util.ReadJSON(kotoJSON, img); err != nil {
			return nil, errs.Fail(errs.ExitFailed, "pulled image has a bad image.json: %v", err)
		}
		recorded := img.Digest
		actual, err := util.SHA256File(kotoRootfs)
		if err != nil {
			return nil, errs.Fail(errs.ExitFailed, "verify: %v", err)
		}
		if recorded != "" && recorded != actual {
			return nil, errs.Fail(errs.ExitFailed, "digest mismatch: rootfs is %s, recorded %s", actual, recorded)
		}
		img.Name, img.Registry, img.Tag = ref.Repo, ref.Registry, ref.Tag
		img.Digest = actual
		if img.RootfsFormat == "" {
			img.RootfsFormat = detectedFormat
		}

		_ = os.RemoveAll(img.Dir())
		if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
			return nil, errs.Fail(errs.ExitFailed, "%v", err)
		}
		if wantFormat != "" && wantFormat != img.RootfsFormat {
			// Explicit format requested: unpack and repack in that format.
			unpacked := filepath.Join(bundle, "repacked")
			if err := os.MkdirAll(unpacked, 0o700); err != nil {
				return nil, errs.Fail(errs.ExitFailed, "%v", err)
			}
			src := &Image{Name: img.Name, Registry: img.Registry, Tag: img.Tag, RootfsFormat: img.RootfsFormat}
			_ = src
			if err := extractRootfsFile(kotoRootfs, img.RootfsFormat, unpacked); err != nil {
				return nil, err
			}
			img.RootfsFormat = wantFormat
			_ = os.RemoveAll(img.Dir())
			if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
				return nil, errs.Fail(errs.ExitFailed, "%v", err)
			}
			EnsureGuestDirs(unpacked)
			var d string
			var sz int64
			var perr error
			if wantFormat == "ext4" {
				d, sz, perr = PackRootfsExt4(unpacked, img.Rootfs(), 0)
			} else {
				d, sz, perr = PackRootfsWithComp(unpacked, img.Rootfs(), comp)
			}
			if perr != nil {
				return nil, perr
			}
			img.ID, img.Digest, img.Size = util.ShortDigest(d), d, sz
			img.GuestInitDigest = guestInitDigest()
			return img, nil
		}
		if err := StoreRootfs(kotoRootfs, img); err != nil {
			return nil, errs.Fail(errs.ExitFailed, "%v", err)
		}
		return img, nil
	}

	// Scratch images (FROM scratch + one static binary) have no bin/
	// or usr/ — accept any rootfs with at least one file; guest dirs
	// and /koto-init are added below.
	if !rootfsHasFiles(rootfs) {
		return nil, errs.Fail(errs.ExitFailed, "pulled image has an empty rootfs")
	}
	var oc OCIConfig
	_ = util.ReadJSON(filepath.Join(bundle, "config.json"), &oc)
	img.Config = ConfigFromOCI(oc)

	_ = os.RemoveAll(img.Dir())
	if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
		return nil, errs.Fail(errs.ExitFailed, "%v", err)
	}
	EnsureGuestDirs(rootfs)
	if wantFormat == "" {
		wantFormat = "squashfs"
	}
	img.RootfsFormat = wantFormat
	var digest string
	var size int64
	var err error
	if wantFormat == "ext4" {
		digest, size, err = PackRootfsExt4(rootfs, img.Rootfs(), 0)
	} else {
		digest, size, err = PackRootfsWithComp(rootfs, img.Rootfs(), comp)
	}
	if err != nil {
		return nil, err
	}
	img.ID = util.ShortDigest(digest)
	img.Digest = digest
	img.Size = size
	img.GuestInitDigest = guestInitDigest()
	return img, nil
}

type convertOptions struct {
	TargetTag    string
	FSFormat     string
	SizeStr      string
	SquashfsComp string
	KernelRef    string
	SourceFormat string
	Strip        []string
	Labels       []string
	progress     *progressReporter // set when nested under build --json
}

// ConvertCmd implements `koto convert` for exclusive OCI images (oci-layout, oci-archive, oci://),
// Docker images (docker save tar, docker-archive:, docker://), registry refs, or koto.yml / GitHub repos.
func ConvertCmd(rest []string) error {
	var ymlFile string
	var opts convertOptions
	var native bool
	fs := newFlagsFor()
	fs.Str("f,file", &ymlFile)
	fs.Str("t,tag", &opts.TargetTag)
	fs.Str("fs,format,rootfs-format", &opts.FSFormat)
	var convExt4, convSquash bool
	fs.Bool("ext4", &convExt4)
	fs.Bool("squashfs", &convSquash)
	fs.Str("size", &opts.SizeStr)
	fs.Str("comp,squashfs-comp", &opts.SquashfsComp)
	fs.Str("kernel", &opts.KernelRef)
	fs.Str("source-format,from-format", &opts.SourceFormat)
	fs.Slice("strip", &opts.Strip)
	fs.Slice("label,l", &opts.Labels)
	fs.Bool("native", &native)
	args, err := fs.Parse(rest, cli.UsageConvert5190)
	if err != nil {
		return err
	}
	if len(args) > 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageConvert)
	}
	if f, ferr := resolveFormatFlags(opts.FSFormat, convExt4, convSquash); ferr != nil {
		return ferr
	} else {
		opts.FSFormat = f
	}
	if opts.SourceFormat != "" {
		opts.SourceFormat = strings.ToLower(opts.SourceFormat)
		if opts.SourceFormat != "auto" && opts.SourceFormat != "oci" && opts.SourceFormat != "docker" {
			return errs.Fail(errs.ExitUsage, "invalid --source-format %q (auto, oci, or docker)", opts.SourceFormat)
		}
	}

	var src string
	if len(args) == 1 {
		src = args[0]
	}

	// Handle GitHub / Git repository contexts directly in `koto convert`.
	var gitCleanup func()
	if src != "" && IsGitContext(src) {
		ctxDir, repoDefault, cleanup, _, gerr := ResolveGitContext(src)
		if gerr != nil {
			return gerr
		}
		gitCleanup = cleanup
		defer gitCleanup()
		if ymlFile != "" && !filepath.IsAbs(ymlFile) {
			ymlFile = filepath.Join(ctxDir, ymlFile)
		} else if ymlFile == "" {
			for _, cand := range []string{"koto.yml", "koto.yaml"} {
				p := filepath.Join(ctxDir, cand)
				if util.FileExists(p) {
					ymlFile = p
					break
				}
			}
		}
		if ymlFile == "" || !util.FileExists(ymlFile) {
			return errs.Fail(errs.ExitNotFound, "no koto.yml found in git context %s", src)
		}
		return convertFromKotoYML(ymlFile, "", repoDefault, opts)
	}

	// Allow passing a .yml/.yaml path positionally (`koto convert koto.yml`).
	if src != "" && (strings.HasSuffix(strings.ToLower(src), ".yml") || strings.HasSuffix(strings.ToLower(src), ".yaml")) && util.FileExists(src) {
		if ymlFile == "" {
			ymlFile = src
			src = ""
		}
	}

	// If no positional SRC is given, read `-f koto.yml` or default `./koto.yml`.
	if src == "" {
		if ymlFile == "" {
			for _, cand := range []string{"koto.yml", "koto.yaml"} {
				if util.FileExists(cand) {
					ymlFile = cand
					break
				}
			}
		}
		if ymlFile == "" || !util.FileExists(ymlFile) {
			return errs.Fail(errs.ExitUsage, cli.UsageConvert58A7)
		}
		return convertFromKotoYML(ymlFile, "", "", opts)
	}

	// SRC + optional `-f koto.yml`: hydrate defaults/metadata/strip from koto.yml when provided.
	if ymlFile != "" {
		return convertFromKotoYML(ymlFile, src, "", opts)
	}
	return convertSingleSource(src, nil, nil, opts)
}

func convertFromKotoYML(ymlPath, overrideSrc, repoDefault string, cliOpts convertOptions) error {
	y, err := LoadKotoYML(ymlPath)
	if err != nil {
		return err
	}
	if repoDefault != "" && y.Name == "" && len(y.Images) == 1 {
		imgName := repoDefault
		if y.Tag != "" {
			imgName += ":" + y.Tag
		}
		y.Images[0].Name = imgName
	}

	if overrideSrc != "" {
		var yi *YMLImage
		if len(y.Images) == 1 {
			cp := y.Images[0]
			yi = &cp
		} else if cliOpts.TargetTag != "" {
			if match, ok := findYMLImage(y, cliOpts.TargetTag); ok {
				yi = &match
			}
		}
		return convertSingleSource(overrideSrc, yi, y, cliOpts)
	}

	if len(y.Images) == 0 && y.SourceImage != "" {
		imgTag := cliOpts.TargetTag
		if imgTag == "" {
			imgTag = y.Name
			if imgTag != "" && y.Tag != "" && !strings.Contains(imgTag, ":") {
				imgTag += ":" + y.Tag
			}
		}
		yi := &YMLImage{
			Name:       imgTag,
			From:       y.SourceImage,
			Kernel:     y.SourceKernel,
			Env:        y.Environment,
			Cmd:        y.Command,
			Entrypoint: y.Entrypoint,
			User:       y.User,
			Workdir:    y.WorkingDir,
			StopSignal: y.StopSignal,
		}
		return convertSingleSource(y.SourceImage, yi, y, cliOpts)
	}
	if len(y.Images) == 0 {
		return errs.Fail(errs.ExitUsage, "%s defines no from: or images: entry to convert", ymlPath)
	}

	var selected []YMLImage
	if cliOpts.TargetTag == "" || len(y.Images) == 1 {
		selected = append(selected, y.Images...)
	} else if match, ok := findYMLImage(y, cliOpts.TargetTag); ok {
		selected = append(selected, match)
	} else {
		return errs.NotFound("koto.yml image", cliOpts.TargetTag)
	}

	for _, yi := range selected {
		perOpts := cliOpts
		if perOpts.TargetTag == "" || len(selected) > 1 {
			perOpts.TargetTag = yi.Name
		}
		if yi.From == "" {
			return errs.Fail(errs.ExitUsage, "image %s in %s has no from: source to convert", yi.Name, ymlPath)
		}
		if len(yi.Packages) > 0 || len(yi.Copy) > 0 || len(yi.Symlinks) > 0 || len(yi.Run) > 0 || len(yi.Steps) > 0 {
			perOpts.progress.stage("convert", "progress", "converting + applying koto.yml build layers for "+yi.Name+" from "+ymlPath+"...")
			ctxDir := filepath.Dir(ymlPath)
			if yi.Context != "" {
				if filepath.IsAbs(yi.Context) {
					ctxDir = yi.Context
				} else {
					ctxDir = filepath.Join(filepath.Dir(ymlPath), yi.Context)
				}
			}
			imgFS := perOpts.FSFormat
			if imgFS == "" {
				imgFS = yi.RootfsFormat
			}
			if imgFS == "" {
				imgFS = "squashfs"
			}
			sizeStr := perOpts.SizeStr
			if sizeStr == "" {
				sizeStr = yi.Size
			}
			var sizeMiB int
			if sizeStr != "" {
				if sz, serr := util.ParseSize(sizeStr); serr == nil {
					sizeMiB = int(sz >> 20)
				}
			}
			comp := perOpts.SquashfsComp
			if comp == "" {
				comp = yi.SquashfsComp
			}
			kRef := perOpts.KernelRef
			if kRef == "" {
				kRef = resolveYMLKernelRef(y, yi.Kernel)
			}
			if kRef == "" {
				kRef = resolveYMLKernelRef(y, y.SourceKernel)
			}
			ref, rerr := ParseImageRef(perOpts.TargetTag)
			if rerr != nil {
				return rerr
			}
			if err := buildLocal(ref, ymlPath, ctxDir, imgFS, kRef, StepsFromYMLImage(yi), perOpts.Labels, append(append([]string{}, perOpts.Strip...), yi.Strip...), yi.Keep, y, BuildOptions{
				SizeMiB:      sizeMiB,
				SquashfsComp: comp,
				Progress:     perOpts.progress,
			}); err != nil {
				return err
			}
			continue
		}
		if err := convertSingleSource(yi.From, &yi, y, perOpts); err != nil {
			return err
		}
	}
	return nil
}

func convertSingleSource(src string, yi *YMLImage, y *KotoYML, opts convertOptions) error {
	fsFormat := opts.FSFormat
	if fsFormat == "" && yi != nil && yi.RootfsFormat != "" {
		fsFormat = yi.RootfsFormat
	}
	if fsFormat == "" {
		fsFormat = "squashfs"
	}
	sizeStr := opts.SizeStr
	if sizeStr == "" && yi != nil {
		sizeStr = yi.Size
	}
	var sizeMiB int
	if sizeStr != "" {
		sz, err := util.ParseSize(sizeStr)
		if err != nil {
			return errs.Fail(errs.ExitUsage, "invalid --size %q: %v", sizeStr, err)
		}
		sizeMiB = int(sz >> 20)
	}
	comp := opts.SquashfsComp
	if comp == "" && yi != nil {
		comp = yi.SquashfsComp
	}
	if comp == "" {
		comp = "zstd"
	}
	kernelRef := opts.KernelRef
	if kernelRef == "" && yi != nil {
		kernelRef = resolveYMLKernelRef(y, yi.Kernel)
	}
	if kernelRef == "" && y != nil {
		kernelRef = resolveYMLKernelRef(y, y.SourceKernel)
	}

	if err := state.EnsureHome(); err != nil {
		return err
	}
	tmp := state.StatePath("tmp", "convert-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)

	bundle := filepath.Join(tmp, "bundle")
	inferredTag, detectedType, err := unpackConvertSource(src, opts.SourceFormat, bundle, opts.progress)
	if err != nil {
		return err
	}

	dstName := opts.TargetTag
	if dstName == "" && yi != nil && yi.Name != "" {
		dstName = yi.Name
	}
	if dstName == "" {
		dstName = inferredTag
	}
	if dstName == "" {
		base := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(src), ".gz"), ".tar")
		if base == "" || base == "." || base == "/" {
			base = "converted"
		}
		dstName = strings.ToLower(base)
	}
	ref, err := ParseImageRef(dstName)
	if err != nil {
		return err
	}

	rootfsDir := filepath.Join(bundle, "rootfs")
	if !rootfsHasFiles(rootfsDir) {
		return errs.Fail(errs.ExitFailed, "converted image %s has an empty rootfs", src)
	}

	var stripPaths, keepPaths []string
	if y != nil {
		stripPaths = append(stripPaths, y.FilterRemove...)
		keepPaths = append(keepPaths, y.FilterKeep...)
	}
	if yi != nil {
		stripPaths = append(stripPaths, yi.Strip...)
		keepPaths = append(keepPaths, yi.Keep...)
	}
	stripPaths = append(stripPaths, opts.Strip...)
	if len(stripPaths) > 0 {
		RemoveInRootfs(rootfsDir, stripPaths, keepPaths)
	}
	EnsureGuestDirs(rootfsDir)

	var oc OCIConfig
	_ = util.ReadJSON(filepath.Join(bundle, "config.json"), &oc)
	ic := ConfigFromOCI(oc)
	if ic.Labels == nil {
		ic.Labels = map[string]string{}
	}
	applyConvertYMLMetadata(&ic, yi, y, opts.Labels)

	opts.progress.stage("convert", "progress", "converting ["+detectedType+"] "+src+" -> "+ref.String()+" ("+fsFormat+")")
	img := &Image{
		Name:         ref.Repo,
		Registry:     ref.Registry,
		Tag:          ref.Tag,
		Kernel:       kernelRef,
		RootfsFormat: fsFormat,
		Created:      util.NowStamp(),
		Config:       ic,
	}
	_ = os.RemoveAll(img.Dir())
	if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}

	var digest string
	var size int64
	if fsFormat == "ext4" {
		digest, size, err = PackRootfsExt4(rootfsDir, img.Rootfs(), sizeMiB)
	} else {
		digest, size, err = PackRootfsWithComp(rootfsDir, img.Rootfs(), comp)
	}
	if err != nil {
		return err
	}
	img.ID, img.Digest, img.Size = util.ShortDigest(digest), digest, size
	img.GuestInitDigest = guestInitDigest()
	img.History = []HistoryStep{{Step: "convert " + detectedType + " " + src + " (" + fsFormat + ")", Size: size}}
	img.Layers = img.History
	if err := SaveImage(img); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("image", img.Ref().String(), "convert", fsFormat)
	opts.progress.emit(formatEvent("convert", fsFormat, digest, size,
		img.Ref().String()+"  "+util.ShortDigest(digest)+"…  "+util.HumanSize(size)))
	return nil
}

func applyConvertYMLMetadata(ic *ImageConfig, yi *YMLImage, y *KotoYML, cliLabels []string) {
	if yi != nil {
		for k, v := range yi.Env {
			ic.Env = append(util.RemoveEnvPrefix(ic.Env, k+"="), k+"="+v)
		}
		for k, v := range yi.Labels {
			ic.Labels[k] = v
		}
		if yi.Workdir != "" {
			ic.WorkingDir = yi.Workdir
		}
		if yi.User != "" {
			ic.User = yi.User
		}
		if yi.StopSignal != "" {
			ic.StopSignal = yi.StopSignal
		}
		if len(yi.Entrypoint) > 0 {
			ic.Entrypoint = yi.Entrypoint
		}
		if len(yi.Cmd) > 0 {
			ic.Cmd = yi.Cmd
		}
	}
	ApplyYMLRuntime(ic, y)
	for _, l := range cliLabels {
		if k, v, ok := strings.Cut(l, "="); ok {
			ic.Labels[k] = v
		}
	}
}
