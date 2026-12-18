package image

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// sniffArchiveKind peeks at a tar (optionally gzipped) and reports
// "koto" (image.json), "oci" (oci-layout/index.json), "docker"
// (manifest.json) or "" when unrecognised/unreadable.
func sniffArchiveKind(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") || strings.HasSuffix(path, ".tgz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return ""
		}
		defer gz.Close()
		r = gz
	}
	tr := tar.NewReader(r)
	seen := map[string]bool{}
	for i := 0; i < 64; i++ {
		hdr, err := tr.Next()
		if err != nil {
			break
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		seen[name] = true
		if seen["image.json"] {
			return "koto"
		}
		if seen["oci-layout"] && seen["index.json"] {
			return "oci"
		}
	}
	if seen["manifest.json"] {
		return "docker"
	}
	return ""
}

// rootfsHasFiles reports whether dir contains at least one regular
// file or symlink (scratch images may contain only /app).
func rootfsHasFiles(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}
