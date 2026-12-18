package image

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/packer"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Build source detection order (local dir or cloned GitHub repo):
//  1. koto.yml / koto.yaml   — native, deterministic recipe
//  2. Dockerfile/Containerfile — BuildKit (buildctl or docker buildx)
//  3. Railpack markers       — zero-config auto-detect (Railpack on BuildKit)
//  4. clear error suggesting koto.yml
//
// --builder auto|koto|dockerfile|railpack forces one path.

type buildSourceKind string

const (
	sourceKoto       buildSourceKind = "koto"
	sourceDockerfile buildSourceKind = "dockerfile"
	sourceRailpack   buildSourceKind = "railpack"
	sourceNone       buildSourceKind = ""
)

// railpackMarkers maps marker file -> detected stack label.
var railpackMarkers = []struct{ file, stack string }{
	{"package.json", "node"}, {"bun.lockb", "bun"}, {"deno.json", "deno"},
	{"requirements.txt", "python"}, {"pyproject.toml", "python"}, {"Pipfile", "python"},
	{"go.mod", "go"}, {"Cargo.toml", "rust"}, {"Gemfile", "ruby"},
	{"composer.json", "php"}, {"pom.xml", "java"}, {"build.gradle", "java"},
	{"build.gradle.kts", "java"}, {"mix.exs", "elixir"}, {"Procfile", "procfile"},
	{"railpack.json", "railpack"},
}

func detectBuildSource(dir string) (buildSourceKind, string) {
	for _, cand := range []string{"koto.yml", "koto.yaml"} {
		if util.FileExists(filepath.Join(dir, cand)) {
			return sourceKoto, cand
		}
	}
	for _, cand := range []string{"Dockerfile", "Containerfile"} {
		if util.FileExists(filepath.Join(dir, cand)) {
			return sourceDockerfile, cand
		}
	}
	for _, m := range railpackMarkers {
		if util.FileExists(filepath.Join(dir, m.file)) {
			return sourceRailpack, m.stack + " (" + m.file + ")"
		}
	}
	return sourceNone, ""
}

func normalizeBuilder(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "auto":
		return "auto", nil
	case "koto", "dockerfile", "railpack", "packer":
		return strings.ToLower(s), nil
	default:
		return "", errs.Fail(errs.ExitUsage, "invalid --builder %q (auto|koto|dockerfile|railpack|packer)", s)
	}
}

// externalTool is a seam for tests (mock binaries on PATH work too).
var lookExternal = exec.LookPath

func runExternal(rep *progressReporter, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	// Keep stdout clean for --json NDJSON: builder output goes to stderr.
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return errs.Fail(errs.ExitBuild, "%s %s: %v", name, strings.Join(args, " "), err)
	}
	return nil
}

func missingBuilderError(what, install string) error {
	return errs.Fail(errs.ExitHost, "%s not found on PATH: %s (koto doctor reports builder tools; or add a koto.yml for the native builder)", what, install)
}

// buildkitAvailable reports whether a BuildKit engine is reachable:
// buildctl, docker (buildx), or BUILDKIT_HOST for railpack/buildctl.
func buildkitAvailable() bool {
	if os.Getenv("BUILDKIT_HOST") != "" {
		return true
	}
	if _, err := lookExternal("buildctl"); err == nil {
		return true
	}
	_, err := lookExternal("docker")
	return err == nil
}

var tagSanitize = regexp.MustCompile(`[^a-z0-9._/-]+`)

func defaultBuildTag(tag, repoDefaultName, contextDir string) string {
	if tag != "" {
		return tag
	}
	name := repoDefaultName
	if name == "" {
		name = filepath.Base(contextDir)
	}
	name = tagSanitize.ReplaceAllString(strings.ToLower(name), "-")
	name = strings.Trim(name, "-._/")
	if name == "" || name == "." {
		name = "app"
	}
	return name + ":latest"
}

