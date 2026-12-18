package image

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// BuildGroup implements koto build / koto image build and koto build cache ls|prune.
func BuildGroup(rest []string) error {
	if len(rest) > 0 && rest[0] == "cache" {
		if len(rest) == 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageBuildCache)
		}
		switch rest[1] {
		case "ls":
			entries, _ := os.ReadDir(state.StatePath("tmp"))
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), "kotobuild-") {
					util.Outf("%s", e.Name())
				}
			}
			return nil
		case "prune":
			entries, _ := os.ReadDir(state.StatePath("tmp"))
			count := 0
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), "kotobuild-") {
					_ = os.RemoveAll(filepath.Join(state.StatePath("tmp"), e.Name()))
					count++
				}
			}
			util.Outf("removed %d build cache entries", count)
			return nil
		default:
			return errs.Fail(errs.ExitUsage, cli.UsageBuildCache)
		}
	}
	return Build(rest)
}

// Build implements `koto build` / `koto image build`. Detection order:
// koto.yml (native) -> Dockerfile (BuildKit) -> Railpack auto-detect.
// It only builds and stores microVM images and never starts a VM.
func Build(rest []string) error {
	var ymlFile, tag, fsFormat, builder, planFile string
	var labels, stripPaths []string
	var noCache, jsonProgress bool
	fs := cli.NewFlags()
	fs.Str("f,file", &ymlFile)
	fs.Str("t,tag", &tag)
	fs.Str("fs,format,rootfs-format", &fsFormat)
	var wantExt4, wantSquash bool
	fs.Bool("ext4", &wantExt4)
	fs.Bool("squashfs", &wantSquash)
	fs.Slice("label,l", &labels)
	fs.Slice("strip", &stripPaths)
	fs.Bool("no-cache", &noCache)
	fs.Bool("json", &jsonProgress)
	fs.Str("builder", &builder)
	fs.Str("plan", &planFile)
	args, err := fs.Parse(rest, cli.UsageByCmd["build"])
	if err != nil {
		return err
	}
	if f, ferr := resolveFormatFlags(fsFormat, wantExt4, wantSquash); ferr != nil {
		return ferr
	} else {
		fsFormat = f
	}
	builder, err = normalizeBuilder(builder)
	if err != nil {
		return err
	}
	rep := newProgressReporter("build", jsonProgress)
	if err := buildCmd(args, ymlFile, tag, fsFormat, builder, planFile, labels, stripPaths, rep); err != nil {
		rep.failed("build", err)
		return err
	}
	return nil
}

