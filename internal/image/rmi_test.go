package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// koto images -q | xargs koto rmi -f: IDs (short/full/sha256:) must
// resolve, duplicate IDs and one bad arg must not stop the rest.
func TestRmiByImageID(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	mk := func(name, tag, seed string) *Image {
		src := filepath.Join(t.TempDir(), "rootfs.squashfs")
		os.WriteFile(src, append([]byte(seed), make([]byte, 1<<20)...), 0o600)
		digest, _ := util.SHA256File(src)
		img := &Image{Name: name, Tag: tag, ID: util.ShortDigest(digest), Digest: digest, Size: 1 << 20}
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
	a := mk("app", "v1", "aaaa")
	b := mk("app", "v2", "aaaa") // same digest/ID as a, second tag
	c := mk("other", "latest", "bbbb")
	if a.ID != b.ID {
		t.Fatalf("same rootfs, IDs differ: %s vs %s", a.ID, b.ID)
	}
	// Resolve by short ID, full digest, sha256: form.
	for _, s := range []string{a.ID, strings.TrimPrefix(a.Digest, "sha256:"), a.Digest, c.ID} {
		if _, err := ResolveImage(s); err != nil {
			t.Fatalf("ResolveImage(%q): %v", s, err)
		}
	}
	// Multi-tag ID without -f refuses, removes nothing.
	if err := RmiCmd([]string{a.ID}, Deps{}); err == nil {
		t.Fatal("rmi multi-tag ID without -f should fail")
	}
	if len(ListImages()) != 3 {
		t.Fatalf("images removed without -f: %d left", len(ListImages()))
	}
	// xargs form: duplicate IDs + one missing + valid: all valid
	// removed, error reported for the missing one only.
	err := RmiCmd([]string{"-f", a.ID, a.ID, "deadbeefdead", c.ID}, Deps{})
	if err == nil || !strings.Contains(err.Error(), "deadbeefdead") {
		t.Fatalf("rmi mixed args err = %v, want deadbeefdead not found", err)
	}
	if got := ListImages(); len(got) != 0 {
		t.Fatalf("%d images left after rmi -f by ID: %v", len(got), got[0].Ref())
	}
}
