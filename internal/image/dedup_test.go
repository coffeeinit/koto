package image

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// Identical rootfs under two tags = one physical file; tag copies no bytes.
func TestImageDedupAndTagOneFile(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "rootfs.squashfs")
	os.WriteFile(src, append([]byte("hsqs"), make([]byte, 2<<20)...), 0o600)
	digest, _ := util.SHA256File(src)
	mk := func(name, tag string) *Image {
		img := &Image{Name: name, Tag: tag, Digest: digest, Size: 2 << 20}
		if err := os.MkdirAll(img.Dir(), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := StoreRootfs(src, img); err != nil {
			t.Fatal(err)
		}
		if err := SaveImage(img); err != nil {
			t.Fatal(err)
		}
		return img
	}
	a := mk("app", "v1")
	b := mk("app", "v2") // same digest: must hardlink, not duplicate
	if !util.SameFile(a.Rootfs(), b.Rootfs()) {
		t.Fatal("identical image rootfs stored twice")
	}
	if err := TagCmd([]string{"app:v1", "app:latest"}); err != nil {
		t.Fatal(err)
	}
	c, err := ResolveImage("app:latest")
	if err != nil {
		t.Fatal(err)
	}
	if !util.SameFile(a.Rootfs(), c.Rootfs()) || util.LinkCount(a.Rootfs()) != 3 {
		t.Fatalf("tag duplicated rootfs (nlink=%d)", util.LinkCount(a.Rootfs()))
	}
	// 3 tags, charged once.
	if got, one := util.DirSize(state.StatePath("images")), util.AllocatedBytes(a.Rootfs()); got > one+64<<10 {
		t.Fatalf("images dir charged %d, one rootfs is %d", got, one)
	}
}
