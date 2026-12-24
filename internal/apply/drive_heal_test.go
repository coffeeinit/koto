package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

// A missing drive/pmem path_on_host is a plain preflight error with
// the fix. Koto never creates drive files (no size: invention).
func TestPreflightMissingDrivePathPlainError(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ymlPath := filepath.Join(dir, "firecracker.yml")
	content := `koto: 1
name: shop
services:
  api:
    image: app
    firecracker:
      drives:
        - drive_id: api_data
          path_on_host: /var/lib/koto/api/data.ext4
      pmem:
        - id: pmem0
          volume: not-declared
`
	if err := os.WriteFile(ymlPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	err := ApplyCmd([]string{"-f", ymlPath, "--dry-run"}, vm.Cmds{})
	if err == nil {
		t.Fatal("expected preflight error")
	}
	for _, want := range []string{"api_data", "does not exist", "volume: NAME", "never creates drive files", "not-declared", "declare it under volumes:"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q: %v", want, err)
		}
	}
	if _, serr := os.Stat("/var/lib/koto/api/data.ext4"); serr == nil {
		t.Fatal("apply must not create the drive file")
	}
}

// Existing shop-migrate record carrying api's stale api_data drive
// (missing host file) and api's static IP: apply updates the record
// from YAML, stale drive/pmem drop, IP reallocates, then it starts.
func TestApplyHealsExistingMigrateRecord(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	ref, _ := image.ParseImageRef("app:latest")
	img := &image.Image{Name: ref.Repo, Tag: ref.Tag, ID: "x", Digest: "sha256:x", Size: 3,
		Config: image.ImageConfig{Cmd: []string{"sh"}}}
	if err := os.MkdirAll(img.Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(img.Dir(), "rootfs.squashfs"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := image.SaveImage(img); err != nil {
		t.Fatal(err)
	}
	if err := volume.Save(&volume.Volume{Name: "api-data", Format: "ext4", Size: 1 << 30}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(volume.Path("api-data")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(volume.Path("api-data"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := network.Save(&network.Network{Name: "back", Driver: "isolated",
		Subnet: "10.20.0.0/24", Gateway: "10.20.0.1"}); err != nil {
		t.Fatal(err)
	}
	code := 1
	stale := &vm.KotoVM{
		Name: "shop-migrate", Image: "app:latest", State: "exited", ExitCode: &code,
		CPUs: 2, MemoryMiB: 256, Network: "back", IP: "10.20.0.12", Restart: "no",
		Labels: map[string]string{"com.koto.project": "shop", "com.koto.service": "migrate"},
		Mounts: []vm.VMMount{{DriveID: "api_data", PathOnHost: "/var/lib/koto/api/data.ext4"}},
		Pmem:   []vm.VMPmemConfig{{ID: "pmem0", PathOnHost: "/var/lib/koto/api/pmem0.ext4"}},
		// api's firecracker: block, inherited via the shared image.
		MemoryHotplug: &vm.MemoryHotplugConfig{TotalSizeMiB: 1024, SlotSizeMiB: 128, BlockSizeMiB: 2, RequestedSizeMiB: 512},
		Balloon:       &vm.BalloonConfig{TargetMiB: 128},
		VsockID:       "api_vsock",
		VsockCID:      3,
		CPUTemplate:   "T2",
	}
	if err := vm.Save(stale); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ymlPath := filepath.Join(dir, "firecracker.yml")
	content := `koto: 1
name: shop
networks:
  back:
    driver: isolated
    subnet: 10.20.0.0/24
    gateway: 10.20.0.1
volumes:
  api-data: {size: 1G, format: ext4}
services:
  api:
    image: app
    ip: 10.20.0.12
    networks: [back]
    depends_on: [migrate]
    jailer: false
    firecracker:
      drives:
        - drive_id: api_data
          volume: api-data
          mount: /var/lib/api
  migrate:
    image: app
    networks: [back]
    restart: "no"
    jailer: false
`
	if err := os.WriteFile(ymlPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	var started []string
	c := vm.Cmds{StartVM: func(v *vm.KotoVM, foreground bool) error {
		started = append(started, v.Name)
		return nil
	}}
	if err := ApplyCmd([]string{"-f", ymlPath}, c); err != nil {
		t.Fatalf("ApplyCmd: %v", err)
	}
	mig, err := vm.Load("shop-migrate")
	if err != nil {
		t.Fatal(err)
	}
	if len(mig.Mounts) != 0 || len(mig.Pmem) != 0 {
		t.Fatalf("stale devices not dropped: mounts %+v pmem %+v", mig.Mounts, mig.Pmem)
	}
	if mig.MemoryHotplug != nil || mig.Balloon != nil || mig.VsockID != "" || mig.CPUTemplate != "" {
		t.Fatalf("stale api firecracker block not dropped: hotplug %+v balloon %+v vsock %q template %q",
			mig.MemoryHotplug, mig.Balloon, mig.VsockID, mig.CPUTemplate)
	}
	if mig.CPUs != 1 {
		t.Fatalf("stale api cpus not healed: %d, want 1", mig.CPUs)
	}
	if mig.IP == "10.20.0.12" || mig.IP == "" {
		t.Fatalf("stale IP not reallocated: %q", mig.IP)
	}
	api, err := vm.Load("shop-api")
	if err != nil {
		t.Fatal(err)
	}
	if len(api.Mounts) != 1 || api.Mounts[0].Volume != "api-data" || api.IP != "10.20.0.12" {
		t.Fatalf("api record wrong: mounts %+v ip %q", api.Mounts, api.IP)
	}
	if len(started) != 2 {
		t.Fatalf("started %v", started)
	}
}
