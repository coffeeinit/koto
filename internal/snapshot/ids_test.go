package snapshot

import (
	"archive/tar"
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

func seedSnap(t *testing.T, vmName, label, id string) {
	t.Helper()
	dir := snapDir(vmName, label)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	meta := Meta{ID: id, VM: vmName, Label: label, Type: "Full", Created: "2026-01-01T00:00:00Z",
		Image: "alpine", CPUs: 1, MemoryMiB: 256}
	if err := util.WriteJSON(filepath.Join(dir, "snapshot.json"), &meta); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"vmstate", "mem"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func testHooks() Hooks {
	vms := map[string]*VMInfo{
		"web": {Name: "web", State: "exited", Image: "alpine", CPUs: 1, MemoryMiB: 256},
		"api": {Name: "api", State: "exited", Image: "alpine", CPUs: 1, MemoryMiB: 256},
	}
	return Hooks{
		Load: func(name string) (*VMInfo, error) {
			// Simulate vm.Load prefix resolution: "web" by prefix.
			for _, v := range vms {
				if v.Name == name || strings.HasPrefix(v.Name, name) {
					return v, nil
				}
			}
			return nil, errs.NotFound("vm", name)
		},
		Names: func() []string { return []string{"api", "web"} },
	}
}

func TestSnapshotLsByVMPrefixAmbiguousAndListIDs(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	seedSnap(t, "web", "snap-1", "abcd1111111111111111111111111111")
	seedSnap(t, "api", "snap-1", "abcd2222222222222222222222222222")
	h := testHooks()

	// ls by VM reference that resolves to canonical "web".
	out, err := captureStdout(t, func() error { return Group([]string{"ls", "we"}, h) })
	if err != nil || !strings.Contains(out, "web") || strings.Contains(out, "api") {
		t.Fatalf("ls by vm prefix: %v\n%s", err, out)
	}
	out, err = captureStdout(t, func() error { return Group([]string{"ls", "--json"}, h) })
	if err != nil || !strings.Contains(out, `"FullID": "abcd1111111111111111111111111111"`) {
		t.Fatalf("ls json FullID: %v\n%s", err, out)
	}
	out, err = captureStdout(t, func() error { return Group([]string{"ls", "-q"}, h) })
	if err != nil || !strings.Contains(out, "abcd1111111111111111111111111111") || strings.Contains(out, "snap-1") {
		t.Fatalf("ls -q must print IDs: %v\n%s", err, out)
	}
	// Same label on two VMs and shared ID prefix are both ambiguous.
	if err := Group([]string{"inspect", "snap-1"}, h); !errs.IsAmbiguous(err) {
		t.Fatalf("inspect duplicate label: %v", err)
	}
	if err := Group([]string{"inspect", "abcd"}, h); !errs.IsAmbiguous(err) {
		t.Fatalf("inspect ambiguous ID: %v", err)
	}
	if _, err := Find("web/snap-1"); err != nil {
		t.Fatalf("Find vm/label: %v", err)
	}
	if m, err := Find("abcd1111"); err != nil || m.VM != "web" {
		t.Fatalf("Find by ID prefix: %+v %v", m, err)
	}
}

func TestSnapshotImportAssignsNewID(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	// Build an export-style tar carrying a foreign snapshot ID.
	archive := filepath.Join(t.TempDir(), "snap.tar")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(f)
	meta := Meta{ID: "foreignforeignforeignforeign12", VM: "web", Label: "imported", Type: "Full",
		Created: "2026-01-01T00:00:00Z", Image: "alpine", CPUs: 1, MemoryMiB: 256}
	data, err := jsonMarshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{"snapshot.json": data, "vmstate": []byte("s"), "mem": []byte("m")} {
		if err := util.TarAddBytes(tw, name, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	if err := Group([]string{"import", archive}, testHooks()); err != nil {
		t.Fatalf("import: %v", err)
	}
	m, err := Find("web/imported")
	if err != nil {
		t.Fatal(err)
	}
	if m.ID == "" || m.ID == meta.ID {
		t.Fatalf("import kept foreign ID %q", m.ID)
	}
}
