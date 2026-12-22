package vm

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/kernel"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/volume"
)

func captureStdoutVM(t *testing.T, fn func() error) (string, error) {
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

func seedVM(t *testing.T, name, id string) *KotoVM {
	t.Helper()
	v := &KotoVM{ID: id, Name: name, Hostname: name, Image: "alpine", State: "exited",
		Network: "none", Restart: "no", CreatedAt: "2026-01-01T00:00:00Z"}
	if err := os.MkdirAll(Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestVMLoadAmbiguousRenameAndRmByPrefix(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	seedVM(t, "web", "abcd1111111111111111111111111111")
	seedVM(t, "api", "abcd2222222222222222222222222222")

	if _, err := Load("abcd"); !errs.IsAmbiguous(err) {
		t.Fatalf("ambiguous prefix: %v", err)
	}
	// Rename by ID prefix renames the canonical folder/record.
	if err := RenameCmd([]string{"abcd1111", "web2"}); err != nil {
		t.Fatalf("rename by prefix: %v", err)
	}
	if _, err := Load("web"); err == nil {
		t.Fatal("old name still loads after rename")
	}
	got, err := Load("web2")
	if err != nil || got.ID != "abcd1111111111111111111111111111" {
		t.Fatalf("renamed vm keeps ID: %+v %v", got, err)
	}
	// rm by ID prefix (canonical lock + folder).
	if err := RmCmd([]string{"-f", "abcd2222"}, Cmds{}); err != nil {
		t.Fatalf("rm by prefix: %v", err)
	}
	if _, err := Load("api"); err == nil {
		t.Fatal("api still exists after rm by prefix")
	}
	if _, err := Load("web2"); err != nil {
		t.Fatalf("web2 must survive: %v", err)
	}
	// ps -q prints full IDs.
	out, err := captureStdoutVM(t, func() error { return PSCmd([]string{"-a", "-q"}) })
	if err != nil || !strings.Contains(out, "abcd1111111111111111111111111111") || strings.Contains(out, "web2") {
		t.Fatalf("ps -q: %v\n%s", err, out)
	}
}

func TestVMCloneAndImportFreshIDs(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	vol := &volume.Volume{ID: "volvolvolvolvolvolvolvolvolvol12", Name: "data", Format: "ext4",
		Size: 1 << 20, Created: "2026-01-01T00:00:00Z"}
	if err := os.MkdirAll(filepath.Dir(volume.Path("data")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(volume.Path("data"), make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := volume.Save(vol); err != nil {
		t.Fatal(err)
	}
	src := seedVM(t, "src", "srcsrcsrcsrcsrcsrcsrcsrcsrcsrc12")
	src.Mounts = []VMMount{{Volume: "data", Dest: "/data"}}
	if err := Save(src); err != nil {
		t.Fatal(err)
	}
	if err := CloneCmd([]string{"src", "dst"}); err != nil {
		t.Fatalf("clone: %v", err)
	}
	dst, err := Load("dst")
	if err != nil {
		t.Fatal(err)
	}
	if dst.ID == "" || dst.ID == src.ID {
		t.Fatalf("clone VM ID duplicated: %q", dst.ID)
	}
	if len(dst.Mounts) != 1 {
		t.Fatalf("clone mounts: %+v", dst.Mounts)
	}
	cloneVol, err := volume.Load(dst.Mounts[0].Volume)
	if err != nil {
		t.Fatal(err)
	}
	if cloneVol.ID == "" || cloneVol.ID == vol.ID {
		t.Fatalf("clone volume ID duplicated: %q", cloneVol.ID)
	}

	// Import: archive vm.json carries a foreign ID.
	archive := filepath.Join(t.TempDir(), "vm.tar")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(f)
	foreign := &KotoVM{ID: "foreignforeignforeignforeign12", Name: "imported", Image: "alpine",
		State: "exited", Network: "none", CreatedAt: "2026-01-01T00:00:00Z"}
	data, err := json.Marshal(foreign)
	if err != nil {
		t.Fatal(err)
	}
	if err := util.TarAddBytes(tw, "vm.json", data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if err := ImportCmd([]string{archive}); err != nil {
		t.Fatalf("import: %v", err)
	}
	imp, err := Load("imported")
	if err != nil {
		t.Fatal(err)
	}
	if imp.ID == "" || imp.ID == foreign.ID {
		t.Fatalf("import kept foreign ID %q", imp.ID)
	}
}

func TestGenericInspectKindKernelSnapshot(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	seedVM(t, "web", "11111111111111111111111111111111")
	// Kernel record.
	kdir := state.StatePath("kernels", "fc-main")
	if err := os.MkdirAll(kdir, 0o755); err != nil {
		t.Fatal(err)
	}
	k := &kernel.Kernel{ID: "22222222222222222222222222222222", Name: "fc-main",
		Path: filepath.Join(kdir, "vmlinux"), Digest: "abc", Created: "2026-01-01T00:00:00Z"}
	if err := util.WriteJSON(filepath.Join(kdir, "kernel.json"), k); err != nil {
		t.Fatal(err)
	}
	// Snapshot record under web.
	sdir := SnapDir("web", "snap-1")
	if err := os.MkdirAll(sdir, 0o700); err != nil {
		t.Fatal(err)
	}
	meta := map[string]any{"ID": "33333333333333333333333333333333", "VM": "web", "Label": "snap-1",
		"Created": "2026-01-01T00:00:00Z", "Image": "alpine", "CPUs": 1, "MemoryMiB": 256, "Size": 1}
	if err := util.WriteJSON(filepath.Join(sdir, "snapshot.json"), meta); err != nil {
		t.Fatal(err)
	}

	for ref, kind := range map[string]string{"web": `"Kind": "vm"`, "fc-main": `"Kind": "kernel"`,
		"web/snap-1": `"Kind": "snapshot"`, "333333": `"Kind": "snapshot"`} {
		out, err := captureStdoutVM(t, func() error { return InspectCmd([]string{ref}) })
		if err != nil || !strings.Contains(out, kind) {
			t.Fatalf("inspect %s: %v\n%s", ref, err, out)
		}
	}
}
