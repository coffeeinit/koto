package apply

// Config-audit fixes: fields that were parsed from firecracker.yml /
// firecracker-build.yml but silently dropped by apply — split-example
// auto-build, service env_file / build:, kernel url/sha256/arch.

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/util"
)

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// wantedImages is every image ref the run file needs: the single-VM
// top-level image: plus each service image:.
func wantedImages(y *image.KotoYML) []string {
	seen := map[string]bool{}
	var out []string
	add := func(ref string) {
		if ref != "" && !seen[ref] {
			seen[ref] = true
			out = append(out, ref)
		}
	}
	add(y.DefaultRun.Image)
	for _, s := range y.Services {
		add(s.Image)
	}
	return out
}

// siblingBuildFile returns the firecracker-build.yml next to the run
// file ("" if none, or if the manifest itself is the build file).
func siblingBuildFile(manifest string) string {
	dir := filepath.Dir(manifest)
	for _, name := range []string{"firecracker-build.yml", "firecracker-build.yaml"} {
		p := filepath.Join(dir, name)
		if p != manifest && util.FileExists(p) {
			return p
		}
	}
	return ""
}

// imageRefMatches reports whether a build-file image name (single
// name:tag or images: key) is the wanted ref (tag defaults latest).
func imageRefMatches(defined, wanted string) bool {
	d, err1 := image.ParseImageRef(defined)
	w, err2 := image.ParseImageRef(wanted)
	if err1 != nil || err2 != nil {
		return defined == wanted
	}
	return d.Repo == w.Repo && d.Tag == w.Tag
}

// buildFileDefinesImage reports whether the build file defines ref
// (top-level single image or images: map).
func buildFileDefinesImage(buildFile, ref string) bool {
	y, err := image.LoadKotoYML(buildFile)
	if err != nil {
		return false
	}
	for _, img := range y.Images {
		if imageRefMatches(img.Name, ref) {
			return true
		}
	}
	return false
}

// ensureSplitImages checks wanted images against the sibling
// firecracker-build.yml (split example). Koto never auto-builds or
// auto-rebuilds: a missing image, or a baked-firewall mismatch with
// run networking, is a plain error naming the build command, unless
// the user explicitly passed apply --build. A service build:
// context is declared in the run YAML itself, so apply builds it
// when missing (apply creates what the YAML declares). Images
// defined in the manifest itself are handled by the images: step.
func ensureSplitImages(y *image.KotoYML, manifest string, allowBuild bool) error {
	baseDir := filepath.Dir(manifest)
	// Service build: <context> — build from that context's
	// firecracker-build.yml when the image is missing.
	for _, s := range y.Services {
		if s.BuildContext == "" || s.Image == "" {
			continue
		}
		if _, err := image.ResolveImage(s.Image); err == nil {
			continue
		}
		ctx := s.BuildContext
		if !filepath.IsAbs(ctx) {
			ctx = filepath.Join(baseDir, ctx)
		}
		bf := siblingBuildFile(filepath.Join(ctx, "firecracker.yml"))
		if bf == "" {
			return errs.Fail(errs.ExitUsage, "service %s: build: %s has no firecracker-build.yml to build %s from", s.Name, s.BuildContext, s.Image)
		}
		util.Outf("image/%s  building from %s (service %s build:)", s.Image, bf, s.Name)
		if err := image.Build([]string{"-f", bf, "-t", s.Image, ctx}); err != nil {
			return err
		}
	}
	bf := siblingBuildFile(manifest)
	if bf == "" {
		// Unknown missing images fail per-service in run (plain
		// error, other services continue), not whole-apply abort.
		return nil
	}
	for _, ref := range wantedImages(y) {
		if img, err := image.ResolveImage(ref); err == nil {
			// Baked firewall vs run-file networking mismatch: plain
			// error, never auto-rebuild. The image is the baked
			// truth; user rebuilds explicitly or fixes the YAML.
			mismatch := false
			for _, s := range y.Services {
				if imageRefMatches(ref, s.Image) && firewallMismatch(s, img) {
					mismatch = true
				}
			}
			if !mismatch {
				continue
			}
			if !allowBuild || !buildFileDefinesImage(bf, ref) {
				return errs.Fail(errs.ExitFailed, "image %s baked firewall differs from run networking in %s (koto never auto-rebuilds); rebuild it: koto build -f %s -t %s %s, or pass apply --build, or fix the networking in YAML", ref, filepath.Base(manifest), bf, ref, baseDir)
			}
			util.Outf("image/%s  rebuilding from %s (--build; baked firewall differs from run networking)", ref, filepath.Base(bf))
			if err := image.Build([]string{"-f", bf, "-t", ref, baseDir}); err != nil {
				return err
			}
			continue
		}
		// Defined in the manifest itself: images: step builds it.
		definedHere := false
		for _, img := range y.Images {
			if imageRefMatches(img.Name, ref) {
				definedHere = true
			}
		}
		if definedHere {
			continue
		}
		if !buildFileDefinesImage(bf, ref) {
			continue // unknown ref: per-service plain error in run
		}
		if !allowBuild {
			return errs.Fail(errs.ExitNotFound, "image %s not in local store (koto never auto-builds); build it: koto build -f %s -t %s %s, or pass apply --build", ref, bf, ref, baseDir)
		}
		util.Outf("image/%s  building from %s (--build; missing locally)", ref, filepath.Base(bf))
		if err := image.Build([]string{"-f", bf, "-t", ref, baseDir}); err != nil {
			return err
		}
	}
	return nil
}

