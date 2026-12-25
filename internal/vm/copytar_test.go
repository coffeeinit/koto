package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
)

// Real microVM copy/tar: commit/export carry whole offline disk
// files, never edit guest files in place on host.
func TestCommitCapturesStoppedVMDisk(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	ref, _ := image.ParseImageRef("alpine:3.20")
	img := &image.Image{Name: ref.Repo, Tag: ref.Tag, ID: "x", Digest: "sha256:x", Size: 3, RootfsFormat: "ext4"}
	if err := os.MkdirAll(img.Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(img.Dir(), "rootfs.ext4"), []byte("base"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := image.SaveImage(img); err != nil {
		t.Fatal(err)
	}
	writeRecord(t, &KotoVM{Name: "db", Image: "alpine:3.20", State: "exited", Network: "none"})
	if err := os.WriteFile(filepath.Join(Dir("db"), "rootfs.ext4"), []byte("guest-writes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CommitCmd([]string{"db", "dbimg:v1"}); err != nil {
		t.Fatal(err)
	}
	got, err := image.ResolveImage("dbimg:v1")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(got.Rootfs())
	if err != nil || string(data) != "guest-writes" {
		t.Fatalf("committed rootfs = %q err=%v, want VM disk copy", data, err)
	}
	// Later VM disk writes must not pollute committed image (no hardlink).
	if err := os.WriteFile(filepath.Join(Dir("db"), "rootfs.ext4"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(got.Rootfs())
	if string(data) != "guest-writes" {
		t.Fatalf("committed rootfs polluted by VM disk: %q", data)
	}
}

func TestCommitRefusesRunningAndOverlay(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	writeRecord(t, &KotoVM{Name: "web", Image: "alpine:3.20", State: "running", Network: "none", PID: fakeSupervisor(t, "web")})
	if err := CommitCmd([]string{"web", "x:v1"}); err == nil || !strings.Contains(err.Error(), "stop vm") {
		t.Fatalf("running commit err=%v", err)
	}
	writeRecord(t, &KotoVM{Name: "ov", Image: "alpine:3.20", State: "exited", Network: "none"})
	if err := os.WriteFile(filepath.Join(Dir("ov"), "overlay.ext4"), []byte("ov"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CommitCmd([]string{"ov", "x:v1"}); err == nil || !strings.Contains(err.Error(), "overlay") {
		t.Fatalf("overlay commit err=%v", err)
	}
}

func TestExportImportCarriesVMDisk(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	ref, _ := image.ParseImageRef("alpine:3.20")
	img := &image.Image{Name: ref.Repo, Tag: ref.Tag, ID: "x", Digest: "sha256:x", Size: 3}
	if err := os.MkdirAll(img.Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(img.Dir(), "rootfs.squashfs"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := image.SaveImage(img); err != nil {
		t.Fatal(err)
	}
	writeRecord(t, &KotoVM{Name: "web", Image: "alpine:3.20", State: "exited", Network: "none"})
	if err := os.WriteFile(filepath.Join(Dir("web"), "overlay.ext4"), []byte("overlay-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "web.tar")
	if err := ExportCmd([]string{"web", "-o", out}); err != nil {
		t.Fatal(err)
	}
	if err := ImportCmd([]string{out, "--name", "web2"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(Dir("web2"), "overlay.ext4"))
	if err != nil || string(data) != "overlay-data" {
		t.Fatalf("imported overlay = %q err=%v", data, err)
	}
}
