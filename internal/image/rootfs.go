package image

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// RemoveInRootfs deletes the paths in remove, except paths listed in keep.
func RemoveInRootfs(root string, remove, keep []string) {
	for _, pattern := range remove {
		pattern = strings.TrimPrefix(pattern, "/")
		matches, _ := filepath.Glob(filepath.Join(root, pattern))
		for _, m := range matches {
			rel, err := filepath.Rel(root, m)
			if err != nil || strings.HasPrefix(rel, "..") {
				continue
			}
			protected := false
			for _, k := range keep {
				k = strings.TrimPrefix(k, "/")
				if rel == k || strings.HasPrefix(rel, k+"/") || strings.HasPrefix(k, rel+"/") {
					protected = true
					break
				}
			}
			if !protected {
				_ = os.RemoveAll(m)
			}
		}
	}
}

// EnsureGuestDirs creates the folders that the guest needs at boot without
// overwriting user symlinks like /init -> /sbin/tini.
func EnsureGuestDirs(root string) {
	for _, d := range []string{"proc", "sys", "dev", "tmp", "run", "etc", "root", "workspace", "var/log", "var/tmp"} {
		_ = os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	_ = os.Chmod(filepath.Join(root, "tmp"), 0o1777)
	_ = os.Chmod(filepath.Join(root, "var/tmp"), 0o1777)
}

// PackRootfs installs /koto-init and packs the read-only squashfs (zstd).
// It leaves any existing /init (e.g. /sbin/tini symlink) untouched.
func PackRootfs(rootDir, outFile string) (string, int64, error) {
	return PackRootfsWithComp(rootDir, outFile, "zstd")
}

// guestInitSource resolves the /koto-init binary baked into images.
func guestInitSource() string {
	if src := os.Getenv("KOTO_INIT_BIN"); src != "" {
		return src
	}
	cand := filepath.Join(filepath.Dir(util.SelfPath()), "koto-init")
	if util.FileExists(cand) {
		return cand
	}
	if util.FileExists("/usr/local/bin/koto-init") {
		return "/usr/local/bin/koto-init"
	}
	return util.SelfPath()
}

// guestInitDigest is the sha256 of the current /koto-init; a pulled
// image stamped with a different digest was packed by an older koto
// and is re-packed on pull so guests get the current init.
func guestInitDigest() string {
	d, err := util.SHA256File(guestInitSource())
	if err != nil {
		return ""
	}
	return d
}

func installGuestInit(rootDir string) error {
	src := guestInitSource()
	if err := util.CopyFile(src, filepath.Join(rootDir, "koto-init"), 0o755); err != nil {
		return errs.Fail(errs.ExitBuild, "install /koto-init: %v", err)
	}
	return nil
}

// PackRootfsWithComp installs /koto-init and packs a read-only squashfs image with the chosen compression.
func PackRootfsWithComp(rootDir, outFile, comp string) (string, int64, error) {
	if comp == "" {
		comp = "zstd"
	}
	if comp != "zstd" && comp != "gzip" && comp != "xz" && comp != "lz4" {
		return "", 0, errs.Fail(errs.ExitUsage, "invalid squashfs_comp %q (want zstd, gzip, xz, or lz4)", comp)
	}
	if err := installGuestInit(rootDir); err != nil {
		return "", 0, err
	}
	// Fresh identity per VM: never bake the build machine's
	// machine-id / SSH host keys / hostname / RNG seed into an
	// image every clone would share (see ReseedRootfsIdentity).
	if _, err := ReseedRootfsIdentity(rootDir); err != nil {
		return "", 0, errs.Fail(errs.ExitBuild, "reseed rootfs identity: %v", err)
	}
	if _, err := util.LookTool("mksquashfs"); err != nil {
		return "", 0, err
	}
	epoch, err := squashfsEpoch()
	if err != nil {
		return "", 0, err
	}
	// Deterministic packing (see squashfs.go): same tree in, same
	// digest out, regardless of build time or host.
	args := filterSquashfsArgs(squashfsArgs(rootDir, outFile, comp, epoch), mksquashfsHelp())
	cmd := exec.Command("mksquashfs", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", 0, errs.Fail(errs.ExitBuild, "mksquashfs: %v\n%s", err, strings.TrimSpace(string(out)))
	}
	return rootfsDigestAndSize(outFile)
}

// PackRootfsExt4 installs /koto-init and packs an ext4 rootfs image.
func PackRootfsExt4(rootDir, outFile string, sizeMiB int) (string, int64, error) {
	if err := installGuestInit(rootDir); err != nil {
		return "", 0, err
	}
	if _, err := ReseedRootfsIdentity(rootDir); err != nil {
		return "", 0, errs.Fail(errs.ExitBuild, "reseed rootfs identity: %v", err)
	}
	if _, err := util.LookTool("mkfs.ext4"); err != nil {
		return "", 0, err
	}
	// Headroom: databases init inside the root (postgres initdb,
	// mariadb-install-db) need far more than a few MiB; 64MiB made
	// ext4-inside DBs die with "No space left on device". Sparse
	// per-VM clones keep the apparent size cheap on disk.
	// Declared size: is exact (YAML is truth; never auto-upsize).
	// Unset keeps the content+1GiB headroom default.
	neededMiB := sizeMiB
	if neededMiB <= 0 {
		neededMiB = int(util.DirSize(rootDir)>>20) + 1024
	} else if contentMiB := int(util.DirSize(rootDir) >> 20); contentMiB > neededMiB {
		return "", 0, errs.Fail(errs.ExitBuild, "rootfs content %dMiB exceeds declared size %dMiB; raise size: in the build YAML", contentMiB, neededMiB)
	}
	if err := util.RunTool("mkfs.ext4", "-q", "-F", "-d", rootDir, outFile, fmt.Sprintf("%dM", neededMiB)); err != nil {
		return "", 0, err
	}
	return rootfsDigestAndSize(outFile)
}

func rootfsDigestAndSize(outFile string) (string, int64, error) {
	digest, err := util.SHA256File(outFile)
	if err != nil {
		return "", 0, errs.Fail(errs.ExitBuild, "digest: %v", err)
	}
	st, err := os.Stat(outFile)
	if err != nil {
		return "", 0, errs.Fail(errs.ExitBuild, "stat rootfs: %v", err)
	}
	return digest, st.Size(), nil
}

// OCIConfig is the subset of the Docker/OCI image config that koto maps.
type OCIConfig struct {
	Config struct {
		Env          []string          `json:"Env"`
		Cmd          []string          `json:"Cmd"`
		Entrypoint   []string          `json:"Entrypoint"`
		User         string            `json:"User"`
		WorkingDir   string            `json:"WorkingDir"`
		ExposedPorts map[string]any    `json:"ExposedPorts"`
		Volumes      map[string]any    `json:"Volumes"`
		Labels       map[string]string `json:"Labels"`
		StopSignal   string            `json:"StopSignal"`
	} `json:"config"`
}

// ConfigFromOCI maps an OCI config to an ImageConfig, preserving Labels (e.g. template.*).
func ConfigFromOCI(c OCIConfig) ImageConfig {
	ic := ImageConfig{
		Env:        c.Config.Env,
		Cmd:        c.Config.Cmd,
		Entrypoint: c.Config.Entrypoint,
		User:       c.Config.User,
		WorkingDir: c.Config.WorkingDir,
		StopSignal: c.Config.StopSignal,
		Labels:     c.Config.Labels,
	}
	for p := range c.Config.ExposedPorts {
		ic.Exposed = append(ic.Exposed, p)
	}
	sort.Strings(ic.Exposed)
	for v := range c.Config.Volumes {
		ic.Volumes = append(ic.Volumes, v)
	}
	sort.Strings(ic.Volumes)
	ic.Policy = PolicyFromLabels(ic.Labels)
	return ic
}
