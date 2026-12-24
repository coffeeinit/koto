package volume

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
)

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	fnErr := fn()
	_ = w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	return buf.String(), fnErr
}

func seedVolume(t *testing.T, name, id string) *Volume {
	t.Helper()
	v := &Volume{ID: id, Name: name, Format: "ext4", Size: 1 << 20, Created: "2026-01-01T00:00:00Z"}
	if err := os.MkdirAll(filepath.Dir(Path(name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(name), make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestVolumeLoadAmbiguousCanonicalAndListIDs(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	a := seedVolume(t, "data-a", "abcd1111111111111111111111111111")
	seedVolume(t, "data-b", "abcd2222222222222222222222222222")

	if _, err := Load("abcd"); !errs.IsAmbiguous(err) {
		t.Fatalf("ambiguous prefix: %v", err)
	}
	got, err := Load("abcd1111")
	if err != nil || got.Name != "data-a" {
		t.Fatalf("canonical load: %+v %v", got, err)
	}
	// ls --json carries FullID; -q prints the full ID, not the name.
	out, err := captureStdout(t, func() error { return Group([]string{"ls", "--json"}, Hooks{}) })
	if err != nil || !strings.Contains(out, `"FullID": "`+a.ID+`"`) {
		t.Fatalf("ls json FullID: %v\n%s", err, out)
	}
	out, err = captureStdout(t, func() error { return Group([]string{"ls", "-q"}, Hooks{}) })
	if err != nil || !strings.Contains(out, a.ID) || strings.Contains(out, "data-a") {
		t.Fatalf("ls -q must print IDs: %v\n%s", err, out)
	}
	// rm by ID prefix removes the canonical volume.
	if err := Group([]string{"rm", "-f", "abcd1111"}, Hooks{}); err != nil {
		t.Fatalf("rm by prefix: %v", err)
	}
	if _, err := Load("data-a"); err == nil {
		t.Fatal("data-a still exists after rm by prefix")
	}
	if _, err := Load("data-b"); err != nil {
		t.Fatalf("data-b must survive: %v", err)
	}
}

func TestVolumeCloneFreshIDAndSnapshotLsByPrefix(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	src := seedVolume(t, "data", "1234567890abcdef1234567890abcdef")
	seedVolume(t, "data-snapshot-20260101-000000", "9999567890abcdef1234567890abcdef")

	if err := CloneVolume("123456", "data-copy", Hooks{}); err != nil {
		t.Fatalf("clone by prefix: %v", err)
	}
	dst, err := Load("data-copy")
	if err != nil {
		t.Fatal(err)
	}
	if dst.ID == "" || dst.ID == src.ID {
		t.Fatalf("clone ID duplicated: src %q dst %q", src.ID, dst.ID)
	}
	// snapshot ls by ID prefix lists canonical-name snapshots.
	out, err := captureStdout(t, func() error {
		return Group([]string{"snapshot", "ls", "123456"}, Hooks{})
	})
	if err != nil || !strings.Contains(out, "data-snapshot-") {
		t.Fatalf("snapshot ls by prefix: %v\n%s", err, out)
	}
	// cp with an ambiguous volume prefix errors instead of treating
	// the side as a host path.
	seedVolume(t, "other", "12349999999999999999999999999999")
	if err := CP("1234:/file", "/tmp/out", Hooks{}); !errs.IsAmbiguous(err) {
		t.Fatalf("cp ambiguous: %v", err)
	}
}
