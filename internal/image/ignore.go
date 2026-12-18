package image

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/util"
)

// loadKotoIgnore reads .kotoignore from the build context: one glob
// per line, # comments, trailing / for directories, ** not supported.
func loadKotoIgnore(contextDir string) []string {
	b, err := os.ReadFile(filepath.Join(contextDir, ".kotoignore"))
	if err != nil {
		return nil
	}
	var pats []string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		pats = append(pats, filepath.Clean(strings.TrimPrefix(line, "/")))
	}
	return pats
}

func kotoIgnored(pats []string, rel string, isDir bool) bool {
	rel = filepath.Clean(rel)
	for _, p := range pats {
		dirOnly := strings.HasSuffix(p, "/")
		p = strings.TrimSuffix(p, "/")
		if dirOnly && !isDir && !strings.HasPrefix(rel, p+string(os.PathSeparator)) {
			continue
		}
		if rel == p || strings.HasPrefix(rel, p+string(os.PathSeparator)) {
			return true
		}
		if ok, _ := filepath.Match(p, rel); ok {
			return true
		}
		if ok, _ := filepath.Match(p, filepath.Base(rel)); ok && !strings.Contains(p, string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

// copyContextDir copies src into dst honouring .kotoignore patterns
// (relative to contextDir) and always skipping .git.
func copyContextDir(contextDir, src, dst string, pats []string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(contextDir, p)
		if err != nil {
			return err
		}
		if rel == ".git" || strings.HasPrefix(rel, ".git"+string(os.PathSeparator)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if rel != "." && kotoIgnored(pats, rel, d.IsDir()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		out := filepath.Join(dst, strings.TrimPrefix(p, src))
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			_ = os.Remove(out)
			return os.Symlink(target, out)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		return util.CopyFile(p, out, info.Mode())
	})
}
