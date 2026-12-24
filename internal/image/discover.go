package image

import (
	"path/filepath"
	"sync"

	"github.com/coffeeinit/koto/internal/util"
)

// Two canonical files, split by purpose:
//   - firecracker-build.yml: image build only (rootfs recipe +
//     baked networking.firewall baseline).
//   - firecracker.yml: run VM only (full Firecracker schema +
//     jailer + networks plumbing + mutable networking.firewall).
//
// koto.yml is the legacy mixed alias, still accepted everywhere
// with a one-time deprecation warning.
const (
	CanonicalConfigName      = "firecracker.yml"       // run file
	CanonicalBuildConfigName = "firecracker-build.yml" // build file
)

// ConfigFileCandidates is the run-file search order
// (koto run/apply/compose): canonical first, legacy alias last.
var ConfigFileCandidates = []string{"firecracker.yml", "firecracker.yaml", "koto.yml", "koto.yaml"}

// BuildConfigFileCandidates is the build-file search order
// (koto build/convert, auto-build on run): canonical first.
var BuildConfigFileCandidates = []string{"firecracker-build.yml", "firecracker-build.yaml", "koto.yml", "koto.yaml"}

// IsBuildConfigName reports whether path is a firecracker-build.yml.
func IsBuildConfigName(path string) bool {
	base := filepath.Base(path)
	return base == "firecracker-build.yml" || base == "firecracker-build.yaml"
}

// IsRunConfigName reports whether path is a firecracker.yml run file.
func IsRunConfigName(path string) bool {
	base := filepath.Base(path)
	return base == "firecracker.yml" || base == "firecracker.yaml"
}

// IsLegacyConfigName reports whether path's basename is the legacy
// koto.yml/koto.yaml alias.
func IsLegacyConfigName(path string) bool {
	base := filepath.Base(path)
	return base == "koto.yml" || base == "koto.yaml"
}

var legacyWarnOnce sync.Once

// WarnLegacyConfigName prints the koto.yml deprecation warning to
// stderr, at most once per process, when path uses the legacy name.
// Explicit -f koto.yml warns too; -f firecracker.yml never does.
func WarnLegacyConfigName(path string) {
	if !IsLegacyConfigName(path) {
		return
	}
	legacyWarnOnce.Do(func() {
		util.Logf("warning: %s is deprecated; split it into firecracker-build.yml (image build) + firecracker.yml (run VM) (koto.yml still works as a legacy alias)", filepath.Base(path))
	})
}

// FindConfigFile returns the first run file present in dir
// ("" = current directory) in canonical-first order, or "".
func FindConfigFile(dir string) string {
	return findConfigFile(dir, ConfigFileCandidates)
}

// FindBuildConfigFile returns the first build file present in dir.
func FindBuildConfigFile(dir string) string {
	return findConfigFile(dir, BuildConfigFileCandidates)
}

func findConfigFile(dir string, candidates []string) string {
	for _, cand := range candidates {
		p := cand
		if dir != "" {
			p = filepath.Join(dir, cand)
		}
		if util.FileExists(p) {
			return p
		}
	}
	return ""
}