func buildCmd(args []string, ymlFile, tag, fsFormat, builder, planFile string, labels, stripPaths []string, rep *progressReporter) error {
	if fsFormat != "" {
		fsFormat = strings.ToLower(fsFormat)
		if fsFormat != "squashfs" && fsFormat != "ext4" {
			return errs.Fail(errs.ExitUsage, "invalid --fs/--format %q (squashfs or ext4)", fsFormat)
		}
	}
	contextSpec := "."
	if len(args) > 1 {
		return errs.Fail(errs.ExitUsage, "build takes at most one CONTEXT")
	}
	if len(args) == 1 {
		contextSpec = args[0]
	}

	contextDir, repoDefaultName, gitCleanup, isGit, err := resolveGitContext(contextSpec, rep)
	if err != nil {
		return err
	}
	defer gitCleanup()

	if !isGit {
		contextDir, err = filepath.Abs(contextDir)
		if err != nil {
			return errs.Fail(errs.ExitUsage, "bad context: %v", err)
		}
	} else if ymlFile != "" && !filepath.IsAbs(ymlFile) {
		ymlFile = filepath.Join(contextDir, ymlFile)
	}

	if builder == "" {
		builder = "auto"
	}
	if planFile != "" {
		if !filepath.IsAbs(planFile) {
			if abs, err := filepath.Abs(planFile); err == nil {
				planFile = abs
			}
		}
		return buildPacker(contextDir, tag, repoDefaultName, fsFormat, planFile, labels, stripPaths, rep)
	}
	if builder == "packer" {
		return buildPacker(contextDir, tag, repoDefaultName, fsFormat, "", labels, stripPaths, rep)
	}
	// Explicit -f file wins; Dockerfile/Containerfile via -f needs dockerfile builder.
	if ymlFile != "" && util.FileExists(ymlFile) {
		base := filepath.Base(ymlFile)
		if base == "Dockerfile" || base == "Containerfile" {
			if builder == "koto" || builder == "railpack" {
				return errs.Fail(errs.ExitUsage, "-f %s is a Dockerfile; use --builder dockerfile (or auto)", ymlFile)
			}
			return buildExternal(sourceDockerfile, base, filepath.Dir(ymlFile), tag, repoDefaultName, fsFormat, labels, stripPaths, rep)
		}
	}
	if ymlFile == "" {
		kind, detail := detectBuildSource(contextDir)
		switch builder {
		case "koto":
			if kind != sourceKoto {
				return errs.Fail(errs.ExitUsage, "--builder koto but no koto.yml in %s; add a koto.yml recipe or use --builder auto", contextDir)
			}
		case "dockerfile":
			if kind != sourceDockerfile {
				// koto.yml may coexist; dockerfile builder only needs the Dockerfile.
				found := false
				for _, cand := range []string{"Dockerfile", "Containerfile"} {
					if util.FileExists(filepath.Join(contextDir, cand)) {
						kind, detail, found = sourceDockerfile, cand, true
						break
					}
				}
				if !found {
					return errs.Fail(errs.ExitUsage, "--builder dockerfile but no Dockerfile/Containerfile in %s", contextDir)
				}
			}
			return buildExternal(kind, detail, contextDir, tag, repoDefaultName, fsFormat, labels, stripPaths, rep)
		case "railpack":
			if kind == sourceNone {
				return errs.Fail(errs.ExitUsage, "--builder railpack but no recognizable app in %s (looked for package.json, requirements.txt, go.mod, Cargo.toml, Gemfile, composer.json, pom.xml, …); add a koto.yml for a deterministic build", contextDir)
			}
			if kind != sourceRailpack {
				// Forced railpack: re-detect markers ignoring koto.yml/Dockerfile.
				for _, m := range railpackMarkers {
					if util.FileExists(filepath.Join(contextDir, m.file)) {
						kind, detail = sourceRailpack, m.stack+" ("+m.file+")"
						break
					}
				}
				if kind != sourceRailpack {
					return errs.Fail(errs.ExitUsage, "--builder railpack but no recognizable app markers in %s; add a koto.yml", contextDir)
				}
			}
			return buildExternal(kind, detail, contextDir, tag, repoDefaultName, fsFormat, labels, stripPaths, rep)
		default: // auto: koto.yml -> Dockerfile -> railpack -> error
			switch kind {
			case sourceDockerfile, sourceRailpack:
				return buildExternal(kind, detail, contextDir, tag, repoDefaultName, fsFormat, labels, stripPaths, rep)
			case sourceNone:
				return errs.Fail(errs.ExitUsage, "nothing to build in %s: no koto.yml, no Dockerfile, and no recognizable app (package.json/requirements.txt/go.mod/Cargo.toml/Gemfile/composer.json/pom.xml/…). Add a koto.yml recipe (native, deterministic) or a Dockerfile", contextDir)
			}
		}
		ymlFile = filepath.Join(contextDir, detail)
	}
	if !util.FileExists(ymlFile) {
		return errs.Fail(errs.ExitUsage, "no koto.yml image recipe found in %s (add koto.yml, a Dockerfile, or an app Railpack can detect; or use koto pull/convert for OCI images)", contextDir)
	}
	lower := strings.ToLower(ymlFile)
	if !strings.HasSuffix(lower, ".yml") && !strings.HasSuffix(lower, ".yaml") {
		return errs.Fail(errs.ExitUsage, "unsupported recipe file %q: want koto.yml, or a Dockerfile with --builder dockerfile", ymlFile)
	}

	y, err := LoadKotoYML(ymlFile)
	if err != nil {
		return err
	}
	if isGit && y.Name == "" && len(y.Images) == 1 && repoDefaultName != "" {
		imgName := repoDefaultName
		if y.Tag != "" {
			imgName += ":" + y.Tag
		}
		y.Images[0].Name = imgName
	}
	for _, s := range y.Unused {
		util.Logf("warning: koto.yml section %q is not used during image build; ignoring it", s)
	}
	return buildFromKotoYML(y, ymlFile, contextDir, tag, fsFormat, labels, stripPaths, rep)
}