// buildExternal runs the dockerfile/railpack backend, then feeds the
// existing convert pipeline (OCI tar / rootfs dir -> squashfs|ext4).
func buildExternal(kind buildSourceKind, detail, contextDir, tag, repoDefaultName, fsFormat string, labels, stripPaths []string, rep *progressReporter) error {
	tag = defaultBuildTag(tag, repoDefaultName, contextDir)
	if fsFormat == "" {
		fsFormat = "squashfs"
	}
	if err := state.EnsureHome(); err != nil {
		return err
	}
	tmp := state.StatePath("tmp", "autobuild-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)
	rep.image = tag

	switch kind {
	case sourceDockerfile:
		rep.stage("build", "started", "building "+tag+" from "+detail+" via BuildKit exporter=local -> direct "+fsFormat+" (no OCI round-trip)")
		bundle := filepath.Join(tmp, "bundle")
		rootfs := filepath.Join(bundle, "rootfs")
		if err := os.MkdirAll(bundle, 0o700); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		var localErr error
		if buildctl, err := lookExternal("buildctl"); err == nil {
			localErr = runExternal(rep, buildctl, "build", "--frontend", "dockerfile.v0",
				"--local", "context="+contextDir, "--local", "dockerfile="+contextDir,
				"--opt", "filename="+detail,
				"--output", "type=local,dest="+rootfs)
		} else if docker, err := lookExternal("docker"); err == nil {
			localErr = runExternal(rep, docker, "buildx", "build",
				"--output", "type=local,dest="+rootfs, "-t", tag,
				"-f", filepath.Join(contextDir, detail), contextDir)
		} else {
			return missingBuilderError("buildctl/docker (BuildKit)", "install BuildKit (buildkitd+buildctl) or Docker with buildx")
		}
		if localErr == nil && (util.FileExists(filepath.Join(rootfs, "bin")) || util.FileExists(filepath.Join(rootfs, "usr"))) {
			cfg := dockerfileConfig(filepath.Join(contextDir, detail))
			b, _ := json.Marshal(cfg)
			if err := os.WriteFile(filepath.Join(bundle, "config.json"), b, 0o600); err != nil {
				return errs.Fail(errs.ExitFailed, "%v", err)
			}
			return saveRootfsBundle(tag, bundle, fsFormat, labels, stripPaths, "dockerfile "+detail+" exporter=local", rep)
		}
		// Fallback: OCI exporter (preserves full image config).
		rep.stage("build", "fallback", "exporter=local unavailable/empty; falling back to OCI exporter")
		tarPath := filepath.Join(tmp, "image.oci.tar")
		if buildctl, err := lookExternal("buildctl"); err == nil {
			err = runExternal(rep, buildctl, "build", "--frontend", "dockerfile.v0",
				"--local", "context="+contextDir, "--local", "dockerfile="+contextDir,
				"--opt", "filename="+detail,
				"--output", "type=oci,dest="+tarPath+",name="+tag)
			if err != nil {
				return err
			}
		} else if docker, err := lookExternal("docker"); err == nil {
			err = runExternal(rep, docker, "buildx", "build",
				"--output", "type=oci,dest="+tarPath, "-t", tag,
				"-f", filepath.Join(contextDir, detail), contextDir)
			if err != nil {
				return err
			}
		}
		if !util.FileExists(tarPath) {
			return errs.Fail(errs.ExitBuild, "BuildKit reported success but produced no rootfs/OCI tarball; not faking the build (local error: %v)", localErr)
		}
		return convertSingleSource("oci-archive:"+tarPath, nil, nil, convertOptions{
			TargetTag: tag, FSFormat: fsFormat, Strip: stripPaths, Labels: labels, progress: rep,
		})

	case sourceRailpack:
		railpack, err := lookExternal("railpack")
		if err != nil {
			return missingBuilderError("railpack", "install Railpack (https://railpack.com) plus BuildKit or Docker")
		}
		if !buildkitAvailable() {
			return missingBuilderError("BuildKit engine for railpack", "install buildkitd+buildctl or Docker, or set BUILDKIT_HOST")
		}
		rep.stage("build", "started", "building "+tag+" via Railpack auto-detect ["+detail+"] on BuildKit ("+fsFormat+")")
		bundle := filepath.Join(tmp, "bundle")
		rootfs := filepath.Join(bundle, "rootfs")
		if err := os.MkdirAll(bundle, 0o700); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		if err := runExternal(rep, railpack, "build", "--progress", "plain",
			"--name", tag, "--output", rootfs, contextDir); err != nil {
			return err
		}
		if !util.FileExists(filepath.Join(rootfs, "bin")) && !util.FileExists(filepath.Join(rootfs, "usr")) {
			return errs.Fail(errs.ExitBuild, "railpack reported success but %s has no rootfs (bin/ or usr/); not faking the build", rootfs)
		}
		// Synthesize OCI config so start command survives conversion.
		cfg := map[string]any{"config": map[string]any{}}
		if cmd := detectStartCommand(contextDir); cmd != "" {
			cfg["config"].(map[string]any)["Cmd"] = []string{"/bin/sh", "-c", cmd}
		}
		b, _ := json.Marshal(cfg)
		if err := os.WriteFile(filepath.Join(bundle, "config.json"), b, 0o600); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		return saveRootfsBundle(tag, bundle, fsFormat, labels, stripPaths, "railpack "+detail, rep)
	}
	return errs.Fail(errs.ExitUsage, "unknown builder %q", kind)
}

// detectStartCommand reads railpack.json / Procfile / package.json start.
func detectStartCommand(dir string) string {
	var rp struct {
		Deploy struct {
			StartCommand string `json:"startCommand"`
		} `json:"deploy"`
	}
	if util.ReadJSON(filepath.Join(dir, "railpack.json"), &rp) == nil && rp.Deploy.StartCommand != "" {
		return rp.Deploy.StartCommand
	}
	if b, err := os.ReadFile(filepath.Join(dir, "Procfile")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "web:") {
				return strings.TrimSpace(strings.TrimPrefix(line, "web:"))
			}
		}
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if util.ReadJSON(filepath.Join(dir, "package.json"), &pkg) == nil {
		return pkg.Scripts["start"]
	}
	return ""
}

