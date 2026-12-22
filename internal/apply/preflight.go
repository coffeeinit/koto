package apply

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/kernel"
)

// preflightPaths lists every missing local path the manifest (and
// sibling build file) references — volume seeds, image copy/context,
// kernel files, env_files — before apply creates anything, so a
// broken example fails once with the full list instead of halfway.
func preflightPaths(y *image.KotoYML, file string) error {
	baseDir := filepath.Dir(file)
	var missing []string
	check := func(kind, name, p string, dir bool) {
		if p == "" || strings.Contains(p, "://") {
			return
		}
		full := p
		if !filepath.IsAbs(full) {
			full = filepath.Join(baseDir, p)
		}
		st, err := os.Stat(full)
		if err != nil || (dir && !st.IsDir()) {
			missing = append(missing, kind+" "+name+": "+p)
		}
	}
	checkImages := func(imgs []image.YMLImage, dir string) {
		saved := baseDir
		baseDir = dir
		for _, img := range imgs {
			check("image context", img.Name, img.Context, true)
			for _, cp := range img.Copy {
				check("image copy", img.Name, cp.Src, false)
			}
		}
		baseDir = saved
	}
	for _, v := range y.Volumes {
		check("volume seed", v.Name, v.Seed, true)
	}
	definedKernels := map[string]bool{}
	for _, k := range y.Kernels {
		definedKernels[k.Name] = true
		if _, err := kernel.Load(k.Name); err == nil {
			continue
		}
		if k.Path != "" {
			check("kernel", k.Name, k.Path, false)
		} else if k.URL == "" && (k.SHA256 != "" || k.Version != "") {
			missing = append(missing, "kernel "+k.Name+": no path: or url:")
		}
	}
	for _, s := range y.Services {
		for _, f := range s.EnvFile {
			check("service env_file", s.Name, f, false)
		}
		check("service build", s.Name, s.BuildContext, true)
		if s.Kernel != "" && !definedKernels[s.Kernel] {
			if _, err := kernel.Load(s.Kernel); err != nil {
				// Path-like or named-but-undefined: either way apply
				// would fail at VM start; list it now.
				if strings.ContainsAny(s.Kernel, "/.") {
					check("service kernel", s.Name, s.Kernel, false)
				} else {
					missing = append(missing, "service kernel "+s.Name+": "+s.Kernel+" (not in kernels: and not installed)")
				}
			}
		}
		if s.Firecracker != nil && s.Firecracker.Boot != nil {
			check("service kernel", s.Name, s.Firecracker.Boot.KernelImagePath, false)
			check("service initrd", s.Name, s.Firecracker.Boot.InitrdPath, false)
		}
		check("service initrd", s.Name, s.Initrd, false)
	}
	checkImages(y.Images, baseDir)
	if bf := siblingBuildFile(file); bf != "" {
		if by, err := image.LoadKotoYML(bf); err == nil {
			checkImages(by.Images, filepath.Dir(bf))
		}
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	missing = slices.Compact(missing)
	return errs.Fail(errs.ExitUsage, "apply preflight: %d missing path(s), nothing created:\n  %s", len(missing), strings.Join(missing, "\n  "))
}
