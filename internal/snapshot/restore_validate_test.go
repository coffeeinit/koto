package snapshot

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// restoreFixture builds a stopped VM record view plus a complete, compatible
// snapshot on disk under a temp KOTO_HOME.
func restoreFixture(t *testing.T) *VMInfo {
	t.Helper()
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	v := &VMInfo{Name: "web", State: "created", Image: "alpine:3.20", CPUs: 2, MemoryMiB: 512}
	writeSnapshotFiles(t, v, "snap-1", Meta{
		VM: "web", Label: "snap-1", Type: "Full", Created: "2026-01-01T00:00:00Z",
		Image: "alpine:3.20", CPUs: 2, MemoryMiB: 512,
		FirecrackerVersion: "v1.19.0", SnapshotVersion: SnapshotFormatVersion,
	})
	return v
}

func writeSnapshotFiles(t *testing.T, v *VMInfo, label string, meta Meta) string {
	t.Helper()
	snap := snapDir(v.Name, label)
	if err := os.MkdirAll(snap, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"vmstate", "mem"} {
		if err := os.WriteFile(filepath.Join(snap, name), []byte("payload-"+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := util.WriteJSON(filepath.Join(snap, "snapshot.json"), &meta); err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestValidateRestoreValid(t *testing.T) {
	v := restoreFixture(t)
	params, err := validateRestore(v, "snap-1", restoreOptions{resume: true})
	if err != nil {
		t.Fatalf("validateRestore: %v", err)
	}
	snap := snapDir("web", "snap-1")
	if params.SnapshotPath != filepath.Join(snap, "vmstate") ||
		params.MemBackend.BackendType != "File" ||
		params.MemBackend.BackendPath != filepath.Join(snap, "mem") ||
		!params.ResumeVM {
		t.Fatalf("params mismatch: %+v backend=%+v", params, params.MemBackend)
	}
}

func TestValidateRestoreValidOverridesAndUffd(t *testing.T) {
	v := restoreFixture(t)
	dir := t.TempDir()
	drive := filepath.Join(dir, "rootfs.ext4")
	pmem := filepath.Join(dir, "pmem.img")
	for _, p := range []string{drive, pmem} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sock := filepath.Join(dir, "uffd.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	params, err := validateRestore(v, "snap-1", restoreOptions{
		memBackend:    "Uffd",
		memPath:       sock,
		hugePages:     "Snapshot",
		vsockOverride: filepath.Join(dir, "vsock.sock"),
		driveSpecs:    []string{"rootfs=" + drive},
		pmemSpecs:     []string{"pmem0=" + pmem},
		netSpecs:      []string{"eth0=kt-abc123"},
	})
	if err != nil {
		t.Fatalf("validateRestore: %v", err)
	}
	if len(params.DriveOverrides) != 1 || len(params.PmemOverrides) != 1 ||
		len(params.NetworkOverrides) != 1 || params.VsockOverride == nil ||
		params.MemBackend.BackendPath != sock {
		t.Fatalf("params mismatch: %+v", params)
	}
}

func TestValidateRestoreRejects(t *testing.T) {
	cases := []struct {
		name   string
		label  string
		opts   restoreOptions
		mutate func(t *testing.T, v *VMInfo, snap string)
		want   string
	}{
		{name: "label traversal", label: "../snap-1", want: "invalid snapshot name"},
		{name: "label slash", label: "a/b", want: "invalid snapshot name"},
		{name: "bad mem backend", opts: restoreOptions{memBackend: "Bogus"}, want: "invalid --mem-backend"},
		{name: "bad huge pages", opts: restoreOptions{hugePages: "1G"}, want: "invalid --huge-pages"},
		{name: "uffd without mem-path", opts: restoreOptions{memBackend: "Uffd"}, want: "needs --mem-path"},
		{name: "missing snapshot", label: "nope", want: "not found"},
		{
			name: "empty vmstate", want: "not a non-empty regular file",
			mutate: func(t *testing.T, v *VMInfo, snap string) {
				if err := os.Truncate(filepath.Join(snap, "vmstate"), 0); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "missing mem", want: "mem file",
			mutate: func(t *testing.T, v *VMInfo, snap string) {
				if err := os.Remove(filepath.Join(snap, "mem")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "missing meta", want: "no snapshot.json",
			mutate: func(t *testing.T, v *VMInfo, snap string) {
				if err := os.Remove(filepath.Join(snap, "snapshot.json")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "corrupt meta", want: "corrupt",
			mutate: func(t *testing.T, v *VMInfo, snap string) {
				if err := os.WriteFile(filepath.Join(snap, "snapshot.json"), []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "meta vm mismatch", want: "belongs to vm other",
			mutate: func(t *testing.T, v *VMInfo, snap string) {
				writeSnapshotFiles(t, v, "snap-1", Meta{VM: "other", Label: "snap-1", Image: v.Image, CPUs: 2, MemoryMiB: 512})
			},
		},
		{
			name: "meta version mismatch", want: "incompatible",
			mutate: func(t *testing.T, v *VMInfo, snap string) {
				writeSnapshotFiles(t, v, "snap-1", Meta{VM: "web", Label: "snap-1", Image: v.Image, CPUs: 2, MemoryMiB: 512, SnapshotVersion: "9.0.0"})
			},
		},
		{
			name: "cpu mismatch", want: "taken with 4 CPUs",
			mutate: func(t *testing.T, v *VMInfo, snap string) {
				writeSnapshotFiles(t, v, "snap-1", Meta{VM: "web", Label: "snap-1", Image: v.Image, CPUs: 4, MemoryMiB: 512})
			},
		},
		{
			name: "memory mismatch", want: "taken with 1024 MiB",
			mutate: func(t *testing.T, v *VMInfo, snap string) {
				writeSnapshotFiles(t, v, "snap-1", Meta{VM: "web", Label: "snap-1", Image: v.Image, CPUs: 2, MemoryMiB: 1024})
			},
		},
		{
			name: "image mismatch", want: "taken from image",
			mutate: func(t *testing.T, v *VMInfo, snap string) {
				writeSnapshotFiles(t, v, "snap-1", Meta{VM: "web", Label: "snap-1", Image: "debian:12", CPUs: 2, MemoryMiB: 512})
			},
		},
		{name: "drive override malformed", opts: restoreOptions{driveSpecs: []string{"rootfs"}}, want: "invalid --drive-override"},
		{name: "drive override missing path", opts: restoreOptions{driveSpecs: []string{"rootfs=/no/such/file"}}, want: "invalid --drive-override"},
		{
			name: "drive override duplicate", want: "duplicate --drive-override",
			opts: func() restoreOptions {
				p := filepath.Join(os.TempDir(), "koto-restore-test-drive")
				_ = os.WriteFile(p, []byte("x"), 0o600)
				return restoreOptions{driveSpecs: []string{"rootfs=" + p, "rootfs=" + p}}
			}(),
		},
		{name: "net override dev too long", opts: restoreOptions{netSpecs: []string{"eth0=0123456789abcdef"}}, want: "invalid --network-override"},
		{name: "net override duplicate", opts: restoreOptions{netSpecs: []string{"eth0=tap0", "eth0=tap1"}}, want: "duplicate --network-override"},
		{name: "vsock override relative", opts: restoreOptions{vsockOverride: "vsock.sock"}, want: "invalid --vsock-override"},
		{name: "vsock override parent missing", opts: restoreOptions{vsockOverride: "/no/such/dir/vsock.sock"}, want: "parent directory"},
		{
			name: "mem-path missing", want: "invalid --mem-path",
			opts: restoreOptions{memPath: "/no/such/mem"},
		},
		{
			name: "uffd mem-path not socket", want: "not a Unix socket",
			opts: func() restoreOptions {
				p := filepath.Join(os.TempDir(), "koto-restore-test-mem")
				_ = os.WriteFile(p, []byte("x"), 0o600)
				return restoreOptions{memBackend: "Uffd", memPath: p}
			}(),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := restoreFixture(t)
			if tc.mutate != nil {
				tc.mutate(t, v, snapDir(v.Name, "snap-1"))
			}
			label := tc.label
			if label == "" {
				label = "snap-1"
			}
			_, err := validateRestore(v, label, tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

// A failed pre-validation must have no side effects: PrepareRestore (host
// network setup) is not called and restore-opts.json is not written, even
// though the override error used to surface only after both.
func TestRestorePreValidationHasNoSideEffects(t *testing.T) {
	v := restoreFixture(t)
	prepared := false
	h := Hooks{
		Load:           func(name string) (*VMInfo, error) { return v, nil },
		PrepareRestore: func(name string) error { prepared = true; return nil },
	}
	err := restore([]string{"web", "--label", "snap-1", "--drive-override", "rootfs=/no/such/file"}, h)
	if err == nil {
		t.Fatal("expected restore to fail pre-validation")
	}
	if prepared {
		t.Fatal("PrepareRestore called despite failed pre-validation")
	}
	if _, statErr := os.Stat(restoreOptsPath("web")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("restore-opts.json written despite failed pre-validation (stat err %v)", statErr)
	}
	if code := errs.CodeOf(err); code != errs.ExitUsage {
		t.Fatalf("exit code = %d, want %d (%v)", code, errs.ExitUsage, err)
	}
}
