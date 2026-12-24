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
//  1. firecracker.yml / firecracker.yaml — native deterministic recipe
//  2. packer providers     — JS/React, PHP/composer, Python
//  3. Dockerfile only      — unsupported, error suggesting firecracker.yml/packer
//  4. nothing              — clear error suggesting firecracker.yml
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
	for _, cand := range BuildConfigFileCandidates {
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
		return "", errs.Fail(errs.ExitUsage, "--builder %s removed: koto uses its own packer only (JS/React, PHP, Python) or firecracker.yml; no Railpack/BuildKit", s)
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
	return errs.Fail(errs.ExitUsage, "%s found but Dockerfile builds are not supported (no BuildKit): add a firecracker.yml recipe, or use packer-supported app (JS/React package.json, PHP composer.json, Python requirements.txt/pyproject.toml)", detail)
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

// builderBaseImage is the toolchain rootfs per provider; it must
// already be in the local store (koto pull <base> first).
func builderBaseImage(provider string) string {
	switch provider {
	case "js", "react":
		return "node:22-alpine"
	case "php", "laravel":
		return "php:8.3-cli-alpine"
	case "python", "django", "flask", "fastapi":
		return "python:3.12-alpine"
	}
	return ""
}

// resolveBuilderRootfs returns a writable builder rootfs dir: explicit
// KOTO_BUILDER_ROOTFS, else extracted provider base image from store.
// A missing base image is a plain error (never auto-pulled).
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
		return "", errs.Fail(errs.ExitBuild, "packer builder base %s not in local store (koto never auto-pulls); pull it first: koto pull %s, or set KOTO_BUILDER_ROOTFS to a toolchain rootfs", base, base)
	}
	dst := filepath.Join(tmp, "builder-rootfs")
	if err := extractRootfsToDir(img, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// executePlanInChrootFn is the chroot executor, a var so tests can
// stub it when asserting backend selection.
var executePlanInChrootFn = executePlanInChroot

// executePlanInChroot runs exec steps inside the builder rootfs via a
// root chroot on the host kernel. This is only the labelled fallback
// for hosts without KVM (or KOTO_BUILDER_VM=0 opt-out); on KVM hosts
// executePlanInBuilder dispatches to the builder microVM instead.
// builderRootfs is already prepared (context at /app) by the caller.
func executePlanInChroot(plan *packer.Plan, builderRootfs string, rep *progressReporter) error {
	// DNS for package installs inside chroot.
	if b, err := os.ReadFile("/etc/resolv.conf"); err == nil {
		_ = os.MkdirAll(filepath.Join(builderRootfs, "etc"), 0o755)
		_ = os.WriteFile(filepath.Join(builderRootfs, "etc", "resolv.conf"), b, 0o644)
	}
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
			return errs.Fail(errs.ExitUsage, "packer: no supported app in %s (JS/React package.json, PHP composer.json, Python requirements.txt/pyproject.toml); other stacks need a firecracker.yml recipe", contextDir)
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
		// Fail fast on KOTO_BUILDER_VM=1 without KVM / invalid values,
		// before pulling a builder base we would not use.
		if _, _, err := selectBuilderBackend(); err != nil {
			return err
		}
		builderRootfs, err := resolveBuilderRootfs(plan.Provider, tmp, rep)
		if err != nil {
			return err
		}
		if err := executePlanInBuilder(plan, contextDir, builderRootfs, rep); err != nil {
			return err
		}
		if strings.Contains(plan.Deploy.StartCommand, "busybox httpd") {
			if err := pruneStaticRootfs(builderRootfs); err != nil {
				return err
			}
			rep.stage("build", "pruned", "static runtime: dist + busybox only (node/npm/node_modules/source removed)")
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

// pruneStaticRootfs: tensemi/react runtime was 104MB = node:22-alpine
// rootfs + /app source + node_modules + dist, served by node.
// Static dist needs only busybox httpd + musl libs + dist (~5-10MB squashfs).
func pruneStaticRootfs(root string) error {
	if _, err := os.Stat(filepath.Join(root, "app", "dist", "index.html")); err != nil {
		return errs.Fail(errs.ExitBuild, "static prune: app/dist/index.html missing: %v", err)
	}
	// /app keep dist only, drop source maps
	entries, _ := os.ReadDir(filepath.Join(root, "app"))
	for _, e := range entries {
		if e.Name() != "dist" {
			_ = os.RemoveAll(filepath.Join(root, "app", e.Name()))
		}
	}
	_ = filepath.WalkDir(filepath.Join(root, "app", "dist"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".map") {
			_ = os.Remove(path)
		}
		return nil
	})
	for _, p := range []string{
		"usr/local/lib", "usr/local/include", "usr/local/share", "usr/lib/node_modules",
		"root/.npm", "root/.cache", "root/.node-gyp", "tmp", "var/cache", "var/tmp",
		"usr/share/doc", "usr/share/man", "opt",
	} {
		_ = os.RemoveAll(filepath.Join(root, p))
	}
	for _, p := range []string{"node", "npm", "npx", "yarn", "pnpm", "corepack", "bun"} {
		_ = os.Remove(filepath.Join(root, "usr/local/bin", p))
		_ = os.Remove(filepath.Join(root, "usr/bin", p))
	}
	_ = os.MkdirAll(filepath.Join(root, "tmp"), 0o1777)
	// image-owned init: busybox httpd, no node
	_ = os.MkdirAll(filepath.Join(root, "sbin"), 0o755)
	_ = os.Remove(filepath.Join(root, "sbin", "init"))
	return os.WriteFile(filepath.Join(root, "sbin", "init"),
		[]byte("#!/bin/sh\nmount -t proc proc /proc 2>/dev/null; mount -t sysfs sysfs /sys 2>/dev/null; mount -t devtmpfs devtmpfs /dev 2>/dev/null\nexec busybox httpd -f -p 8080 -h /app/dist\n"), 0o755)
}
