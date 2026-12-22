package image

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// BuildStep is one ordered microVM rootfs build instruction compiled from firecracker.yml.
type BuildStep struct {
	Number      int
	Instruction string // FROM, RUN, COPY, SYMLINK, ENV, LABEL, WORKDIR, USER, EXPOSE, ENTRYPOINT, CMD, STOPSIGNAL
	Args        string
	Raw         string
}

// BuildOptions controls rootfs packing options during buildLocal.
type BuildOptions struct {
	SizeMiB      int
	SquashfsComp string
	Progress     *progressReporter
	// FirewallSummary is printed in build output so deny-by-default
	// is visible (empty = compute deny-default line).
	FirewallSummary string
	// Policy is baked into the image record (nil = deny-default policy).
	Policy *ImagePolicy
}

// ParseBuildSteps parses ordered Koto YAML step strings (e.g. "RUN ...", "COPY a b", "SYMLINK tgt link").
func ParseBuildSteps(lines []string) []BuildStep {
	var steps []BuildStep
	for _, raw := range lines {
		stmt := strings.TrimSpace(raw)
		if stmt == "" || strings.HasPrefix(stmt, "#") {
			continue
		}
		fields := strings.Fields(stmt)
		if len(fields) == 0 {
			continue
		}
		instr := strings.ToUpper(fields[0])
		args := strings.TrimSpace(stmt[len(fields[0]):])
		steps = append(steps, BuildStep{
			Number:      len(steps) + 1,
			Instruction: instr,
			Args:        args,
			Raw:         stmt,
		})
	}
	return steps
}

// StepsFromYMLImage compiles a declarative firecracker.yml images.<name> spec into ordered microVM build steps.
func StepsFromYMLImage(yi YMLImage) []BuildStep {
	sub := func(v string) string { return SubstituteBuildArgs(v, yi.Args) }
	var raw []string
	if yi.From != "" {
		raw = append(raw, "FROM "+sub(yi.From))
	}
	if len(yi.Packages) > 0 {
		raw = append(raw, "RUN apk add --no-cache "+sub(strings.Join(yi.Packages, " ")))
	}
	for _, cp := range yi.Copy {
		step := "COPY "
		if cp.Mode != "" {
			step += "--chmod=" + cp.Mode + " "
		}
		if cp.Chown != "" {
			step += "--chown=" + cp.Chown + " "
		}
		raw = append(raw, step+sub(cp.Src)+" "+sub(cp.Dst))
	}
	if len(yi.Symlinks) > 0 {
		links := make([]string, 0, len(yi.Symlinks))
		for k := range yi.Symlinks {
			links = append(links, k)
		}
		sort.Strings(links)
		for _, linkPath := range links {
			raw = append(raw, "SYMLINK "+yi.Symlinks[linkPath]+" "+linkPath)
		}
	}
	for _, cmd := range yi.Run {
		raw = append(raw, "RUN "+sub(cmd))
	}
	for _, st := range yi.Steps {
		raw = append(raw, sub(st))
	}
	if len(yi.Volumes) > 0 {
		raw = append(raw, "VOLUME "+strings.Join(yi.Volumes, " "))
	}
	if yi.Healthcheck != "" {
		raw = append(raw, "HEALTHCHECK "+yi.Healthcheck)
	}
	if len(yi.Exposed) > 0 {
		raw = append(raw, "EXPOSE "+strings.Join(yi.Exposed, " "))
	}
	if len(yi.Env) > 0 {
		ek := make([]string, 0, len(yi.Env))
		for k := range yi.Env {
			ek = append(ek, k)
		}
		sort.Strings(ek)
		for _, k := range ek {
			raw = append(raw, fmt.Sprintf("ENV %s=%s", k, sub(yi.Env[k])))
		}
	}
	if len(yi.Labels) > 0 {
		lk := make([]string, 0, len(yi.Labels))
		for k := range yi.Labels {
			lk = append(lk, k)
		}
		sort.Strings(lk)
		for _, k := range lk {
			raw = append(raw, fmt.Sprintf("LABEL %s=%q", k, yi.Labels[k]))
		}
	}
	if yi.Workdir != "" {
		raw = append(raw, "WORKDIR "+yi.Workdir)
	}
	if yi.User != "" {
		raw = append(raw, "USER "+yi.User)
	}
	if yi.StopSignal != "" {
		raw = append(raw, "STOPSIGNAL "+yi.StopSignal)
	}
	if len(yi.Entrypoint) > 0 {
		b, _ := json.Marshal(yi.Entrypoint)
		raw = append(raw, "ENTRYPOINT "+string(b))
	}
	if len(yi.Cmd) > 0 {
		b, _ := json.Marshal(yi.Cmd)
		raw = append(raw, "CMD "+string(b))
	}
	return ParseBuildSteps(raw)
}

