package image

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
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
	case "koto", "dockerfile", "railpack":
		return strings.ToLower(s), nil
	default:
		return "", errs.Fail(errs.ExitUsage, "invalid --builder %q (auto|koto|dockerfile|railpack)", s)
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
		rep.stage("build", "started", "building "+tag+" from "+detail+" via BuildKit ("+fsFormat+")")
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
		} else {
			return missingBuilderError("buildctl/docker (BuildKit)", "install BuildKit (buildkitd+buildctl) or Docker with buildx")
		}
		if !util.FileExists(tarPath) {
			return errs.Fail(errs.ExitBuild, "BuildKit reported success but produced no OCI tarball at %s; not faking the build", tarPath)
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
		img.History = []HistoryStep{{Step: "build railpack " + detail + " (" + img.RootfsFormat + ")", Size: img.Size}}
		img.Layers = img.History
		if err := SaveImage(img); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		state.EmitEvent("image", img.Ref().String(), "build", "railpack "+detail)
		rep.emit(formatEvent("build", img.RootfsFormat, digest, img.Size,
			img.Ref().String()+"  "+util.ShortDigest(digest)+"…  "+util.HumanSize(img.Size)))
		return nil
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
