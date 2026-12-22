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
		{"drive override path not clean", restoreOptions{driveSpecs: []string{"rootfs=" + dir + "/./rootfs.ext4"}}, "canonical absolute path"},
		{"drive override path relative", restoreOptions{driveSpecs: []string{"rootfs=rootfs.ext4"}}, "canonical absolute path"},
		{"drive override missing file", restoreOptions{driveSpecs: []string{"rootfs=" + filepath.Join(dir, "nope.ext4")}}, "no such file"},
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
	// Hyphenated override ids sanitize to the Firecracker id
	// (api-data -> api_data), never rejected.
	plan, err := validateRestore(v, "snap-1", restoreOptions{
		driveSpecs: []string{"api-data=" + drive},
		pmemSpecs:  []string{"pmem-0=" + drive},
		netSpecs:   []string{"eth-1=kt-abc123"},
	})
	if err != nil {
		t.Fatalf("hyphen override ids rejected: %v", err)
	}
	if len(plan.DriveOverrides) != 1 || plan.DriveOverrides[0].DriveID != "api_data" ||
		len(plan.PmemOverrides) != 1 || plan.PmemOverrides[0].ID != "pmem_0" ||
		len(plan.NetworkOverrides) != 1 || plan.NetworkOverrides[0].IfaceID != "eth_1" {
		t.Fatalf("override ids not sanitized: %+v", plan)
	}
}
