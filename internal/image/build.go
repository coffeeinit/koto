package image

import (
	"encoding/json"
	"fmt"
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
			asJSON := false
			for _, a := range rest[2:] {
				if a != "--json" {
					return errs.Fail(errs.ExitUsage, cli.UsageBuildCache)
				}
				asJSON = true
			}
			// Stable --json shape (UI-ready): [{name,path,size_bytes}].
			type cacheEntryJSON struct {
				Name      string `json:"name"`
				Path      string `json:"path"`
				SizeBytes int64  `json:"size_bytes"`
			}
			out := []cacheEntryJSON{}
			entries, _ := os.ReadDir(state.StatePath("tmp"))
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), "kotobuild-") {
					if asJSON {
						p := filepath.Join(state.StatePath("tmp"), e.Name())
						out = append(out, cacheEntryJSON{Name: e.Name(), Path: p, SizeBytes: util.DirSize(p)})
					} else {
						util.Outf("%s", e.Name())
					}
				}
			}
			if asJSON {
				b, err := json.MarshalIndent(out, "", "  ")
				if err != nil {
					return err
				}
				fmt.Println(string(b)) // [] when none, never null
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

// Build implements `koto build` / `koto image build`. The only
// recipe is an explicit firecracker.yml (build: ext4/squashfs +
// networking.firewall); its packages/run steps execute in a trusted
// host chroot (see builder.go). No packer/autobuild, Dockerfile,
// Railpack or BuildKit: koto never invents a build recipe.
// It only builds and stores microVM images and never starts a VM.
func Build(rest []string) error {
	var ymlFile, tag, fsFormat, builder, planFile string
	var labels, stripPaths, buildArgs []string
	var noCache, jsonProgress bool
	fs := cli.NewFlags()
	fs.Str("f,file", &ymlFile)
	fs.Str("t,tag", &tag)
	fs.Str("fs,format,rootfs-format", &fsFormat)
	var wantExt4, wantSquash bool
	fs.Bool("ext4", &wantExt4)
	fs.Bool("squashfs", &wantSquash)
	fs.Slice("label,l", &labels)
	fs.Slice("build-arg", &buildArgs)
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
	if planFile != "" {
		return errs.Fail(errs.ExitUsage, "--plan removed: no packer/autobuild plan; add a firecracker.yml recipe (build: + networking.firewall) and koto build -f firecracker.yml . (trusted chroot build steps only)")
	}
	rep := newProgressReporter("build", jsonProgress)
	if err := buildCmd(args, ymlFile, tag, fsFormat, builder, labels, stripPaths, buildArgs, noCache, rep); err != nil {
		rep.failed("build", err)
		return err
	}
	return nil
}

func buildCmd(args []string, ymlFile, tag, fsFormat, builder string, labels, stripPaths, buildArgs []string, noCache bool, rep *progressReporter) error {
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
	// Explicit -f file wins; Dockerfile/Containerfile via -f is unsupported.
	if ymlFile != "" && util.FileExists(ymlFile) {
		base := filepath.Base(ymlFile)
		if base == "Dockerfile" || base == "Containerfile" {
			return dockerfileUnsupported(base)
		}
	}
	if ymlFile == "" {
		kind, detail := detectBuildSource(contextDir)
		switch builder {
		case "koto":
			if kind != sourceKoto {
				return errs.Fail(errs.ExitUsage, "--builder koto but no firecracker.yml in %s; add a firecracker.yml recipe or use --builder auto", contextDir)
			}
		default: // auto: firecracker.yml only
			switch kind {
			case sourceDockerfile:
				return dockerfileUnsupported(detail)
			case sourceNone:
				return errs.Fail(errs.ExitUsage, "nothing to build in %s: no firecracker.yml. Add a firecracker.yml recipe (build: + networking.firewall); koto never invents a build recipe", contextDir)
			}
		}
		ymlFile = filepath.Join(contextDir, detail)
	}
	if !util.FileExists(ymlFile) {
		return errs.Fail(errs.ExitUsage, "no firecracker.yml image recipe found in %s (add a firecracker.yml recipe, or import a local OCI/docker archive with koto import)", contextDir)
	}
	lower := strings.ToLower(ymlFile)
	if !strings.HasSuffix(lower, ".yml") && !strings.HasSuffix(lower, ".yaml") {
		return errs.Fail(errs.ExitUsage, "unsupported recipe file %q: want firecracker.yml", ymlFile)
	}

	y, err := LoadKotoYML(ymlFile)
	if err != nil {
		return err
	}
	for _, kv := range buildArgs {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return errs.Fail(errs.ExitUsage, "--build-arg %q: want KEY=VALUE", kv)
		}
		for i := range y.Images {
			if y.Images[i].Args == nil {
				y.Images[i].Args = map[string]string{}
			}
			y.Images[i].Args[k] = v
		}
	}
	if isGit && y.Name == "" && len(y.Images) == 1 && repoDefaultName != "" {
		imgName := repoDefaultName
		if y.Tag != "" {
			imgName += ":" + y.Tag
		}
		y.Images[0].Name = imgName
	}
	for _, s := range y.Unused {
		util.Logf("warning: %s section %q is not used during image build; ignoring it", filepath.Base(ymlFile), s)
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

// preflightBuild checks every selected image before building any:
// copy: sources must exist, local base archives must exist, and
// from: refs must parse. A base missing from the local store is
// NOT a problem: it will be pulled from the public registry the
// ref names (docker.io default, ghcr.io/, quay.io/, ...).
func preflightBuild(selected []YMLImage, ymlPath, contextDir string) error {
	var problems []string
	seenBase := map[string]bool{}
	builtEarlier := map[string]bool{}
	for _, yi := range selected {
		imgCtx := contextDir
		if yi.Context != "" && !IsGitContext(yi.Context) {
			if filepath.IsAbs(yi.Context) {
				imgCtx = yi.Context
			} else {
				imgCtx = filepath.Join(filepath.Dir(ymlPath), yi.Context)
			}
		}
		if yi.From != "" {
			base := ResolveDistrolessRef(yi.From)
			if base != "scratch" && !seenBase[base] {
				seenBase[base] = true
				local := builtEarlier[base]
				if ref, err := ParseImageRef(base); err == nil && builtEarlier[ref.String()] {
					local = true
				}
				if _, err := ResolveImage(base); err == nil {
					local = true
				} else if ref, err := ResolveLocalRef(base); err == nil {
					if _, err := LoadImage(ref); err == nil {
						local = true
					}
				}
				archive := strings.HasPrefix(base, "oci-archive:") || strings.HasPrefix(base, "docker-archive:") || strings.HasPrefix(base, "oci-dir:")
				if archive {
					archivePath := strings.SplitN(base, ":", 2)[1]
					if !filepath.IsAbs(archivePath) {
						archivePath = filepath.Join(filepath.Dir(ymlPath), archivePath)
					}
					if _, err := os.Stat(archivePath); err != nil {
						problems = append(problems, fmt.Sprintf("image %s: local base archive %s not found (looked in %s)", yi.Name, base, archivePath))
					}
				} else if !local {
					// Will pull from the named public registry at
					// build time; only an unparseable ref fails here.
					refName := strings.TrimPrefix(strings.TrimPrefix(base, "oci://"), "docker://")
					if _, err := ResolvePullRef(refName); err != nil {
						problems = append(problems, fmt.Sprintf("image %s: base %s: %v", yi.Name, yi.From, err))
					}
				}
			}
		}
		for _, cp := range yi.Copy {
			src := cp.Src
			if src == "" || strings.Contains(src, "://") {
				continue
			}
			path := src
			if !filepath.IsAbs(path) {
				path = filepath.Join(imgCtx, src)
			}
			if _, err := os.Stat(path); err != nil {
				hint := ""
				if util.FileExists(filepath.Join(imgCtx, "app-src")) {
					hint = "; compile it first: CGO_ENABLED=0 go build -o app ./app-src (see example README)"
				}
				problems = append(problems, fmt.Sprintf("image %s: copy src %s not found (looked in %s)%s", yi.Name, src, path, hint))
			}
		}
		builtEarlier[yi.Name] = true
		if ref, err := ParseImageRef(yi.Name); err == nil {
			builtEarlier[ref.String()] = true
		}
	}
	if len(problems) > 0 {
		return errs.Fail(errs.ExitNotFound, "build preflight failed:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return nil
}

func buildFromKotoYML(y *KotoYML, ymlPath, contextDir, tag, fsFormatCLI string, labels, stripPaths []string, rep *progressReporter) error {
	defaultFS := fsFormatCLI
	if defaultFS == "" {
		defaultFS = "squashfs"
	}
	if len(y.Images) == 0 {
		// Support legacy `version: 1` firecracker.yml single-image builds using source.image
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
			return buildLocal(ref, ymlPath, contextDir, defaultFS, resolveYMLKernelRef(y, y.SourceKernel), steps, labels, stripPaths, nil, y, BuildOptions{Progress: rep, FirewallSummary: PolicyFromYML(y).Summary(), Policy: PolicyFromYML(y)})
		}
		return errs.Fail(errs.ExitUsage, "%s defines no images: section (or top-level from:) to build", ymlPath)
	}

	var selected []YMLImage
	if tag == "" {
		selected = append(selected, y.Images...)
	} else {
		if match, ok := findYMLImage(y, tag); ok {
			selected = append(selected, match)
		} else if len(y.Images) == 1 {
			// Single-image firecracker.yml: -t names the output image, like
			// docker build -t. It need not repeat name:/tag: in the file.
			// Multi-image files keep -t as a selector (error below).
			selected = append(selected, y.Images[0])
		} else {
			names := make([]string, 0, len(y.Images))
			for _, yi := range y.Images {
				names = append(names, yi.Name)
			}
			return errs.Fail(errs.ExitNotFound, "firecracker.yml image %q not found in %s (defined images: %s; use -t with one of these, or omit -t to build all)", tag, ymlPath, strings.Join(names, ", "))
		}
	}

	if err := preflightBuild(selected, ymlPath, contextDir); err != nil {
		return err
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
		// CLI --format overrides firecracker.yml format; otherwise firecracker.yml format:/rootfs_format: overrides default squashfs.
		imgFS := defaultFS
		if fsFormatCLI == "" && yi.RootfsFormat != "" {
			imgFS = yi.RootfsFormat
		}
		var sizeMiB int
		if yi.Size != "" {
			sz, err := util.ParseSize(yi.Size)
			if err != nil {
				return errs.Fail(errs.ExitUsage, "image %s: invalid size %q in %s: %v", yi.Name, yi.Size, ymlPath, err)
			}
			sizeMiB = int(sz >> 20)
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
		err = buildLocal(ref, ymlPath, imgCtx, imgFS, kRef, steps, labels, append(append([]string{}, stripPaths...), yi.Strip...), yi.Keep, y, BuildOptions{
			SizeMiB:         sizeMiB,
			SquashfsComp:    yi.SquashfsComp,
			Progress:        rep,
			FirewallSummary: PolicyForImage(y, yi).Summary(),
			Policy:          PolicyForImage(y, yi),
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

// EnsureImageForRun checks whether imageArg is in the local store.
// Koto never auto-pulls or auto-builds: a missing image is a plain
// error unless the user explicitly passed --pull missing|always
// (pull from the named public registry) or --build (build the
// recipe declared in the explicitly passed -f file).
func EnsureImageForRun(imageArg, ymlPath, pullPolicy string, allowBuild bool) (*Image, error) {
	if pullPolicy == "" {
		pullPolicy = "never"
	}
	if pullPolicy != "missing" && pullPolicy != "always" && pullPolicy != "never" {
		return nil, errs.Fail(errs.ExitUsage, "invalid --pull %q (missing|always|never)", pullPolicy)
	}

	lookupLocal := func() (*Image, bool) {
		if img, err := ResolveImage(imageArg); err == nil {
			return img, true
		}
		if pullRef, err := ResolveLocalRef(imageArg); err == nil {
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
		if pullPolicy == "never" && !allowBuild {
			return nil, errs.Fail(errs.ExitNotFound, "image %s not in local store (koto never auto-pulls or auto-builds); pull it: koto pull %s, build it: koto build -f firecracker.yml -t %s ., or pass --pull missing / --build", imageArg, imageArg, imageArg)
		}
	}

	// Explicit --build only, from the explicitly passed -f file
	// (no cwd build-file discovery).
	resolvedYML := ymlPath
	if allowBuild && resolvedYML != "" && util.FileExists(resolvedYML) {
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

	if pullPolicy == "never" {
		return nil, errs.Fail(errs.ExitNotFound, "image %s not in local store and no recipe for it in %s; build it: koto build -f firecracker.yml -t %s . or pull it: koto pull %s", imageArg, ymlPath, imageArg, imageArg)
	}
	// Explicit --pull: pull from the named public registry.
	if pullRef, err := ResolvePullRef(imageArg); err == nil {
		util.Outf("image %s not present locally; pulling from %s...", imageArg, pullRef.Registry)
		if perr := PullCmd([]string{imageArg}); perr != nil {
			return nil, errs.Fail(errs.ExitNotFound, "image %s not in local store and pull from %s failed: %v", imageArg, pullRef.Registry, perr)
		}
		if img, ok := lookupLocal(); ok {
			return img, nil
		}
	}
	return nil, errs.Fail(errs.ExitNotFound, "image %s not in local store; build it: koto build -f firecracker.yml -t %s . or pull it: koto pull %s", imageArg, imageArg, imageArg)
}

// buildSourceKind is what detectBuildSource found in a context dir.
type buildSourceKind string

const (
	sourceKoto       buildSourceKind = "koto"
	sourceDockerfile buildSourceKind = "dockerfile"
	sourceNone       buildSourceKind = ""
)

func detectBuildSource(dir string) (buildSourceKind, string) {
	for _, cand := range BuildConfigFileCandidates {
		if util.FileExists(filepath.Join(dir, cand)) {
			return sourceKoto, cand
		}
	}
	for _, cand := range []string{"Dockerfile", "Containerfile"} {
		if util.FileExists(filepath.Join(dir, cand)) {
			return sourceDockerfile, cand
		}
	}
	return sourceNone, ""
}

func normalizeBuilder(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "auto", "koto":
		return strings.ToLower(strings.TrimSpace(s)), nil
	case "packer":
		return "", errs.Fail(errs.ExitUsage, "--builder packer removed: no zero-config autobuild; add a firecracker.yml recipe (build: + networking.firewall) and koto build -f firecracker.yml . (trusted chroot build steps only)")
	default:
		return "", errs.Fail(errs.ExitUsage, "invalid --builder %q (auto|koto; packer/Dockerfile/Railpack/BuildKit removed)", s)
	}
}

func dockerfileUnsupported(detail string) error {
	return errs.Fail(errs.ExitUsage, "%s found but Dockerfile builds are not supported (no BuildKit): add a firecracker.yml recipe (build: + networking.firewall)", detail)
}
