package image

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// BuildStep is one ordered microVM rootfs build instruction compiled from koto.yml.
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

// StepsFromYMLImage compiles a declarative koto.yml images.<name> spec into ordered microVM build steps.
func StepsFromYMLImage(yi YMLImage) []BuildStep {
	var raw []string
	if yi.From != "" {
		raw = append(raw, "FROM "+yi.From)
	}
	if len(yi.Packages) > 0 {
		raw = append(raw, "RUN apk add --no-cache "+strings.Join(yi.Packages, " "))
	}
	for _, cp := range yi.Copy {
		raw = append(raw, "COPY "+cp.Src+" "+cp.Dst)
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
		raw = append(raw, "RUN "+cmd)
	}
	raw = append(raw, yi.Steps...)
	if len(yi.Env) > 0 {
		ek := make([]string, 0, len(yi.Env))
		for k := range yi.Env {
			ek = append(ek, k)
		}
		sort.Strings(ek)
		for _, k := range ek {
			raw = append(raw, fmt.Sprintf("ENV %s=%s", k, yi.Env[k]))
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

// StepsFromLegacyYML converts a legacy single-image `version: 1` koto.yml into ordered microVM BuildSteps.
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

// buildLocal executes a Koto YAML image recipe step-by-step using Koto's own rootfs engine
// (no external Docker/Buildah daemon or Dockerfile required), printing Step 1/N .. N/N output.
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
	totalSteps := len(steps) + 2

	for _, st := range steps {
		rep.step("step", st.Number, totalSteps, fmt.Sprintf("Step %d/%d : %s", st.Number, totalSteps, st.Raw))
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
			baseName := fields[idx]
			if baseName == "scratch" {
				if err := os.MkdirAll(rootDir, 0o755); err != nil {
					return errs.Fail(errs.ExitBuild, "%v", err)
				}
				break
			}
			baseImg, err := resolveOrPullBase(baseName, rep)
			if err != nil {
				return err
			}
			if err := extractRootfsToDir(baseImg, rootDir); err != nil {
				return err
			}
			ic = baseImg.Config
			if ic.Labels == nil {
				ic.Labels = map[string]string{}
			}
			if kernelRef == "" && baseImg.Kernel != "" {
				kernelRef = baseImg.Kernel
			}
		case "COPY", "ADD":
			parts := strings.Fields(st.Args)
			var srcList []string
			for _, p := range parts {
				if !strings.HasPrefix(p, "--") {
					srcList = append(srcList, p)
				}
			}
			if len(srcList) < 2 {
				return errs.Fail(errs.ExitBuild, "invalid %s %q", st.Instruction, st.Args)
			}
			dstRel := strings.TrimPrefix(filepath.Clean("/"+srcList[len(srcList)-1]), "/")
			dstAbs := filepath.Join(rootDir, dstRel)
			for _, sRel := range srcList[:len(srcList)-1] {
				srcAbs := filepath.Clean(filepath.Join(contextDir, sRel))
				if !strings.HasPrefix(srcAbs, contextDir) {
					return errs.Fail(errs.ExitBuild, "copy path %q escapes build context", sRel)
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
		case "RUN":
			shellCmd := st.Args
			if strings.HasPrefix(shellCmd, "[") {
				var arr []string
				if json.Unmarshal([]byte(shellCmd), &arr) == nil && len(arr) > 0 {
					shellCmd = strings.Join(arr, " ")
				}
			}

			if os.Geteuid() != 0 {
				return errs.Fail(errs.ExitHost, "koto.yml run/packages steps execute inside chroot rootfs and require root privileges (re-run with sudo)")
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
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if rep.json {
				// Keep stdout pure NDJSON; guest build output goes to stderr.
				cmd.Stdout = os.Stderr
			}
			runErr := cmd.Run()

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
		case "ENTRYPOINT":
			ic.Entrypoint = parseStepCommand(st.Args)
		case "CMD":
			ic.Cmd = parseStepCommand(st.Args)
		}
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

	rep.step("step", len(steps)+1, totalSteps, fmt.Sprintf("Step %d/%d : INSTALL /koto-init (preserving any /init symlink)", len(steps)+1, totalSteps))
	history = append(history, HistoryStep{Step: "install /koto-init", Size: 0})

	var outRootfs, stepLabel string
	var digest string
	var size int64
	var err error
	if fsFormat == "ext4" {
		rep.step("pack", totalSteps, totalSteps, fmt.Sprintf("Step %d/%d : PACK rootfs.ext4", totalSteps, totalSteps))
		outRootfs = filepath.Join(tmp, "rootfs.ext4")
		digest, size, err = PackRootfsExt4(rootDir, outRootfs, opts.SizeMiB)
		stepLabel = "pack ext4"
	} else {
		comp := opts.SquashfsComp
		if comp == "" {
			comp = "zstd"
		}
		rep.step("pack", totalSteps, totalSteps, fmt.Sprintf("Step %d/%d : PACK rootfs.squashfs (%s)", totalSteps, totalSteps, comp))
		outRootfs = filepath.Join(tmp, "rootfs.squashfs")
		digest, size, err = PackRootfsWithComp(rootDir, outRootfs, comp)
		stepLabel = "pack squashfs (" + comp + ")"
	}
	if err != nil {
		return err
	}
	history = append(history, HistoryStep{Step: stepLabel, Size: size})

	for _, l := range labels {
		if k, val, ok := strings.Cut(l, "="); ok {
			ic.Labels[k] = val
		}
	}
	ApplyYMLRuntime(&ic, y)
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
	state.EmitEvent("image", img.Ref().String(), "build", "koto.yml")
	rep.emit(formatEvent("build", fsFormat, digest, size,
		fmt.Sprintf("Successfully built %s (%s)  %s", img.Ref().String(), util.ShortDigest(digest), util.HumanSize(size))))
	return nil
}

func resolveOrPullBase(baseName string, rep *progressReporter) (*Image, error) {
	if strings.HasPrefix(baseName, "oci://") || strings.HasPrefix(baseName, "docker://") ||
		strings.HasPrefix(baseName, "oci-archive:") || strings.HasPrefix(baseName, "docker-archive:") ||
		strings.HasPrefix(baseName, "oci-dir:") {
		tmpTag := "koto-base-" + util.RandSuffix(6) + ":latest"
		if err := convertSingleSource(baseName, nil, nil, convertOptions{TargetTag: tmpTag, progress: rep}); err != nil {
			return nil, errs.Fail(errs.ExitBuild, "convert base %s: %v", baseName, err)
		}
		return ResolveImage(tmpTag)
	}
	if baseImg, err := ResolveImage(baseName); err == nil {
		return baseImg, nil
	}
	if pullRef, err := ResolvePullRef(baseName); err == nil {
		if baseImg, err := LoadImage(pullRef); err == nil {
			return baseImg, nil
		}
	}
	rep.stage("base-image", "progress", " ---> base image "+baseName+" not cached locally; pulling via OCI v2...")
	pullArgs := []string{baseName}
	if rep != nil && rep.json {
		pullArgs = []string{"--json", baseName}
	}
	if perr := PullCmd(pullArgs); perr != nil {
		return nil, errs.Fail(errs.ExitBuild, "base image %s not found locally and pull failed: %v", baseName, perr)
	}
	if baseImg, err := ResolveImage(baseName); err == nil {
		return baseImg, nil
	}
	pullRef, err := ResolvePullRef(baseName)
	if err != nil {
		return nil, err
	}
	return LoadImage(pullRef)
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
