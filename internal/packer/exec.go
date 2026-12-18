package packer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// CacheKey hashes canonical plan JSON + digests of local input files.
func CacheKey(p *Plan, contextDir string) (string, error) {
	h := sha256.New()
	b, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	h.Write(b)
	var files []string
	_ = filepath.WalkDir(contextDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() {
			rel, _ := filepath.Rel(contextDir, path)
			files = append(files, rel)
		}
		return nil
	})
	sort.Strings(files)
	for _, rel := range files {
		f, err := os.Open(filepath.Join(contextDir, rel))
		if err != nil {
			continue
		}
		fh := sha256.New()
		_, _ = io.Copy(fh, f)
		_ = f.Close()
		fmt.Fprintf(h, "\n%s %s", rel, hex.EncodeToString(fh.Sum(nil)))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type CacheRecord struct {
	Key      string `json:"key"`
	Provider string `json:"provider,omitempty"`
	Image    string `json:"image,omitempty"`
	Digest   string `json:"digest,omitempty"`
}

func CacheLookup(blobsDir, key string) (*CacheRecord, bool) {
	b, err := os.ReadFile(filepath.Join(blobsDir, "packer", key+".json"))
	if err != nil {
		return nil, false
	}
	var r CacheRecord
	if json.Unmarshal(b, &r) != nil || r.Key != key {
		return nil, false
	}
	return &r, true
}

func CacheStore(blobsDir string, r CacheRecord) error {
	dir := filepath.Join(blobsDir, "packer")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(r)
	return os.WriteFile(filepath.Join(dir, r.Key+".json"), b, 0o600)
}

// ExecuteNative assembles deploy rootfs at outRootfs using only safe
// operations. Caller must check NeedsExternal first.
func ExecuteNative(p *Plan, contextDir, workDir, outRootfs string) error {
	if why := p.NeedsExternal(); why != "" {
		return fmt.Errorf("native packer cannot run plan: %s", why)
	}
	stepDirs := map[string]string{}
	for _, st := range p.Steps {
		dir := filepath.Join(workDir, "step-"+st.Name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		for _, in := range st.Inputs {
			if err := applyInput(in, contextDir, stepDirs, dir); err != nil {
				return fmt.Errorf("step %q: %w", st.Name, err)
			}
		}
		for _, c := range st.Commands {
			switch c.Kind {
			case "copy":
				if err := copyTree(filepath.Join(dir, strings.TrimPrefix(c.Src, "/")), filepath.Join(dir, strings.TrimPrefix(c.Dest, "/"))); err != nil {
					// src may be context-relative
					if err2 := copyTree(filepath.Join(contextDir, c.Src), filepath.Join(dir, strings.TrimPrefix(c.Dest, "/"))); err2 != nil {
						return fmt.Errorf("step %q copy %s: %w", st.Name, c.Src, err)
					}
				}
			case "file":
				dst := filepath.Join(dir, strings.TrimPrefix(c.Path, "/"))
				if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
					return err
				}
				mode := os.FileMode(c.Mode)
				if mode == 0 {
					mode = 0o644
				}
				if err := os.WriteFile(dst, []byte(c.Body), mode); err != nil {
					return err
				}
			case "path":
				// recorded via deploy paths; no fs action
			}
		}
		stepDirs[st.Name] = dir
	}
	if err := os.MkdirAll(outRootfs, 0o755); err != nil {
		return err
	}
	inputs := p.Deploy.Inputs
	if len(inputs) == 0 && len(p.Steps) > 0 {
		inputs = []Input{{Step: p.Steps[len(p.Steps)-1].Name}}
	}
	for _, in := range inputs {
		if err := applyInput(in, contextDir, stepDirs, outRootfs); err != nil {
			return fmt.Errorf("deploy: %w", err)
		}
	}
	return nil
}

func applyInput(in Input, contextDir string, stepDirs map[string]string, dst string) error {
	var src string
	switch {
	case in.Local:
		src = contextDir
	case in.Step != "":
		src = stepDirs[in.Step]
	default:
		return fmt.Errorf("unsupported input")
	}
	if len(in.Include) == 0 {
		return copyTreeExclude(src, dst, in.Exclude)
	}
	for _, inc := range in.Include {
		rel := strings.TrimPrefix(inc, "/")
		if err := copyTree(filepath.Join(src, rel), filepath.Join(dst, rel)); err != nil {
			return err
		}
	}
	return nil
}

func copyTreeExclude(src, dst string, exclude []string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		if rel == ".git" || strings.HasPrefix(rel, ".git/") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		for _, ex := range exclude {
			ex = strings.TrimPrefix(ex, "/")
			if rel == ex || strings.HasPrefix(rel, ex+"/") {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			_ = os.Remove(target)
			return os.Symlink(link, target)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyFile(path, target)
	})
}

func copyTree(src, dst string) error {
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return copyFile(src, dst)
	}
	return copyTreeExclude(src, dst, nil)
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, _ := in.Stat()
	mode := os.FileMode(0o644)
	if st != nil {
		mode = st.Mode().Perm()
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