// saveRootfsBundle packs bundle/rootfs DIRECTLY to ext4/squashfs.
func saveRootfsBundle(tag, bundle, fsFormat string, labels, stripPaths []string, detail string, rep *progressReporter) error {
	if len(stripPaths) > 0 {
		RemoveInRootfs(filepath.Join(bundle, "rootfs"), stripPaths, nil)
	}
	ref, err := ParseImageRef(tag)
	if err != nil {
		return err
	}
	img, err := imageFromBundleFormat(ref, bundle, fsFormat)
	if err != nil {
		return err
	}
	if len(labels) > 0 {
		if img.Config.Labels == nil {
			img.Config.Labels = map[string]string{}
		}
		for _, l := range labels {
			if k, v, ok := strings.Cut(l, "="); ok {
				img.Config.Labels[k] = v
			}
		}
	}
	digest, err := util.SHA256File(img.Rootfs())
	if err != nil {
		return errs.Fail(errs.ExitFailed, "verify: %v", err)
	}
	img.ID, img.Digest = util.ShortDigest(digest), digest
	if st, err := os.Stat(img.Rootfs()); err == nil {
		img.Size = st.Size()
	}
	img.History = []HistoryStep{{Step: "build " + detail + " (" + img.RootfsFormat + ")", Size: img.Size}}
	img.Layers = img.History
	if err := SaveImage(img); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("image", img.Ref().String(), "build", detail)
	rep.emit(formatEvent("build", img.RootfsFormat, digest, img.Size,
		img.Ref().String()+"  "+util.ShortDigest(digest)+"…  "+util.HumanSize(img.Size)))
	return nil
}

// dockerfileConfig best-effort parses final-stage CMD/ENTRYPOINT/ENV/
// WORKDIR/USER/EXPOSE (local exporter drops image config; OCI fallback
// preserves it fully).
func dockerfileConfig(path string) map[string]any {
	cfg := map[string]any{}
	b, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{"config": cfg}
	}
	var env []string
	exposed := map[string]any{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		kw, rest, _ := strings.Cut(line, " ")
		rest = strings.TrimSpace(rest)
		switch strings.ToUpper(kw) {
		case "FROM": // new stage resets config
			cfg, env, exposed = map[string]any{}, nil, map[string]any{}
		case "CMD", "ENTRYPOINT":
			key := "Cmd"
			if strings.ToUpper(kw) == "ENTRYPOINT" {
				key = "Entrypoint"
			}
			var arr []string
			if json.Unmarshal([]byte(rest), &arr) == nil {
				cfg[key] = arr
			} else if rest != "" {
				cfg[key] = []string{"/bin/sh", "-c", rest}
			}
		case "ENV":
			if k, v, ok := strings.Cut(rest, "="); ok {
				env = append(env, k+"="+strings.Trim(v, `"`))
			} else if k, v, ok := strings.Cut(rest, " "); ok {
				env = append(env, k+"="+strings.TrimSpace(v))
			}
		case "WORKDIR":
			cfg["WorkingDir"] = rest
		case "USER":
			cfg["User"] = rest
		case "EXPOSE":
			for _, p := range strings.Fields(rest) {
				if !strings.Contains(p, "/") {
					p += "/tcp"
				}
				exposed[p] = map[string]any{}
			}
		}
	}
	if len(env) > 0 {
		cfg["Env"] = env
	}
	if len(exposed) > 0 {
		cfg["ExposedPorts"] = exposed
	}
	return map[string]any{"config": cfg}
}

