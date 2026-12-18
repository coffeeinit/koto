package image

import (
	"archive/tar"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTar(t *testing.T, entries map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "img.tar")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(f)
	for name, body := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSniffArchiveKind(t *testing.T) {
	if got := sniffArchiveKind(writeTar(t, map[string]string{"image.json": "{}"})); got != "koto" {
		t.Fatalf("koto sniff %q", got)
	}
	if got := sniffArchiveKind(writeTar(t, map[string]string{
		"oci-layout": `{"imageLayoutVersion":"1.0.0"}`, "index.json": "{}",
	})); got != "oci" {
		t.Fatalf("oci sniff %q", got)
	}
	if got := sniffArchiveKind(writeTar(t, map[string]string{"manifest.json": "[]"})); got != "docker" {
		t.Fatalf("docker sniff %q", got)
	}
}

func TestOCIConfigJSONScratch(t *testing.T) {
	img := &Image{Name: "hello", Tag: "latest", RootfsFormat: "squashfs",
		Config: ImageConfig{Cmd: []string{"/app"}, Exposed: []string{"8080"}}}
	var cfg struct {
		Architecture string `json:"architecture"`
		OS           string `json:"os"`
		Config       struct {
			Cmd          []string       `json:"Cmd"`
			ExposedPorts map[string]any `json:"ExposedPorts"`
			Labels       map[string]any `json:"Labels"`
		} `json:"config"`
		RootFS struct {
			DiffIDs []string `json:"diff_ids"`
		} `json:"rootfs"`
	}
	if err := json.Unmarshal(ociConfigJSON(img, "sha256:abc"), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.OS != "linux" || cfg.Architecture == "" || len(cfg.Config.Cmd) != 1 ||
		cfg.Config.ExposedPorts["8080/tcp"] == nil || len(cfg.RootFS.DiffIDs) != 1 {
		t.Fatalf("oci config %+v", cfg)
	}
}

// Scratch rootfs: only /app, no bin/ or usr/ — must be accepted.
func TestRootfsHasFilesScratch(t *testing.T) {
	dir := t.TempDir()
	if rootfsHasFiles(dir) {
		t.Fatal("empty dir reported files")
	}
	if err := os.WriteFile(filepath.Join(dir, "app"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !rootfsHasFiles(dir) {
		t.Fatal("scratch /app not detected")
	}
	if !strings.Contains(blobDigest([]byte("x")), "sha256:") {
		t.Fatal("blobDigest")
	}
}