// StepsFromLegacyYML converts a legacy single-image `version: 1` firecracker.yml into ordered microVM BuildSteps.
func StepsFromLegacyYML(y *KotoYML) []BuildStep {
	if y == nil || y.SourceImage == "" {
		return nil
	}
	return StepsFromYMLImage(YMLImage{
		Name:       y.Name,
		From:       y.SourceImage,
		Kernel:     y.SourceKernel,
		Labels:     map[string]string{},
		Env:        y.Environment,
		Cmd:        y.Command,
		Entrypoint: y.Entrypoint,
		User:       y.User,
		Workdir:    y.WorkingDir,
		StopSignal: y.StopSignal,
	})
}

// contextTransferSize sums build-context file sizes honouring
// .kotoignore and always skipping .git, for the BuildKit-style
// "transferring context" line. Best-effort: unreadable entries are
// skipped here and reported properly by the COPY step itself.
func contextTransferSize(contextDir string) int64 {
	pats := loadKotoIgnore(contextDir)
	var total int64
	_ = filepath.WalkDir(contextDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(contextDir, path)
		if rerr != nil || rel == "." {
			return nil
		}
		if rel == ".git" || strings.HasPrefix(rel, ".git"+string(os.PathSeparator)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if kotoIgnored(pats, rel, d.IsDir()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			if info, ierr := d.Info(); ierr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// copySourceInContext resolves a COPY source and proves it stays
// inside the build context: lexical ".." escapes, the old prefix bug
// (/x/app admitting /x/app-evil), and symlinks pointing outside are
// all rejected.
func copySourceInContext(contextDir, sRel string) (string, error) {
	ctxAbs, err := filepath.Abs(contextDir)
	if err != nil {
		return "", err
	}
	srcAbs := filepath.Clean(filepath.Join(ctxAbs, sRel))
	rel, err := filepath.Rel(ctxAbs, srcAbs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", errs.Fail(errs.ExitBuild, "copy path %q escapes build context", sRel)
	}
	if resolved, rerr := filepath.EvalSymlinks(srcAbs); rerr == nil {
		ctxResolved, cerr := filepath.EvalSymlinks(ctxAbs)
		if cerr != nil {
			ctxResolved = ctxAbs
		}
		rrel, rerr := filepath.Rel(ctxResolved, resolved)
		if rerr != nil || rrel == ".." || strings.HasPrefix(rrel, ".."+string(os.PathSeparator)) {
			return "", errs.Fail(errs.ExitBuild, "copy path %q escapes build context (symlink to %s)", sRel, resolved)
		}
		return resolved, nil
	}
	return srcAbs, nil
}

// buildLocal executes a Koto YAML image recipe step-by-step using Koto's own rootfs engine
// (no external Docker/Buildah daemon or Dockerfile required), printing
// Docker BuildKit-style progress: [+] Building header, [internal]
// lines, [stage-0 i/N] steps with measured times, => # subprocess
// output, exporting/naming. Plain append-only, no ANSI codes.
func buildLocal(ref ImageRef, srcName, contextDir, fsFormat, kernelRef string, steps []BuildStep, labels, stripPaths, keepPaths []string, y *KotoYML, opts BuildOptions) error {
	rep := opts.Progress
	if rep == nil {
		rep = humanReporter("build")
	}
	if rep.image == "" {
		rep.image = ref.String()
	}
	if fsFormat == "ext4" {
		if _, err := util.LookTool("mkfs.ext4"); err != nil {
			return err
		}
	} else {
		if _, err := util.LookTool("mksquashfs"); err != nil {
			return err
		}
	}
	if err := state.EnsureHome(); err != nil {
		return err
	}
	tmp := state.StatePath("tmp", "kotobuild-"+util.RandSuffix(8))
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer os.RemoveAll(tmp)
	rootDir := filepath.Join(tmp, "rootfs")

	ic := ImageConfig{Labels: map[string]string{}}
	history := make([]HistoryStep, 0, len(steps)+2)
	totalSteps := len(steps) + 2 // stage steps + INSTALL /koto-init + PACK

	ymlName := filepath.Base(srcName)
	if ymlName == "." || ymlName == "/" || ymlName == "" {
		ymlName = CanonicalConfigName
	}
	_, ignoreErr := os.Stat(filepath.Join(contextDir, ".kotoignore"))
	hasIgnore := ignoreErr == nil
	internalTotal := 3 // load definition, transferring firecracker.yml, transferring context
	if hasIgnore {
		internalTotal++
	}
	// Header total: internal + stage steps + firewall + exporting + naming.
	rep.beginBuild(internalTotal + totalSteps + 4)
	t0 := time.Now()
	rep.internal("load build definition from "+ymlName, time.Since(t0))
	var ymlSize int64
	if st, serr := os.Stat(srcName); serr == nil {
		ymlSize = st.Size()
	}
	rep.internal(fmt.Sprintf("transferring %s: %s", ymlName, formatTransferSize(ymlSize)), 0)
	if hasIgnore {
		rep.internal("load .kotoignore", 0)
	}
	tCtx := time.Now()
	ctxSize := contextTransferSize(contextDir)
	rep.internal(fmt.Sprintf("transferring context: %s", formatTransferSize(ctxSize)), time.Since(tCtx))
	fwSummary := opts.FirewallSummary
	if fwSummary == "" {
		fwSummary = "networking: deny (in: deny, out: deny) — nothing goes out unless networking allow_out lists it in firecracker.yml"
	}
	rep.plain("networking", fwSummary, 0)
	for _, st := range steps {
		if st.Instruction == "RUN" {
			// Honesty: build steps are NOT firewalled. packages/run
			// execute in a chroot on the host kernel with host
			// network + host DNS. The baked policy governs the
			// running VM only. Trusted recipes only at build time.
			rep.plain("warning", "build steps (packages/run) run in a host chroot with HOST network — not firewalled; baked policy applies to the running VM. Trusted firecracker.yml only", 0)
			break
		}
	}
	if opts.Policy != nil && opts.Policy.Default == "nat" {
		rep.plain("warning", "this image bakes networking: allow-all (OPEN outbound, explicit user decision); every VM from it can reach the internet unless run narrows it", 0)
	}

	for _, st := range steps {
		stepStart := time.Now()
		stepCached := false
		switch st.Instruction {
		case "FROM":
			fields := strings.Fields(st.Args)
			idx := 0
			for idx < len(fields) && strings.HasPrefix(fields[idx], "--") {
				idx++
			}
			if idx >= len(fields) {
				return errs.Fail(errs.ExitBuild, "invalid from in %s", srcName)
			}
			baseName := ResolveDistrolessRef(fields[idx])
			if baseName == "scratch" {
				if err := os.MkdirAll(rootDir, 0o755); err != nil {
					return errs.Fail(errs.ExitBuild, "%v", err)
				}
				break
			}
			baseImg, cached, err := resolveOrPullBase(baseName, rep)
			if err != nil {
				return err
			}
			stepCached = cached
			if err := extractRootfsToDir(baseImg, rootDir); err != nil {
				return err
			}
			ic = baseImg.Config
			if ic.Labels == nil {
				ic.Labels = map[string]string{}
			}
			if IsDistrolessRef(fields[idx]) {
				ic.Labels["org.koto.image-type"] = "distroless"
				if ic.User == "" {
					ic.User = "65532:65532"
				}
			}
			if kernelRef == "" && baseImg.Kernel != "" {
				kernelRef = baseImg.Kernel
			}
		case "COPY", "ADD":
			parts := strings.Fields(st.Args)
			var srcList []string
			var chmodMode, chownSpec string
			for _, p := range parts {
				switch {
				case strings.HasPrefix(p, "--chmod="):
					chmodMode = strings.TrimPrefix(p, "--chmod=")
				case strings.HasPrefix(p, "--chown="):
					chownSpec = strings.TrimPrefix(p, "--chown=")
				case !strings.HasPrefix(p, "--"):
					srcList = append(srcList, p)
				}
			}
			if len(srcList) < 2 {
				return errs.Fail(errs.ExitBuild, "invalid %s %q", st.Instruction, st.Args)
			}
			dstRel := strings.TrimPrefix(filepath.Clean("/"+srcList[len(srcList)-1]), "/")
			dstAbs := filepath.Join(rootDir, dstRel)
			for _, sRel := range srcList[:len(srcList)-1] {
				srcAbs, cerr := copySourceInContext(contextDir, sRel)
				if cerr != nil {
					return cerr
				}
				info, err := os.Stat(srcAbs)
				if err != nil {
					return errs.Fail(errs.ExitBuild, "copy %s: %v", sRel, err)
				}
				if info.IsDir() {
					if err := copyContextDir(contextDir, srcAbs, dstAbs, loadKotoIgnore(contextDir)); err != nil {
						return errs.Fail(errs.ExitBuild, "copy dir: %v", err)
					}
				} else {
					if err := os.MkdirAll(filepath.Dir(dstAbs), 0o755); err != nil {
						return errs.Fail(errs.ExitBuild, "%v", err)
					}
					if err := util.CopyFile(srcAbs, dstAbs, info.Mode()); err != nil {
						return errs.Fail(errs.ExitBuild, "copy file: %v", err)
					}
				}
			}
			if chmodMode != "" {
				mode, merr := strconv.ParseUint(chmodMode, 8, 32)
				if merr != nil {
					return errs.Fail(errs.ExitBuild, "copy --chmod=%s: not octal", chmodMode)
				}
				if err := os.Chmod(dstAbs, os.FileMode(mode)); err != nil {
					return errs.Fail(errs.ExitBuild, "copy chmod: %v", err)
				}
			}
			if chownSpec != "" {
				uidS, gidS, _ := strings.Cut(chownSpec, ":")
				uid, uerr := strconv.Atoi(uidS)
				gid, gerr := strconv.Atoi(gidS)
				if uerr != nil || gerr != nil {
					return errs.Fail(errs.ExitBuild, "copy --chown=%s: want uid:gid numbers", chownSpec)
				}
				if err := os.Chown(dstAbs, uid, gid); err != nil {
					return errs.Fail(errs.ExitBuild, "copy chown: %v", err)
				}
			}
		case "RUN":
			shellCmd := st.Args
			if strings.HasPrefix(shellCmd, "[") {
				var arr []string
				if json.Unmarshal([]byte(shellCmd), &arr) == nil && len(arr) > 0 {
					shellCmd = strings.Join(arr, " ")
				}
			}

			if os.Geteuid() != 0 {
				return errs.Fail(errs.ExitHost, "firecracker.yml run/packages steps execute inside chroot rootfs and require root privileges (re-run with sudo)")
			}

			// Prepare DNS configuration for the build chroot.
			resolvConf := filepath.Join(rootDir, "etc", "resolv.conf")

			if err := os.MkdirAll(filepath.Dir(resolvConf), 0755); err != nil {
				return errs.Fail(errs.ExitBuild, "create chroot DNS directory: %v", err)
			}

			// Preserve the existing resolver file, if one exists.
			originalDNS, readErr := os.ReadFile(resolvConf)
			dnsExisted := readErr == nil

			if readErr != nil && !os.IsNotExist(readErr) {
				return errs.Fail(errs.ExitBuild, "read existing chroot DNS config: %v", readErr)
			}

			// Copy the host resolver configuration into the chroot.
			hostDNS, err := os.ReadFile("/etc/resolv.conf")
			if err != nil {
				return errs.Fail(errs.ExitBuild, "read host DNS config: %v", err)
			}

			if err := os.WriteFile(resolvConf, hostDNS, 0644); err != nil {
				return errs.Fail(errs.ExitBuild, "write chroot DNS config: %v", err)
			}

			// Run the build command inside the chroot.
			cmd := exec.Command("chroot", rootDir, "/bin/sh", "-c", shellCmd)
			// Scrub host env: build steps must not inherit
			// KOTO_TOKEN or other host secrets.
			cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "TERM=dumb"}
			for _, k := range []string{"LANG", "LC_ALL", "http_proxy", "https_proxy", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "no_proxy"} {
				if v, ok := os.LookupEnv(k); ok {
					cmd.Env = append(cmd.Env, k+"="+v)
				}
			}
			outW := newLinePrefixWriter(rep.w)
			errW := newLinePrefixWriter(os.Stderr)
			cmd.Stdout, cmd.Stderr = outW, errW
			if rep.json {
				// Keep stdout pure NDJSON; guest build output goes to stderr.
				cmd.Stdout = errW
			}
			runErr := cmd.Run()
			outW.Flush()
			errW.Flush()

			// Restore the original resolver file.
			if dnsExisted {
				if err := os.WriteFile(resolvConf, originalDNS, 0644); err != nil {
					return errs.Fail(errs.ExitBuild, "restore chroot DNS config: %v", err)
				}
			} else {
				if err := os.Remove(resolvConf); err != nil && !os.IsNotExist(err) {
					return errs.Fail(errs.ExitBuild, "remove temporary chroot DNS config: %v", err)
				}
			}

			if runErr != nil {
				return errs.Fail(errs.ExitBuild, "run step failed: %v", runErr)
			}
		case "SYMLINK":
			fields := strings.Fields(st.Args)
			if len(fields) != 2 {
				return errs.Fail(errs.ExitBuild, "invalid SYMLINK %q (expected TARGET LINK)", st.Args)
			}
			linkRel := strings.TrimPrefix(filepath.Clean("/"+fields[1]), "/")
			linkAbs := filepath.Join(rootDir, linkRel)
			if err := os.MkdirAll(filepath.Dir(linkAbs), 0o755); err != nil {
				return errs.Fail(errs.ExitBuild, "%v", err)
			}
			_ = os.RemoveAll(linkAbs)
			if err := os.Symlink(fields[0], linkAbs); err != nil {
				return errs.Fail(errs.ExitBuild, "SYMLINK %s -> %s: %v", linkRel, fields[0], err)
			}
		case "ENV":
			for _, kv := range parseKVArgs(st.Args) {
				if k, val, ok := strings.Cut(kv, "="); ok {
					ic.Env = append(util.RemoveEnvPrefix(ic.Env, k+"="), k+"="+val)
				}
			}
		case "LABEL":
			for _, kv := range parseKVArgs(st.Args) {
				if k, val, ok := strings.Cut(kv, "="); ok {
					ic.Labels[k] = val
				}
			}
		case "WORKDIR":
			ic.WorkingDir = st.Args
		case "USER":
			ic.User = st.Args
		case "STOPSIGNAL":
			ic.StopSignal = st.Args
		case "EXPOSE":
			ic.Exposed = append(ic.Exposed, strings.Fields(st.Args)...)
		case "VOLUME":
			ic.Volumes = append(ic.Volumes, strings.Fields(st.Args)...)
		case "HEALTHCHECK":
			ic.Healthcheck = st.Args
		case "ENTRYPOINT":
			ic.Entrypoint = parseStepCommand(st.Args)
		case "CMD":
			ic.Cmd = parseStepCommand(st.Args)
		default:
			return errs.Fail(errs.ExitBuild, "unknown build step %q in %s (supported: FROM COPY ADD RUN SYMLINK ENV LABEL WORKDIR USER STOPSIGNAL EXPOSE VOLUME HEALTHCHECK ENTRYPOINT CMD)", st.Raw, srcName)
		}
		rep.buildStep(st.Number, totalSteps, st.Raw, time.Since(stepStart), stepCached)
		history = append(history, HistoryStep{Step: st.Raw, Size: util.DirSize(rootDir)})
	}

	var filterRemove, filterKeep []string
	if y != nil {
		filterRemove = append(filterRemove, y.FilterRemove...)
		filterKeep = append(filterKeep, y.FilterKeep...)
	}
	filterRemove = append(filterRemove, stripPaths...)
	filterKeep = append(filterKeep, keepPaths...)
	if len(filterRemove) > 0 {
		RemoveInRootfs(rootDir, filterRemove, filterKeep)
	}
	EnsureGuestDirs(rootDir)

	rep.buildStep(len(steps)+1, totalSteps, "INSTALL /koto-init (preserving any /init symlink)", 0, false)
	history = append(history, HistoryStep{Step: "install /koto-init", Size: 0})

	var outRootfs, stepLabel string
	var digest string
	var size int64
	var err error
	packStart := time.Now()
	if fsFormat == "ext4" {
		outRootfs = filepath.Join(tmp, "rootfs.ext4")
		digest, size, err = PackRootfsExt4(rootDir, outRootfs, opts.SizeMiB)
		stepLabel = "pack ext4"
	} else {
		comp := opts.SquashfsComp
		if comp == "" {
			comp = "zstd"
		}
		outRootfs = filepath.Join(tmp, "rootfs.squashfs")
		digest, size, err = PackRootfsWithComp(rootDir, outRootfs, comp)
		stepLabel = "pack squashfs (" + comp + ")"
	}
	if err != nil {
		return err
	}
	packRaw := "PACK rootfs." + fsFormat
	if fsFormat != "ext4" {
		comp := opts.SquashfsComp
		if comp == "" {
			comp = "zstd"
		}
		packRaw += " (" + comp + ")"
	}
	rep.buildStep(totalSteps, totalSteps, packRaw, time.Since(packStart), false)
	history = append(history, HistoryStep{Step: stepLabel, Size: size})

	for _, l := range labels {
		if k, val, ok := strings.Cut(l, "="); ok {
			ic.Labels[k] = val
		}
	}
	ApplyYMLRuntime(&ic, y)
	pol := opts.Policy
	if pol == nil {
		pol = &ImagePolicy{Default: "deny", Jailer: true, Seccomp: "advanced"}
	}
	pol.RootfsFormat = fsFormat
	pol.Exposed = append([]string{}, ic.Exposed...)
	if pol.User == "" {
		pol.User = ic.User
	}
	ic.Policy = pol
	img := &Image{
		Name: ref.Repo, Registry: ref.Registry, Tag: ref.Tag,
		ID: util.ShortDigest(digest), Digest: digest, Size: size,
		Kernel: kernelRef, RootfsFormat: fsFormat,
		Created: util.NowStamp(), Config: ic, History: history, Layers: history,
		GuestInitDigest: guestInitDigest(),
	}
	_ = os.RemoveAll(img.Dir())
	if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	if err := StoreRootfs(outRootfs, img); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	if err := SaveImage(img); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	state.EmitEvent("image", img.Ref().String(), "build", "firecracker.yml")
	rep.plain("isolation", pol.IsolationSummary(), 0)
	rep.plain("export", fmt.Sprintf("exporting to image (%s, %s)", fsFormat, util.HumanSize(size)), 0)
	rep.plain("export", fmt.Sprintf("naming to %s (%s)", img.Ref().String(), util.ShortDigest(digest)), 0)
	rep.finishBuild()
	rep.emit(formatEvent("build", fsFormat, digest, size,
		fmt.Sprintf("Successfully built %s (%s)  %s", img.Ref().String(), util.ShortDigest(digest), util.HumanSize(size))))
	return nil
}

// resolveOrPullBase returns the base image and whether it was already
// in the local store (truthful CACHED FROM; a pulled base is not).
// Local store first, local archive next, else pull from the public
// registry the ref names (docker.io default, ghcr.io/, quay.io/, ...).
func resolveOrPullBase(baseName string, rep *progressReporter) (*Image, bool, error) {
	// Pull only when the recipe explicitly says so with an
	// oci:// or docker:// scheme in from:. A plain ref must
	// already be in the local store (koto never auto-pulls).
	explicitPull := strings.HasPrefix(baseName, "oci://") || strings.HasPrefix(baseName, "docker://")
	baseName = strings.TrimPrefix(strings.TrimPrefix(baseName, "oci://"), "docker://")
	if strings.HasPrefix(baseName, "oci-archive:") ||
		strings.HasPrefix(baseName, "docker-archive:") ||
		strings.HasPrefix(baseName, "oci-dir:") {
		tmpTag := "koto-base-" + util.RandSuffix(6) + ":latest"
		if err := convertSingleSource(baseName, nil, nil, convertOptions{TargetTag: tmpTag, progress: rep}); err != nil {
			return nil, false, errs.Fail(errs.ExitBuild, "convert base %s: %v", baseName, err)
		}
		img, err := ResolveImage(tmpTag)
		return img, false, err
	}
	if baseImg, err := ResolveImage(baseName); err == nil {
		return baseImg, true, nil
	}
	if pullRef, err := ResolvePullRef(baseName); err == nil {
		if baseImg, err := LoadImage(pullRef); err == nil {
			return baseImg, true, nil
		}
	}
	if !explicitPull {
		return nil, false, errs.Fail(errs.ExitBuild, "base image %s not in local store (koto never auto-pulls); pull it first: koto pull %s, or declare from: oci://%s in the build YAML", baseName, baseName, baseName)
	}
	pullRef, err := ResolvePullRef(baseName)
	if err != nil {
		return nil, false, err
	}
	if rep != nil {
		rep.plain("base-image", "resolve "+baseName+" (not in local store, pulling from "+pullRef.Registry+" via OCI v2)", 0)
	}
	pullArgs := []string{baseName}
	if rep != nil && rep.json {
		pullArgs = []string{"--json", baseName}
	}
	if perr := PullCmd(pullArgs); perr != nil {
		return nil, false, errs.Fail(errs.ExitBuild, "base image %s not found locally and pull from %s failed: %v", baseName, pullRef.Registry, perr)
	}
	if baseImg, err := ResolveImage(baseName); err == nil {
		return baseImg, false, nil
	}
	img, err := LoadImage(pullRef)
	return img, false, err
}

func parseStepCommand(args string) []string {
	t := strings.TrimSpace(args)
	if strings.HasPrefix(t, "[") {
		var arr []string
		if json.Unmarshal([]byte(t), &arr) == nil {
			return arr
		}
	}
	return []string{"/bin/sh", "-c", t}
}

func parseKVArgs(args string) []string {
	var out []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(args); i++ {
		ch := args[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == ' ' || ch == '\t' {
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	if len(out) == 2 && !strings.Contains(out[0], "=") {
		return []string{out[0] + "=" + out[1]}
	}
	return out
}
