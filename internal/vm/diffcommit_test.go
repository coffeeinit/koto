package vm

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
)

func TestDiffAndCommit(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	ref, _ := image.ParseImageRef("alpine:3.20")
	img := &image.Image{Name: ref.Repo, Tag: ref.Tag, ID: "x", Digest: "sha256:x", Size: 3,
		Config: image.ImageConfig{Env: []string{"A=1"}, Cmd: []string{"sh"}}}
	if err := os.MkdirAll(img.Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(img.Dir(), "rootfs.squashfs"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := image.SaveImage(img); err != nil {
		t.Fatal(err)
	}
	writeRecord(t, &KotoVM{Name: "web", Image: "alpine:3.20", State: "exited", Network: "none",
		Env: []string{"A=2"}, Command: []string{"nginx"}, Labels: map[string]string{"app": "web"}})
	v, _ := Load("web")
	diff, err := VMDiff(v)
	if err != nil || len(diff) < 3 {
		t.Fatalf("diff=%v err=%v", diff, err)
	}
	if err := CommitCmd([]string{"web", "myweb:v1"}); err != nil {
		t.Fatal(err)
	}
	got, err := image.ResolveImage("myweb:v1")
	if err != nil || got.Config.Cmd[0] != "nginx" || got.Config.Labels["koto.committed-from"] != "web" {
		t.Fatalf("committed=%+v err=%v", got, err)
	}
	if err := CommitCmd([]string{"web", "myweb:v1"}); err == nil {
		t.Fatal("duplicate commit must fail")
	}
}

func TestRefreshPIDReuse(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	// Our own pid is alive but is not a koto supervisor: reused/foreign.
	writeRecord(t, &KotoVM{Name: "web", State: "running", Network: "none", PID: os.Getpid()})
	v, _ := Load("web")
	if v.State != "exited" {
		t.Fatalf("foreign PID must mark exited, got %s", v.State)
	}
}
