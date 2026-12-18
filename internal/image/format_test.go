package image

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/util"
)

func TestFormatFlagsAndNotice(t *testing.T) {
	if f, err := resolveFormatFlags("", true, false); err != nil || f != "ext4" {
		t.Fatalf("ext4 alias: %q %v", f, err)
	}
	if _, err := resolveFormatFlags("ext4", false, true); err == nil {
		t.Fatal("conflicting format flags accepted")
	}
	if _, err := NormalizeFormat("btrfs"); err == nil {
		t.Fatal("invalid format accepted")
	}
	n := FormatNotice("squashfs")
	for _, want := range []string{"read-only", "/var/log", "/var/cache", "--format ext4", "--writable-overlay"} {
		if !strings.Contains(n, want) {
			t.Fatalf("notice missing %q: %s", want, n)
		}
	}
	ev := formatEvent("pull", "squashfs", "abc", 10, "done")
	if !ev.ReadOnly || ev.Format != "squashfs" || len(ev.Writable) != 5 || ev.Warning == "" {
		t.Fatalf("bad format event %+v", ev)
	}
	if ev := formatEvent("pull", "ext4", "abc", 10, "done"); ev.ReadOnly || ev.Warning != "" {
		t.Fatalf("bad ext4 event %+v", ev)
	}
}

func TestConversionSyntheticLayer(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	add := func(h *tar.Header, body []byte) {
		h.Size = int64(len(body))
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	add(&tar.Header{Name: "etc/old.conf", Mode: 0o644, Typeflag: tar.TypeReg}, []byte("old"))
	add(&tar.Header{Name: "etc/.wh.old.conf", Mode: 0o644, Typeflag: tar.TypeReg}, nil)
	add(&tar.Header{Name: "bin/app", Mode: 0o4755, Typeflag: tar.TypeReg,
		PAXRecords: map[string]string{"SCHILY.xattr.user.koto": "1"}}, []byte("x"))
	add(&tar.Header{Name: "bin/app-link", Mode: 0o755, Typeflag: tar.TypeLink, Linkname: "bin/app"}, nil)
	add(&tar.Header{Name: "bin/app-sym", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "/bin/app"}, nil)
	add(&tar.Header{Name: "run/pipe", Mode: 0o644, Typeflag: tar.TypeFifo}, nil)
	sparse := make([]byte, 256<<10)
	sparse[0] = 'A'
	add(&tar.Header{Name: "data/sparse.bin", Mode: 0o644, Typeflag: tar.TypeReg}, sparse)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := extractOCITar(&buf, root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "etc/old.conf")); !os.IsNotExist(err) {
		t.Fatal("whiteout not applied")
	}
	a, _ := os.Stat(filepath.Join(root, "bin/app"))
	b, _ := os.Stat(filepath.Join(root, "bin/app-link"))
	if !os.SameFile(a, b) {
		t.Fatal("hardlink not preserved")
	}
	if a.Mode()&os.ModeSetuid == 0 {
		t.Fatalf("setuid mode lost: %v", a.Mode())
	}
	if target, _ := os.Readlink(filepath.Join(root, "bin/app-sym")); target != "/bin/app" {
		t.Fatalf("symlink target %q", target)
	}
	if st, err := os.Stat(filepath.Join(root, "run/pipe")); err != nil || st.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("fifo missing: %v %v", st, err)
	}
	st, _ := os.Stat(filepath.Join(root, "data/sparse.bin"))
	if st.Size() != int64(len(sparse)) {
		t.Fatalf("sparse size %d", st.Size())
	}
	if alloc := allocatedBytes(t, filepath.Join(root, "data/sparse.bin")); alloc >= st.Size() {
		t.Fatalf("sparse file allocated %d of %d", alloc, st.Size())
	}
}

func allocatedBytes(t *testing.T, path string) int64 {
	t.Helper()
	return util.AllocatedBytes(path)
}

// Regression (user KVM report 2026-12-18): alpine tmp/ is 0o1777 and
// os.Root.MkdirAll rejected the sticky bit, breaking every pull.
func TestExtractOCITarStickyDir(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, h := range []*tar.Header{
		// Real alpine layer shape, plus mode variants seen in the
		// wild: unix type bits (0o41777) and Go ModeSticky bits.
		{Name: "tmp/", Typeflag: tar.TypeDir, Mode: 0o41777},
		{Name: "var/tmp/", Typeflag: tar.TypeDir, Mode: 0o1777},
		{Name: "var/cache/", Typeflag: tar.TypeDir, Mode: int64(os.ModeDir | os.ModeSticky | 0o755)},
		{Name: "root/", Typeflag: tar.TypeDir, Mode: 0o700},
		{Name: "var/cache/nginx/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "usr/bin/su", Typeflag: tar.TypeReg, Mode: 0o4755, Size: 2},
	} {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			tw.Write([]byte("hi"))
		}
	}
	tw.Close()
	root := t.TempDir()
	if err := extractOCITar(&buf, root); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSticky == 0 {
		t.Fatalf("tmp sticky bit lost: %v", info.Mode())
	}
	for mode, want := range map[int64]os.FileMode{
		0o1777: 0o777, 0o41777: 0o777, 0o4755: 0o755, 0o700: 0o700,
		int64(os.ModeSticky | 0o777): 0o777, 0: 0o755,
	} {
		if got := tarPerm(mode); got != want {
			t.Fatalf("tarPerm(%#o) = %v, want %v", mode, got, want)
		}
	}
}

// php:8.3-cli-alpine shape: usrmerged symlinks (bin -> /usr/bin absolute,
// lib -> usr/lib relative), later layer writes bin/tar through the link.
func TestExtractOCITarSymlinkDirs(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	add := func(h *tar.Header, body []byte) {
		h.Size = int64(len(body))
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	add(&tar.Header{Name: "usr/bin/", Mode: 0o755, Typeflag: tar.TypeDir}, nil)
	add(&tar.Header{Name: "bin", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "/usr/bin"}, nil)
	add(&tar.Header{Name: "lib", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "usr/lib"}, nil)
	add(&tar.Header{Name: "bin/tar", Mode: 0o755, Typeflag: tar.TypeReg}, []byte("tar"))
	add(&tar.Header{Name: "lib/libphp.so", Mode: 0o755, Typeflag: tar.TypeReg}, []byte("so"))
	add(&tar.Header{Name: "bin/php", Mode: 0o755, Typeflag: tar.TypeReg}, []byte("php"))
	// File replacing a symlink must not write through it.
	add(&tar.Header{Name: "etc-link", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}, nil)
	add(&tar.Header{Name: "etc-link", Mode: 0o644, Typeflag: tar.TypeReg}, []byte("data"))
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := extractOCITar(&buf, root); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"usr/bin/tar": "tar", "usr/lib/libphp.so": "so", "usr/bin/php": "php", "etc-link": "data",
	} {
		b, err := os.ReadFile(filepath.Join(root, path))
		if err != nil || string(b) != want {
			t.Fatalf("%s = %q, %v; want %q", path, b, err, want)
		}
	}
	if target, err := os.Readlink(filepath.Join(root, "bin")); err != nil || target != "/usr/bin" {
		t.Fatalf("bin symlink = %q, %v", target, err)
	}
}
