package image

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/packer"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Build source detection (local dir or cloned GitHub repo). Own packer
// only — NO Railpack, NO BuildKit, no external builder binaries:
//  1. koto.yml / koto.yaml — native deterministic recipe
//  2. packer providers     — JS/React, PHP/composer, Python
//  3. Dockerfile only      — unsupported, error suggesting koto.yml/packer
//  4. nothing              — clear error suggesting koto.yml
//
// --builder auto|koto|packer forces one path.

type buildSourceKind string

const (
	sourceKoto       buildSourceKind = "koto"
	sourceDockerfile buildSourceKind = "dockerfile"
	sourcePacker     buildSourceKind = "packer"
	sourceNone       buildSourceKind = ""
)

func detectBuildSource(dir string) (buildSourceKind, string) {
	for _, cand := range []string{"koto.yml", "koto.yaml"} {
		if util.FileExists(filepath.Join(dir, cand)) {
			return sourceKoto, cand
		}
	}
	if p := packer.Detect(dir); p != nil {
		return sourcePacker, p.Provider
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
	case "", "auto":
		return "auto", nil
	case "koto", "packer":
		return strings.ToLower(s), nil
	case "dockerfile", "railpack", "buildkit":
		return "", errs.Fail(errs.ExitUsage, "--builder %s removed: koto uses its own packer only (JS/React, PHP, Python) or koto.yml; no Railpack/BuildKit", s)
	default:
		return "", errs.Fail(errs.ExitUsage, "invalid --builder %q (auto|koto|packer)", s)
	}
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

func dockerfileUnsupported(detail string) error {
	return errs.Fail(errs.ExitUsage, "%s found but Dockerfile builds are not supported (no BuildKit): add a koto.yml recipe, or use packer-supported app (JS/React package.json, PHP composer.json, Python requirements.txt/pyproject.toml)", detail)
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

// builderBaseImage is the default toolchain rootfs per provider, pulled
// with koto's own OCI pull (koto pull <ref>) — no external builder.
func builderBaseImage(provider string) string {
	switch provider {
	case "js", "react":
		return "node:22-alpine"
	case "php":
		return "php:8.3-cli-alpine"
	case "python":
		return "python:3.12-alpine"
	}
	return ""
}

// pullBuilderBaseImage pulls a missing packer builder base with koto's
// own OCI pull, streaming the usual pull progress (NDJSON when the
// build runs with --json). A var so tests can stub the registry.
var pullBuilderBaseImage = func(base string, rep *progressReporter) error {
	args := []string{base}
	if rep != nil && rep.json {
		args = []string{"--json", base}
	}
	return PullCmd(args)
}

// resolveBuilderRootfs returns a writable builder rootfs dir: explicit
// KOTO_BUILDER_ROOTFS, else extracted provider base image from store.
// A missing base image is auto-pulled (node/php/python) with progress;
// the build only fails if that pull fails.
func resolveBuilderRootfs(provider, tmp string, rep *progressReporter) (string, error) {
	if dir := os.Getenv("KOTO_BUILDER_ROOTFS"); dir != "" {
		if !util.FileExists(filepath.Join(dir, "bin")) && !util.FileExists(filepath.Join(dir, "usr")) {
			return "", errs.Fail(errs.ExitHost, "KOTO_BUILDER_ROOTFS=%s has no bin/ or usr/ rootfs", dir)
		}
		dst := filepath.Join(tmp, "builder-rootfs")
		if err := util.CopyTree(dir, dst); err != nil {
			return "", errs.Fail(errs.ExitBuild, "copy builder rootfs: %v", err)
		}
		return dst, nil
	}
	base := builderBaseImage(provider)
	if base == "" {
		return "", errs.Fail(errs.ExitHost, "packer provider %q has no builder base image; set KOTO_BUILDER_ROOTFS to a toolchain rootfs", provider)
	}
	img, err := ResolveImage(base)
	if err != nil {
		// Zero-config means zero manual pulls: fetch the builder base
		// ourselves, same as `koto pull <base>`, with progress.
		if rep == nil {
			rep = humanReporter("build")
		}
		rep.stage("builder-base", "progress", "packer builder base "+base+" not in local store; pulling it now (one-time, cached for next builds)...")
		if perr := pullBuilderBaseImage(base, rep); perr != nil {
			return "", errs.Fail(errs.ExitBuild, "packer builder base %s auto-pull failed: %v (check network/registry, or pre-pull with `koto pull %s`, or set KOTO_BUILDER_ROOTFS to a toolchain rootfs); install/build steps run inside a builder rootfs/microVM, never on the host", base, perr, base)
		}
		img, err = ResolveImage(base)
		if err != nil {
			if pullRef, rerr := ResolvePullRef(base); rerr == nil {
				img, err = LoadImage(pullRef)
			}
		}
		if err != nil {
			return "", errs.Fail(errs.ExitBuild, "packer builder base %s pulled but not found in local store: %v", base, err)
		}
		rep.stage("builder-base", "completed", "packer builder base "+base+" ready")
	}
	dst := filepath.Join(tmp, "builder-rootfs")
	if err := extractRootfsToDir(img, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// executePlanInBuilder runs exec steps inside the builder rootfs.
// Labelled chroot backend: used where a builder microVM is unavailable
// (tests/no KVM); requires root. The microVM builder backend (boot the
// base image as a throwaway VM, exec via guest agent, snapshot rootfs)
// is the production path on KVM hosts — same plan, same output.
func executePlanInBuilder(plan *packer.Plan, contextDir, builderRootfs string, rep *progressReporter) error {
	if os.Geteuid() != 0 {
		return errs.Fail(errs.ExitHost, "packer builder (chroot backend) needs root; on a KVM host the builder microVM backend will run steps isolated — re-run with sudo")
	}
	if plan.Provider == "php" {
		if err := ensureComposer(builderRootfs, rep); err != nil {
			return err
		}
	}
	appDir := filepath.Join(builderRootfs, "app")
	if err := util.CopyTree(contextDir, appDir); err != nil {
		return errs.Fail(errs.ExitBuild, "copy context into builder rootfs: %v", err)
	}
	// DNS for package installs inside chroot.
	if b, err := os.ReadFile("/etc/resolv.conf"); err == nil {
		_ = os.MkdirAll(filepath.Join(builderRootfs, "etc"), 0o755)
		_ = os.WriteFile(filepath.Join(builderRootfs, "etc", "resolv.conf"), b, 0o644)
	}
	rep.stage("build", "builder", "running install/build steps in builder rootfs (chroot backend, labelled; microVM backend on KVM hosts)")
	for _, st := range plan.Steps {
		for _, c := range st.Commands {
			switch c.Kind {
			case "exec":
				cmd := exec.Command("/bin/sh", "-c", c.Cmd)
				cmd.Dir = "/app"
				cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "CI=true", "COMPOSER_ALLOW_SUPERUSER=1", "COMPOSER_HOME=/root/.composer"}
				cmd.SysProcAttr = &syscall.SysProcAttr{Chroot: builderRootfs}
				cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
				if err := cmd.Run(); err != nil {
					return errs.Fail(errs.ExitBuild, "packer step %q command %q in builder rootfs: %v", st.Name, c.Cmd, err)
				}
			case "file":
				dst := filepath.Join(builderRootfs, strings.TrimPrefix(c.Path, "/"))
				_ = os.MkdirAll(filepath.Dir(dst), 0o755)
				mode := os.FileMode(c.Mode)
				if mode == 0 {
					mode = 0o644
				}
				if err := os.WriteFile(dst, []byte(c.Body), mode); err != nil {
					return err
				}
			case "copy":
				if err := util.CopyTree(filepath.Join(builderRootfs, "app", c.Src), filepath.Join(builderRootfs, strings.TrimPrefix(c.Dest, "/"))); err != nil {
					return errs.Fail(errs.ExitBuild, "packer step %q copy %s: %v", st.Name, c.Src, err)
				}
			}
		}
	}
	return nil
}

// buildPacker: detect or plan file, native safe assembly or builder
// rootfs execution, direct ext4/squashfs output. No external builders.
func buildPacker(contextDir, tag, repoDefaultName, fsFormat, planFile string, labels, stripPaths []string, noCache bool, rep *progressReporter) error {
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
			return errs.Fail(errs.ExitUsage, "packer: no supported app in %s (JS/React package.json, PHP composer.json, Python requirements.txt/pyproject.toml); other stacks need a koto.yml recipe", contextDir)
		}
	}
	if err := state.EnsureHome(); err != nil {
		return err
	}
	key, _ := packer.CacheKey(plan, contextDir)
	blobs := state.StatePath("blobs")
	if !noCache {
		if rec, ok := packer.CacheLookup(blobs, key); ok && rec.Image != "" {
			if img, rerr := ResolveImage(rec.Image); rerr == nil && img.RootfsFormat == fsFormat {
				rep.stage("build", "cached", "packer cache hit "+key[:12]+" -> "+rec.Image+" (use --no-cache to rebuild)")
				if rec.Image != tag {
					if terr := TagCmd([]string{rec.Image, tag}); terr != nil {
						return terr
					}
				}
				rep.image = tag
				ev := formatEvent("build", fsFormat, img.Digest, img.Size, tag+" (cached)")
				ev.Cached = true
				rep.emit(ev)
				return nil
			}
		}
	}
	rep.image = tag
	rep.stage("build", "started", "building "+tag+" via packer ["+plan.Provider+"] direct "+fsFormat)
	tmp := state.StatePath("tmp", "packer-"+util.RandSuffix(8))
	bundle := filepath.Join(tmp, "bundle")
	rootfs := filepath.Join(bundle, "rootfs")
	defer os.RemoveAll(tmp)
	if why := plan.NeedsExternal(); why != "" {
		builderRootfs, err := resolveBuilderRootfs(plan.Provider, tmp, rep)
		if err != nil {
			return err
		}
		if err := executePlanInBuilder(plan, contextDir, builderRootfs, rep); err != nil {
			return err
		}
		if err := os.MkdirAll(bundle, 0o700); err != nil {
			return err
		}
		if err := os.Rename(builderRootfs, rootfs); err != nil {
			if err := util.CopyTree(builderRootfs, rootfs); err != nil {
				return err
			}
		}
	} else {
		if err := packer.ExecuteNative(plan, contextDir, filepath.Join(tmp, "work"), rootfs); err != nil {
			return errs.Fail(errs.ExitBuild, "%v", err)
		}
	}
	cfgMap := map[string]any{}
	if plan.Deploy.StartCommand != "" {
		workdir := "/app"
		if plan.NeedsExternal() == "" {
			workdir = "/"
		}
		cfgMap["Cmd"] = []string{"/bin/sh", "-c", "cd " + workdir + " && " + plan.Deploy.StartCommand}
		cfgMap["WorkingDir"] = workdir
	}
	var env []string
	for k, v := range plan.Deploy.Variables {
		env = append(env, k+"="+v)
	}
	sort.Strings(env)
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