// buildPacker runs internal/packer: detect or plan file, native safe
// assembly, else external railpack if present, direct ext4/squashfs.
func buildPacker(contextDir, tag, repoDefaultName, fsFormat, planFile string, labels, stripPaths []string, rep *progressReporter) error {
	tag = defaultBuildTag(tag, repoDefaultName, contextDir)
	if fsFormat == "" {
		fsFormat = "squashfs"
	}
	var plan *packer.Plan
	if planFile != "" {
		b, err := os.ReadFile(planFile)
		if err != nil {
			return errs.Fail(errs.ExitUsage, "read --plan %s: %v", planFile, err)
		}
		plan, err = packer.Parse(b)
		if err != nil {
			return errs.Fail(errs.ExitUsage, "invalid --plan %s: %v", planFile, err)
		}
	} else {
		plan = packer.Detect(contextDir)
		if plan == nil {
			return errs.Fail(errs.ExitUsage, "packer: no supported app in %s (JS/React package.json, PHP composer.json, Python requirements.txt/pyproject.toml); other stacks use --builder railpack/dockerfile or koto.yml", contextDir)
		}
	}
	if err := state.EnsureHome(); err != nil {
		return err
	}
	key, _ := packer.CacheKey(plan, contextDir)
	blobs := state.StatePath("blobs")
	if rec, ok := packer.CacheLookup(blobs, key); ok && rec.Image != "" {
		rep.stage("build", "cached", "packer cache hit "+key[:12]+" -> "+rec.Image)
	}
	rep.image = tag
	rep.stage("build", "started", "building "+tag+" via packer ["+plan.Provider+"] direct "+fsFormat)
	if why := plan.NeedsExternal(); why != "" {
		if _, err := lookExternal("railpack"); err == nil && buildkitAvailable() {
			detail := plan.Provider
			if planFile != "" {
				detail = "plan " + filepath.Base(planFile)
			}
			if err := buildExternal(sourceRailpack, detail, contextDir, tag, repoDefaultName, fsFormat, labels, stripPaths, rep); err != nil {
				return err
			}
			_ = packer.CacheStore(blobs, packer.CacheRecord{Key: key, Provider: plan.Provider, Image: tag})
			return nil
		}
		return errs.Fail(errs.ExitHost, "packer plan needs external builder (%s); install railpack+BuildKit (koto doctor) or use koto.yml native builder — exec commands are never run on the host", why)
	}
	tmp := state.StatePath("tmp", "packer-"+util.RandSuffix(8))
	bundle := filepath.Join(tmp, "bundle")
	rootfs := filepath.Join(bundle, "rootfs")
	defer os.RemoveAll(tmp)
	if err := packer.ExecuteNative(plan, contextDir, filepath.Join(tmp, "work"), rootfs); err != nil {
		return errs.Fail(errs.ExitBuild, "%v", err)
	}
	// Native rootfs may be app-only; ensure guest dirs/bin placeholder check
	// is relaxed: packer static/app images still need /bin/sh from base in
	// real use — warn via config only, packing proceeds for MVP.
	cfgMap := map[string]any{}
	if plan.Deploy.StartCommand != "" {
		cfgMap["Cmd"] = []string{"/bin/sh", "-c", plan.Deploy.StartCommand}
	}
	var env []string
	for k, v := range plan.Deploy.Variables {
		env = append(env, k+"="+v)
	}
	if len(env) > 0 {
		cfgMap["Env"] = env
	}
	b, _ := json.Marshal(map[string]any{"config": cfgMap})
	if err := os.MkdirAll(bundle, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(bundle, "config.json"), b, 0o600); err != nil {
		return err
	}
	if err := saveRootfsBundle(tag, bundle, fsFormat, labels, stripPaths, "packer "+plan.Provider, rep); err != nil {
		return err
	}
	_ = packer.CacheStore(blobs, packer.CacheRecord{Key: key, Provider: plan.Provider, Image: tag})
	return nil
}
