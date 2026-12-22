package snapshot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateRestoreFCValidation(t *testing.T) {
	v := restoreFixture(t)
	dir := t.TempDir()
	drive := filepath.Join(dir, "rootfs.ext4")
	if err := os.WriteFile(drive, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		opts restoreOptions
		want string
	}{
		{"diff without track dirty", restoreOptions{enableDiff: true}, "requires --track-dirty-pages"},
		{"2M with File backend", restoreOptions{hugePages: "2M"}, "requires --mem-backend Uffd or SharedMemfd"},
		{"drive override id not canonical", restoreOptions{driveSpecs: []string{"api-data=" + drive}}, "canonical Firecracker id"},
		{"drive override path not clean", restoreOptions{driveSpecs: []string{"rootfs=" + dir + "/./rootfs.ext4"}}, "canonical absolute path"},
		{"drive override path relative", restoreOptions{driveSpecs: []string{"rootfs=rootfs.ext4"}}, "canonical absolute path"},
		{"drive override missing file", restoreOptions{driveSpecs: []string{"rootfs=" + filepath.Join(dir, "nope.ext4")}}, "no such file"},
		{"pmem override id not canonical", restoreOptions{pmemSpecs: []string{"pmem-0=" + drive}}, "canonical Firecracker id"},
		{"network override id not canonical", restoreOptions{netSpecs: []string{"eth-1=kt-abc123"}}, "canonical Firecracker id"},
		{"vsock override not clean", restoreOptions{vsockOverride: dir + "/./vsock.sock"}, "--vsock-override"},
	}
	for _, tc := range cases {
		if _, err := validateRestore(v, "snap-1", tc.opts); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want error containing %q, got %v", tc.name, tc.want, err)
		}
	}
	// The valid combos pass: diff with dirty tracking, 2M with a
	// SharedMemfd backend.
	if _, err := validateRestore(v, "snap-1", restoreOptions{enableDiff: true, trackDirty: true}); err != nil {
		t.Errorf("diff+track-dirty rejected: %v", err)
	}
	if _, err := validateRestore(v, "snap-1", restoreOptions{hugePages: "2M", memBackend: "SharedMemfd"}); err != nil {
		t.Errorf("2M+SharedMemfd rejected: %v", err)
	}
}
