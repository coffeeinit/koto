package supervisor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/vm"
)

// bootFresh must reject an invalid record before the first API PUT:
// the client socket does not exist, so a validation error (not a
// connection error) proves the check ran first.
func TestBootFreshValidatesRecordFirst(t *testing.T) {
	cases := []struct {
		name string
		v    *vm.KotoVM
		want string
	}{
		{"second root", &vm.KotoVM{Name: "web", CPUs: 2, MemoryMiB: 512,
			Mounts: []vm.VMMount{{DriveID: "data", PathOnHost: "/srv/x.img", IsRoot: true}}}, "second root"},
		{"bad cid", &vm.KotoVM{Name: "web", CPUs: 2, MemoryMiB: 512, VsockCID: 2}, "guest_cid"},
		{"balloon over mem", &vm.KotoVM{Name: "web", CPUs: 2, MemoryMiB: 256,
			Balloon: &vm.BalloonConfig{TargetMiB: 512}}, "balloon amount_mib"},
	}
	for _, tc := range cases {
		err := bootFresh(fc.NewClient(filepath.Join(t.TempDir(), "no.sock")), tc.v, &image.Image{}, nil, nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want error containing %q, got %v", tc.name, tc.want, err)
		}
	}
}

func TestValidateBootPathsExistence(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "data.img")
	if err := os.WriteFile(img, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ok := &vm.KotoVM{Name: "web",
		Mounts: []vm.VMMount{{DriveID: "data", PathOnHost: img}, {DriveID: "host", HostPath: dir}},
		Pmem:   []vm.VMPmemConfig{{ID: "pmem0", PathOnHost: img}},
	}
	if err := validateBootPaths(ok); err != nil {
		t.Fatalf("existing paths rejected: %v", err)
	}
	cases := []struct {
		name string
		v    *vm.KotoVM
		want string
	}{
		{"initrd missing", &vm.KotoVM{Name: "web", Initrd: filepath.Join(dir, "nope")}, "initrd"},
		{"drive missing", &vm.KotoVM{Name: "web",
			Mounts: []vm.VMMount{{DriveID: "data", PathOnHost: filepath.Join(dir, "nope.img")}}}, "path_on_host"},
		{"drive is dir", &vm.KotoVM{Name: "web",
			Mounts: []vm.VMMount{{DriveID: "data", PathOnHost: dir}}}, "not a regular file"},
		{"host folder missing", &vm.KotoVM{Name: "web",
			Mounts: []vm.VMMount{{DriveID: "host", HostPath: filepath.Join(dir, "nope")}}}, "host folder"},
		{"pmem missing", &vm.KotoVM{Name: "web",
			Pmem: []vm.VMPmemConfig{{ID: "pmem0", PathOnHost: filepath.Join(dir, "nope.img")}}}, "pmem pmem0"},
	}
	for _, tc := range cases {
		if err := validateBootPaths(tc.v); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want error containing %q, got %v", tc.name, tc.want, err)
		}
	}
}
