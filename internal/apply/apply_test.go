package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/vm"
)

func TestOrderServicesAndDiffDryRun(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatalf("EnsureHome: %v", err)
	}

	svcs := []image.YMLService{
		{Name: "api", DependsOn: []string{"db"}},
		{Name: "db"},
	}
	ordered, err := orderServices(svcs)
	if err != nil || len(ordered) != 2 || ordered[0].Name != "db" || ordered[1].Name != "api" {
		t.Fatalf("orderServices failed: %+v err=%v", ordered, err)
	}
	if _, err := orderServices([]image.YMLService{{Name: "a", DependsOn: []string{"b"}}, {Name: "b", DependsOn: []string{"a"}}}); err == nil {
		t.Fatalf("expected dependency cycle error")
	}

	dir := t.TempDir()
	ymlPath := filepath.Join(dir, "koto.yml")
	content := `koto: 1
name: demo
networks:
  net1:
    driver: nat
    subnet: 172.22.0.0/24
services:
  app:
    image: alpine:3.20
    vm:
      cpus: 2
      memory: 512M
      cpu_template: C3
`
	if err := os.WriteFile(ymlPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write koto.yml: %v", err)
	}
	if err := DiffCmd([]string{"-f", ymlPath}, vm.Cmds{}); err != nil {
		t.Fatalf("DiffCmd failed: %v", err)
	}
	if err := ApplyCmd([]string{"-f", ymlPath, "--dry-run"}, vm.Cmds{}); err != nil {
		t.Fatalf("ApplyCmd --dry-run failed: %v", err)
	}
}

// Apply must hydrate balloon/boot/firecracker onto the record with
// the same helper run -f uses (parity), including mmds.data.
func TestApplyFirecrackerHydrationParity(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	t.Setenv("PATH", t.TempDir()) // no jailer binary; service opts out anyway
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	ref, _ := image.ParseImageRef("alpine:3.20")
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
	dir := t.TempDir()
	initrd := filepath.Join(dir, "initrd.img")
	if err := os.WriteFile(initrd, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ymlPath := filepath.Join(dir, "koto.yml")
	content := `koto: 1
name: demo
services:
  web:
    image: alpine:3.20
    networks: [none]
    jailer: false
    memory: 512M
    boot:
      args: quiet
      initrd: INITRD_PATH
    balloon:
      amount_mib: 128
      stats_polling_interval_s: 5
    entropy:
      enabled: true
    drives:
      - id: data
        path: /tmp/data.ext4
        mount: /data
    firecracker:
      mmds:
        version: V2
        data:
          hostname: web
      vsock:
        guest_cid: 42
`
	content = strings.Replace(content, "INITRD_PATH", initrd, 1)
	if err := os.WriteFile(ymlPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	started := ""
	c := vm.Cmds{StartVM: func(v *vm.KotoVM, foreground bool) error {
		started = v.Name
		return nil
	}}
	if err := ApplyCmd([]string{"-f", ymlPath}, c); err != nil {
		t.Fatalf("ApplyCmd: %v", err)
	}
	if started != "demo-web" {
		t.Fatalf("started %q", started)
	}
	v, err := vm.Load("demo-web")
	if err != nil {
		t.Fatal(err)
	}
	if v.Balloon == nil || v.Balloon.TargetMiB != 128 || v.Balloon.StatsPollingIntervalS != 5 {
		t.Errorf("balloon %+v", v.Balloon)
	}
	if v.BootArgs != "quiet" || v.Initrd != initrd {
		t.Errorf("boot %q initrd %q", v.BootArgs, v.Initrd)
	}
	if v.Entropy == nil || !v.Entropy.Enabled || v.VsockCID != 42 {
		t.Errorf("entropy %+v vsock cid %d", v.Entropy, v.VsockCID)
	}
	if v.MMDS == nil || v.MMDS.Data["hostname"] != "web" {
		t.Errorf("mmds %+v", v.MMDS)
	}
	if len(v.Mounts) != 1 || v.Mounts[0].DriveID != "data" {
		t.Errorf("drives %+v", v.Mounts)
	}
	if v.Jailer != nil && v.Jailer.Enabled {
		t.Errorf("jailer: false must stay off: %+v", v.Jailer)
	}
}

func TestReplicaVolumeMount(t *testing.T) {
	y := &image.KotoYML{Volumes: []image.YMLVolume{
		{Name: "queue-data", Size: "5G"}, {Name: "uploads", ReadOnly: true},
	}}
	s := image.YMLService{Name: "queue", Replicas: 3}
	if got := replicaVolumeMount(y, s, "shop-queue-003", "shop", "queue-data:/var/lib/queue"); got != "queue-data-003:/var/lib/queue" {
		t.Fatalf("per-replica mount = %q", got)
	}
	if got := replicaVolumeMount(y, s, "shop-queue-001", "shop", "uploads:/data:ro"); got != "uploads:/data:ro" {
		t.Fatalf("ro mount must stay shared: %q", got)
	}
	single := image.YMLService{Name: "api", Replicas: 1}
	if got := replicaVolumeMount(y, single, "shop-api", "shop", "queue-data:/data"); got != "queue-data:/data" {
		t.Fatalf("single replica unchanged: %q", got)
	}
}