// readEnvFiles reads service env_file: entries (relative to the
// manifest dir). KEY=VALUE lines, # comments, optional export
// prefix and surrounding quotes. Later files win.
func readEnvFiles(baseDir string, files []string) (map[string]string, error) {
	out := map[string]string{}
	for _, f := range files {
		p := f
		if !filepath.IsAbs(p) {
			p = filepath.Join(baseDir, p)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, errs.Fail(errs.ExitUsage, "cannot read env_file %s: %v", f, err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line = strings.TrimPrefix(line, "export ")
			k, v, ok := strings.Cut(line, "=")
			if !ok || strings.TrimSpace(k) == "" {
				return nil, errs.Fail(errs.ExitUsage, "invalid line in env_file %s: %q (want KEY=VALUE)", f, line)
			}
			v = strings.TrimSpace(v)
			if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
				v = v[1 : len(v)-1]
			}
			out[strings.TrimSpace(k)] = v
		}
	}
	return out, nil
}

// checkKernelArch validates kernels.<name>.arch against the host.
func checkKernelArch(k image.YMLKernel) error {
	if k.Arch == "" {
		return nil
	}
	aliases := map[string]string{
		"x86_64": "amd64", "amd64": "amd64",
		"aarch64": "arm64", "arm64": "arm64",
	}
	want, ok := aliases[strings.ToLower(k.Arch)]
	if !ok {
		return errs.Fail(errs.ExitUsage, "kernel %s: invalid arch %q (want amd64|x86_64|arm64|aarch64)", k.Name, k.Arch)
	}
	if want != runtime.GOARCH {
		return errs.Fail(errs.ExitUsage, "kernel %s: arch %q does not match host %s", k.Name, k.Arch, runtime.GOARCH)
	}
	return nil
}

func sha256Matches(digest, want string) bool {
	return strings.EqualFold(strings.TrimPrefix(digest, "sha256:"), strings.TrimPrefix(want, "sha256:"))
}

func verifyFileSHA256(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return errs.Fail(errs.ExitUsage, "cannot read kernel %s: %v", path, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return errs.Fail(errs.ExitFailed, "hash kernel %s: %v", path, err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !sha256Matches(got, want) {
		return errs.Fail(errs.ExitFailed, "kernel %s sha256 mismatch: got %s want %s (refusing to install)", path, got, want)
	}
	return nil
}

// downloadKernel fetches kernels.<name>.url to a temp file. The
// caller verifies sha256 (when set) before installing.
func downloadKernel(k image.YMLKernel) (string, error) {
	if !strings.HasPrefix(k.URL, "https://") && !strings.HasPrefix(k.URL, "http://127.0.0.1") && !strings.HasPrefix(k.URL, "http://localhost") {
		return "", errs.Fail(errs.ExitUsage, "kernel %s: invalid url %q (want https://...; http only for loopback)", k.Name, k.URL)
	}
	if k.SHA256 == "" {
		return "", errs.Fail(errs.ExitUsage, "kernel %s: url: requires sha256: (koto never installs an unverified download)", k.Name)
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Get(k.URL)
	if err != nil {
		return "", errs.Fail(errs.ExitHost, "kernel %s: download %s: %v", k.Name, k.URL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errs.Fail(errs.ExitHost, "kernel %s: download %s: HTTP %d", k.Name, k.URL, resp.StatusCode)
	}
	tmp, err := os.CreateTemp("", "koto-kernel-*")
	if err != nil {
		return "", errs.Fail(errs.ExitFailed, "%v", err)
	}
	defer tmp.Close()
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		os.Remove(tmp.Name())
		return "", errs.Fail(errs.ExitHost, "kernel %s: download %s: %v", k.Name, k.URL, err)
	}
	return tmp.Name(), nil
}

// sameStringSet compares allow lists order-insensitively.
func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, v := range a {
		seen[v]++
	}
	for _, v := range b {
		seen[v]--
		if seen[v] < 0 {
			return false
		}
	}
	return true
}

// firewallMismatch reports whether a service's run-file networking
// differs from the image's baked policy (mode or allow lists).
// Empty service networking inherits baked, never mismatches.
func firewallMismatch(s image.YMLService, img *image.Image) bool {
	if s.NetworkingMode == "" && len(s.EgressAllow) == 0 && len(s.InboundAllow) == 0 {
		return false
	}
	pol := img.Config.Policy
	if pol == nil {
		return true
	}
	if s.NetworkingMode != "" && s.NetworkingMode != pol.Mode() {
		return true
	}
	if len(s.EgressAllow) > 0 && !sameStringSet(s.EgressAllow, pol.AllowOut) {
		return true
	}
	// Run file allow_out: [] with allowlist mode means deny-out;
	// baked non-empty allow_out then mismatches.
	if s.NetworkingMode == "allowlist" && len(s.EgressAllow) == 0 && len(pol.AllowOut) > 0 {
		return true
	}
	if len(s.InboundAllow) > 0 && !sameStringSet(s.InboundAllow, pol.AllowIn) {
		return true
	}
	if s.NetworkingMode == "allowlist" && len(s.InboundAllow) == 0 && len(pol.AllowIn) > 0 {
		return true
	}
	return false
}