func resolveYMLKernelRef(y *KotoYML, kName string) string {
	if y == nil || kName == "" {
		return kName
	}
	for _, k := range y.Kernels {
		if k.Name == kName && k.Path != "" {
			return k.Path
		}
	}
	return kName
}

func findYMLImage(y *KotoYML, target string) (YMLImage, bool) {
	if y == nil || target == "" {
		return YMLImage{}, false
	}
	reqRef, _ := ParseImageRef(target)
	for _, yi := range y.Images {
		yiRef, _ := ParseImageRef(yi.Name)
		if yi.Name == target || yiRef.String() == reqRef.String() || yiRef.Repo == reqRef.Repo && (target == yi.Name || reqRef.Tag == yiRef.Tag) {
			return yi, true
		}
	}
	return YMLImage{}, false
}

func buildFromKotoYML(y *KotoYML, ymlPath, contextDir, tag, fsFormatCLI string, labels, stripPaths []string, rep *progressReporter) error {
	defaultFS := fsFormatCLI
	if defaultFS == "" {
		defaultFS = "squashfs"
	}
	if len(y.Images) == 0 {
		// Support legacy `version: 1` koto.yml single-image builds using source.image
		if y.SourceImage != "" {
			imgName := tag
			if imgName == "" && y.Name != "" {
				imgName = y.Name
				if y.Tag != "" {
					imgName += ":" + y.Tag
				}
			}
			ref, err := ParseImageRef(imgName)
			if err != nil {
				return err
			}
			steps := StepsFromLegacyYML(y)
			rep.image = ref.String()
			return buildLocal(ref, ymlPath, contextDir, defaultFS, resolveYMLKernelRef(y, y.SourceKernel), steps, labels, stripPaths, nil, y, BuildOptions{Progress: rep})
		}
		return errs.Fail(errs.ExitUsage, "%s defines no images: section (or top-level from:) to build", ymlPath)
	}

	var selected []YMLImage
	if tag == "" {
		selected = append(selected, y.Images...)
	} else {
		if match, ok := findYMLImage(y, tag); ok {
			selected = append(selected, match)
		} else {
			return errs.NotFound("koto.yml image", tag)
		}
	}

	for _, yi := range selected {
		imgTag := yi.Name
		if tag != "" && len(selected) == 1 {
			imgTag = tag
		}
		ref, err := ParseImageRef(imgTag)
		if err != nil {
			return err
		}
		imgCtx := contextDir
		var perImgCleanup func()
		if yi.Context != "" {
			if IsGitContext(yi.Context) {
				resolved, _, cleanupFn, _, gerr := resolveGitContext(yi.Context, rep)
				if gerr != nil {
					return gerr
				}
				imgCtx = resolved
				perImgCleanup = cleanupFn
			} else if filepath.IsAbs(yi.Context) {
				imgCtx = yi.Context
			} else {
				imgCtx = filepath.Join(filepath.Dir(ymlPath), yi.Context)
			}
		}
		// CLI --format overrides koto.yml format; otherwise koto.yml format:/rootfs_format: overrides default squashfs.
		imgFS := defaultFS
		if fsFormatCLI == "" && yi.RootfsFormat != "" {
			imgFS = yi.RootfsFormat
		}
		var sizeMiB int
		if yi.Size != "" {
			if sz, err := util.ParseSize(yi.Size); err == nil {
				sizeMiB = int(sz >> 20)
			}
		}
		kRef := resolveYMLKernelRef(y, yi.Kernel)
		if kRef == "" {
			kRef = resolveYMLKernelRef(y, y.SourceKernel)
		}

		steps := StepsFromYMLImage(yi)
		if len(steps) == 0 {
			return errs.Fail(errs.ExitUsage, "image %s in %s has no build steps (set from/packages/copy/symlinks/run/steps)", yi.Name, ymlPath)
		}
		rep.image = ref.String()
		rep.stage("build", "started", "building microVM image "+ref.String()+" ("+imgFS+") from "+ymlPath+" (koto.yml)")
		err = buildLocal(ref, ymlPath, imgCtx, imgFS, kRef, steps, labels, append(append([]string{}, stripPaths...), yi.Strip...), yi.Keep, y, BuildOptions{
			SizeMiB:      sizeMiB,
			SquashfsComp: yi.SquashfsComp,
			Progress:     rep,
		})
		if perImgCleanup != nil {
			perImgCleanup()
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// EnsureImageForRun checks whether imageArg is available in the local Koto image store.
// If not cached locally, it builds the image from ymlPath (or ./koto.yml if matching images.<name> exists)
// or otherwise pulls it from an OCI registry using Koto's pure-Go OCI v2 client.
func EnsureImageForRun(imageArg, ymlPath, pullPolicy string) (*Image, error) {
	if pullPolicy == "" {
		pullPolicy = "missing"
	}
	if pullPolicy != "missing" && pullPolicy != "always" && pullPolicy != "never" {
		return nil, errs.Fail(errs.ExitUsage, "invalid --pull %q (missing|always|never)", pullPolicy)
	}

	lookupLocal := func() (*Image, bool) {
		if img, err := ResolveImage(imageArg); err == nil {
			return img, true
		}
		if pullRef, err := ResolvePullRef(imageArg); err == nil {
			if img, err := LoadImage(pullRef); err == nil {
				return img, true
			}
		}
		return nil, false
	}

	if pullPolicy != "always" {
		if img, ok := lookupLocal(); ok {
			return img, nil
		}
		if pullPolicy == "never" {
			return nil, errs.NotFound("image", imageArg)
		}
	}

	// Missing locally (or --pull always): check koto.yml first so local image recipes build cleanly.
	resolvedYML := ymlPath
	if resolvedYML == "" {
		for _, cand := range []string{"koto.yml", "koto.yaml"} {
			if util.FileExists(cand) {
				resolvedYML = cand
				break
			}
		}
	}
	if resolvedYML != "" && util.FileExists(resolvedYML) {
		if y, err := LoadKotoYML(resolvedYML); err == nil {
			if _, ok := findYMLImage(y, imageArg); ok {
				util.Outf("image %s not present locally; building from %s...", imageArg, resolvedYML)
				if berr := Build([]string{"-f", resolvedYML, "-t", imageArg, filepath.Dir(resolvedYML)}); berr != nil {
					return nil, berr
				}
				if img, ok := lookupLocal(); ok {
					return img, nil
				}
			}
		}
	}

	// Otherwise pull from OCI registry via Koto's pure-Go HTTP v2 client.
	util.Outf("image %s not present locally; pulling from OCI registry...", imageArg)
	if perr := PullCmd([]string{imageArg}); perr != nil {
		return nil, perr
	}
	if img, ok := lookupLocal(); ok {
		return img, nil
	}
	return nil, errs.NotFound("image", imageArg)
}
