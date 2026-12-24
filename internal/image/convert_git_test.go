package image

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func installMockPackTools(t *testing.T, withGitRepo string) {
	t.Helper()
	binDir := t.TempDir()
	mkScript := "#!/bin/sh\nset -e\ntar -cf \"$2\" -C \"$1\" .\n"
	unScript := "#!/bin/sh\nset -e\nmkdir -p \"$2\"\ntar -xf \"$4\" -C \"$2\"\n"
	mkExt4 := "#!/bin/sh\nset -e\n# mkfs.ext4 -q -F -d SRC OUT SIZE\nSRC=\"\"; OUT=\"\"\nwhile [ $# -gt 0 ]; do\n  case \"$1\" in\n    -d) SRC=\"$2\"; shift 2;;\n    -q|-F) shift;;\n    *) if [ -z \"$OUT\" ]; then OUT=\"$1\"; fi; shift;;\n  esac\ndone\ntar -cf \"$OUT\" -C \"$SRC\" .\n"
	_ = os.WriteFile(filepath.Join(binDir, "mksquashfs"), []byte(mkScript), 0o755)
	_ = os.WriteFile(filepath.Join(binDir, "unsquashfs"), []byte(unScript), 0o755)
	_ = os.WriteFile(filepath.Join(binDir, "mkfs.ext4"), []byte(mkExt4), 0o755)
	if withGitRepo != "" {
		// Fake git clone that copies the fixture directory into the target clone dir.
		gitScript := "#!/bin/sh\nset -e\nDEST=\"\"\nfor arg in \"$@\"; do DEST=\"$arg\"; done\nmkdir -p \"$DEST\"\ncp -R \"" + withGitRepo + "\"/. \"$DEST/\"\n"
		_ = os.WriteFile(filepath.Join(binDir, "git"), []byte(gitScript), 0o755)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func makeRawTarBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range files {
		hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	return buf.Bytes()
}

func makeGzipTar(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func shaHex(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func TestParseGitContextSpec(t *testing.T) {
	cases := []struct {
		in      string
		ok      bool
		repo    string
		ref     string
		subdir  string
		defName string
	}{
		{"https://github.com/zerodha/koto-demo.git#v1.2:services/api", true, "https://github.com/zerodha/koto-demo.git", "v1.2", "services/api", "koto-demo"},
		{"github.com/coffeeinit/py-agent#main", true, "https://github.com/coffeeinit/py-agent", "main", "", "py-agent"},
		{"github.com/coffeeinit/py-agent:examples/sandbox", true, "https://github.com/coffeeinit/py-agent", "", "examples/sandbox", "py-agent"},
		{"git@github.com:coffeeinit/microvm.git#dev:app", true, "git@github.com:coffeeinit/microvm.git", "dev", "app", "microvm"},
		{"./local-dir", false, "", "", "", ""},
	}
	for _, tc := range cases {
		got, ok := ParseGitContextSpec(tc.in)
		if ok != tc.ok {
			t.Fatalf("ParseGitContextSpec(%q) ok=%v, want %v", tc.in, ok, tc.ok)
		}
		if !ok {
			continue
		}
		if got.RepoURL != tc.repo || got.Ref != tc.ref || got.Subdir != tc.subdir || got.DefaultName != tc.defName {
			t.Fatalf("ParseGitContextSpec(%q) = %+v, want repo=%s ref=%s subdir=%s def=%s", tc.in, got, tc.repo, tc.ref, tc.subdir, tc.defName)
		}
	}
}

func TestConvertExclusiveOCIAndDockerArchivesAndKotoYML(t *testing.T) {
	home := filepath.Join(t.TempDir(), "koto-home")
	t.Setenv("KOTO_HOME", home)
	installMockPackTools(t, "")

	// 1. Build a valid OCI Image Layout directory (`oci-layout` + `index.json` + `blobs/sha256/...`)
	ociDir := filepath.Join(t.TempDir(), "oci-image")
	_ = os.MkdirAll(filepath.Join(ociDir, "blobs", "sha256"), 0o755)
	_ = os.WriteFile(filepath.Join(ociDir, "oci-layout"), []byte(`{"imageLayoutVersion":"1.0.0"}`), 0o600)

	layerBytes := makeGzipTar(t, map[string]string{
		"bin/sh":       "#!/bin/sh\necho oci\n",
		"etc/app.conf": "mode=oci\n",
	})
	lSum := sha256.Sum256(layerBytes)
	lHex := hex.EncodeToString(lSum[:])
	_ = os.WriteFile(filepath.Join(ociDir, "blobs", "sha256", lHex), layerBytes, 0o600)

	cfgBytes := []byte(`{"architecture":"amd64","os":"linux","config":{"Cmd":["/bin/sh"],"Env":["OCI=1"]}}`)
	cSum := sha256.Sum256(cfgBytes)
	cHex := hex.EncodeToString(cSum[:])
	_ = os.WriteFile(filepath.Join(ociDir, "blobs", "sha256", cHex), cfgBytes, 0o600)

	manifestBytes, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config":        map[string]any{"digest": "sha256:" + cHex, "size": len(cfgBytes)},
		"layers":        []map[string]any{{"digest": "sha256:" + lHex, "size": len(layerBytes)}},
	})
	mSum := sha256.Sum256(manifestBytes)
	mHex := hex.EncodeToString(mSum[:])
	_ = os.WriteFile(filepath.Join(ociDir, "blobs", "sha256", mHex), manifestBytes, 0o600)

	idxBytes, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"manifests": []map[string]any{{
			"mediaType": "application/vnd.oci.image.manifest.v1+json",
			"digest":    "sha256:" + mHex,
			"size":      len(manifestBytes),
			"platform":  map[string]string{"os": "linux", "architecture": "amd64"},
		}},
	})
	_ = os.WriteFile(filepath.Join(ociDir, "index.json"), idxBytes, 0o600)

	// Convert exclusive OCI layout -> squashfs with `--source-format oci`
	if err := ConvertCmd([]string{"oci-dir:" + ociDir, "--source-format", "oci", "-t", "oci-sample:v1"}); err != nil {
		t.Fatalf("ConvertCmd oci-dir failed: %v", err)
	}
	imgOCI, err := ResolveImage("oci-sample:v1")
	if err != nil {
		t.Fatalf("ResolveImage oci-sample:v1: %v", err)
	}
	if imgOCI.RootfsFormat != "squashfs" || !strings.HasSuffix(imgOCI.Rootfs(), "rootfs.squashfs") {
		t.Fatalf("expected squashfs rootfs, got %s (%s)", imgOCI.RootfsFormat, imgOCI.Rootfs())
	}

	// 2. Build a Docker `docker save` tarball (`manifest.json` + layer.tar + config.json)
	dockerTar := filepath.Join(t.TempDir(), "docker-save.tar.gz")
	layerRaw := makeRawTarBytes(t, map[string]string{
		"bin/sh":          "#!/bin/sh\necho docker\n",
		"usr/share/doc/a": "strip-me\n",
	})
	dManifest, _ := json.Marshal([]map[string]any{{
		"Config":   "cfg.json",
		"RepoTags": []string{"legacy/app:1.0"},
		"Layers":   []string{"layer0/layer.tar"},
	}})
	f, _ := os.Create(dockerTar)
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	writeEntry := func(name string, data []byte) {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(data)
	}
	writeEntry("cfg.json", []byte(`{"config":{"Cmd":["/bin/sh"],"WorkingDir":"/app"}}`))
	writeEntry("layer0/layer.tar", layerRaw)
	writeEntry("manifest.json", dManifest)
	_ = tw.Close()
	_ = gw.Close()
	_ = f.Close()

	// Exclusive OCI flag MUST reject Docker archive
	if err := ConvertCmd([]string{"--source-format", "oci", dockerTar, "-t", "should-fail:latest"}); err == nil {
		t.Fatalf("expected --source-format oci to reject Docker manifest.json archive")
	}

	// 3. Convert via `koto.yml` (`-f koto.yml`) pointing `from:` at Docker save archive and packing ext4
	ymlPath := filepath.Join(t.TempDir(), "koto.yml")
	ymlBody := `name: converted-app
tag: 2.0
from: docker-archive:` + dockerTar + `
format: ext4
size: 128M
strip:
  - /usr/share/doc
labels:
  org.koto.converted: "true"
`
	if err := os.WriteFile(ymlPath, []byte(ymlBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ConvertCmd([]string{"-f", ymlPath}); err != nil {
		t.Fatalf("ConvertCmd -f koto.yml failed: %v", err)
	}
	imgExt4, err := ResolveImage("converted-app:2.0")
	if err != nil {
		t.Fatalf("ResolveImage converted-app:2.0: %v", err)
	}
	if imgExt4.RootfsFormat != "ext4" || !strings.HasSuffix(imgExt4.Rootfs(), "rootfs.ext4") {
		t.Fatalf("expected ext4 rootfs path, got %s (%s)", imgExt4.RootfsFormat, imgExt4.Rootfs())
	}
	if imgExt4.Config.Labels["org.koto.converted"] != "true" {
		t.Fatalf("expected label from koto.yml, got %+v", imgExt4.Config.Labels)
	}
}

func TestBuildFromGitHubContextWithKotoYML(t *testing.T) {
	home := filepath.Join(t.TempDir(), "koto-home")
	t.Setenv("KOTO_HOME", home)

	// Prepare a fake remote repo folder containing a Simple koto.yml (omitting name:) + app file
	repoDir := filepath.Join(t.TempDir(), "repo")
	_ = os.MkdirAll(filepath.Join(repoDir, "service"), 0o755)
	_ = os.WriteFile(filepath.Join(repoDir, "service", "app.txt"), []byte("hello-github"), 0o600)
	_ = os.WriteFile(filepath.Join(repoDir, "service", "koto.yml"), []byte("from: scratch\ncopy:\n  - app.txt:/app/app.txt\nformat: squashfs\n"), 0o600)

	installMockPackTools(t, repoDir)

	if err := Build([]string{"https://github.com/zerodha/koto-micro-app#main:service"}); err != nil {
		t.Fatalf("Build from GitHub URL failed: %v", err)
	}
	img, err := ResolveImage("koto-micro-app:latest")
	if err != nil {
		t.Fatalf("expected repo-derived image name koto-micro-app:latest, got error: %v", err)
	}
	if img.RootfsFormat != "squashfs" {
		t.Fatalf("unexpected format %s", img.RootfsFormat)
	}
}
