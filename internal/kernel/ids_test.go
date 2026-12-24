package kernel

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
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

func TestKernelReinstallKeepsIDAmbiguousAndListIDs(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "vmlinux")
	if err := os.WriteFile(src, []byte("\x7fELFkernel-v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := install("fc-main", src, "6.1"); err != nil {
		t.Fatal(err)
	}
	first, err := Load("fc-main")
	if err != nil || first.ID == "" {
		t.Fatalf("first load: %+v %v", first, err)
	}
	// Reinstall (upgrade) under the same name keeps the ID.
	if err := os.WriteFile(src, []byte("\x7fELFkernel-v2-longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := install("fc-main", src, "6.2"); err != nil {
		t.Fatal(err)
	}
	second, err := Load("fc-main")
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Fatalf("reinstall changed ID: %q -> %q", first.ID, second.ID)
	}
	if second.Version != "6.2" || second.Created != first.Created {
		t.Fatalf("reinstall metadata: %+v", second)
	}
	// Ambiguous prefix across two kernels.
	other := &Kernel{ID: second.ID[:4] + "ffffffffffffffffffffffffffff", Name: "fc-other",
		Path: second.Path, Digest: second.Digest, Created: second.Created}
	if other.ID == second.ID {
		other.ID = second.ID[:4] + "eeeeeeeeeeeeeeeeeeeeeeeeeeee"
	}
	if err := os.MkdirAll(dirOf("fc-other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := util.WriteJSON(filepath.Join(dirOf("fc-other"), "kernel.json"), other); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(second.ID[:4]); !errs.IsAmbiguous(err) {
		t.Fatalf("ambiguous prefix: %v", err)
	}
	got, err := Load(second.ID[:12])
	if err != nil || got.Name != "fc-main" {
		t.Fatalf("canonical load: %+v %v", got, err)
	}
	out, err := captureStdout(t, func() error { return Group([]string{"ls", "--json"}) })
	if err != nil || !strings.Contains(out, `"FullID": "`+second.ID+`"`) {
		t.Fatalf("ls json FullID: %v\n%s", err, out)
	}
	out, err = captureStdout(t, func() error { return Group([]string{"ls", "-q"}) })
	if err != nil || !strings.Contains(out, second.ID) || strings.Contains(out, "fc-main") {
		t.Fatalf("ls -q must print IDs: %v\n%s", err, out)
	}
}
