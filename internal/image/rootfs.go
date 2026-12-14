package image

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/util"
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

// EnsureGuestDirs creates the folders that the guest needs at boot.
func EnsureGuestDirs(root string) {
	for _, d := range []string{"proc", "sys", "dev", "tmp", "run", "etc", "root"} {
		_ = os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	_ = os.Chmod(filepath.Join(root, "tmp"), 0o1777)
}

// PackRootfs installs /koto-init and packs the read-only squashfs (zstd).
// It returns the digest and size of the squashfs file.
func PackRootfs(rootDir, outFile string) (string, int64, error) {
	if err := util.CopyFile(util.SelfPath(), filepath.Join(rootDir, "koto-init"), 0o755); err != nil {
		return "", 0, errs.Fail(errs.ExitBuild, "install /koto-init: %v", err)
	}
	if _, err := util.LookTool("mksquashfs"); err != nil {
		return "", 0, err
	}
	cmd := exec.Command("mksquashfs", rootDir, outFile, "-comp", "zstd", "-noappend", "-no-progress", "-quiet")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", 0, errs.Fail(errs.ExitBuild, "mksquashfs: %v\n%s", err, strings.TrimSpace(string(out)))
	}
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

// ConfigFromOCI maps an OCI config to an ImageConfig.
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
	return ic
}
