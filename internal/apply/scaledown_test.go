package apply

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

func seedVM(t *testing.T, name, service, state string, mounts []vm.VMMount) {
	t.Helper()
	pid := 0
	if state == "running" {
		// Refresh() flips running -> exited unless a live
		// supervisor PID matches; fake one like vm tests do.
		cmd := exec.Command("bash", "-c", "exec -a 'koto supervisor "+name+"' sleep 30")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		pid = cmd.Process.Pid
	}
	v := &vm.KotoVM{Name: name, Image: "queue:latest", State: state, Network: "back", PID: pid,
		Labels: map[string]string{"com.koto.project": "shop", "com.koto.service": service},
		Mounts: mounts}
	if err := os.MkdirAll(vm.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := vm.Save(v); err != nil {
		t.Fatal(err)
	}
}

// Jana log: queue scaled 3 -> 1, legacy replicas still running on
// the shared base volume. Re-apply must not false-conflict.
func TestPreflightScaleDownExtrasNoFalseConflict(t *testing.T) {
	freshHome(t)
	legacy := []vm.VMMount{{Volume: "queue-data", Dest: "/data"}}
	seedVM(t, "shop-queue-001", "queue", "running", legacy)
	seedVM(t, "shop-queue-002", "queue", "running", legacy)
	y := &image.KotoYML{Koto: 1, Name: "shop",
		Volumes: []image.YMLVolume{{Name: "queue-data", Size: "5G", Format: "ext4"}},
		Services: []image.YMLService{
			svc("queue", func(s *image.YMLService) {
				s.Replicas = 1
				s.Volumes = []string{"queue-data:/data"}
			}),
		}}
	warnings, err := preflightConflicts(y, filepath.Join(t.TempDir(), "firecracker.yml"))
	if err != nil {
		t.Fatalf("false conflict on scale-down re-apply: %v", err)
	}
	joined := strings.Join(warnings, "\n")
	if !strings.Contains(joined, "scale-down: vm shop-queue-001") ||
		!strings.Contains(joined, "scale-down: vm shop-queue-002") {
		t.Fatalf("missing scale-down warnings: %s", joined)
	}
}

// A foreign VM (not this project/service) writing the same volume
// still conflicts — extras exclusion must not weaken that.
func TestPreflightForeignWriterStillConflicts(t *testing.T) {
	freshHome(t)
	seedVM(t, "other-queue-001", "queue", "running", []vm.VMMount{{Volume: "queue-data", Dest: "/data"}})
	// Relabel as foreign project.
	v, err := vm.Load("other-queue-001")
	if err != nil {
		t.Fatal(err)
	}
	v.Labels["com.koto.project"] = "other"
	if err := vm.Save(v); err != nil {
		t.Fatal(err)
	}
	y := &image.KotoYML{Koto: 1, Name: "shop",
		Volumes:  []image.YMLVolume{{Name: "queue-data", Size: "5G", Format: "ext4"}},
		Services: []image.YMLService{svc("queue", func(s *image.YMLService) { s.Volumes = []string{"queue-data:/data"} })},
	}
	if _, err := preflightConflicts(y, filepath.Join(t.TempDir(), "firecracker.yml")); err == nil ||
		!strings.Contains(err.Error(), "writable volume queue-data has 2 writers") {
		t.Fatalf("foreign writer: %v", err)
	}
}

// Scale 3 -> 1: extras removed before the desired VM starts, so
// the shared volume/IP are free when it boots.
func TestApplyScaleDownBeforeStart(t *testing.T) {
	freshHome(t)
	legacy := []vm.VMMount{{Volume: "queue-data", Dest: "/data"}}
	seedVM(t, "shop-queue-001", "queue", "running", legacy)
	seedVM(t, "shop-queue-002", "queue", "running", legacy)
	seedVM(t, "shop-queue", "queue", "exited", legacy)

	dir := t.TempDir()
	yml := filepath.Join(dir, "firecracker.yml")
	body := "koto: 1\nname: shop\n" +
		"volumes:\n  queue-data: {size: 5G, format: ext4}\n" +
		"services:\n  queue:\n    image: queue:latest\n    replicas: 1\n    volumes: [\"queue-data:/data\"]\n"
	if err := os.WriteFile(yml, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var extrasAtStart []string
	c := vm.Cmds{
		ForceKill: func(v *vm.KotoVM) {},
		StartVM: func(v *vm.KotoVM, foreground bool) error {
			for _, n := range []string{"shop-queue-001", "shop-queue-002"} {
				if _, err := vm.Load(n); err == nil {
					extrasAtStart = append(extrasAtStart, n)
				}
			}
			return nil
		},
	}
	if err := ApplyCmd([]string{"-f", yml}, c); err != nil {
		t.Fatalf("apply scale-down: %v", err)
	}
	if len(extrasAtStart) != 0 {
		t.Fatalf("extras still present at desired start: %v", extrasAtStart)
	}
	for _, n := range []string{"shop-queue-001", "shop-queue-002"} {
		if _, err := vm.Load(n); err == nil {
			t.Fatalf("extra %s not removed", n)
		}
	}
}

// Models: squashfs packed size is not drift; tiny empty-seed
// volume repacks only when seed gains content and nothing
// running has it attached.
func TestModelsSquashfsDriftAndRecreate(t *testing.T) {
	freshHome(t)
	if err := volume.Save(&volume.Volume{Name: "models", Format: "squashfs", ReadOnly: true, Size: 4096}); err != nil {
		t.Fatal(err)
	}
	y := &image.KotoYML{Koto: 1, Name: "shop",
		Volumes:  []image.YMLVolume{{Name: "models", Size: "2G", Format: "squashfs", ReadOnly: true}},
		Services: []image.YMLService{svc("api", nil)},
	}
	warnings, err := preflightConflicts(y, filepath.Join(t.TempDir(), "firecracker.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(warnings, "\n"), "size drift") {
		t.Fatalf("squashfs size drift warned: %v", warnings)
	}

	seed := t.TempDir()
	if err := os.WriteFile(filepath.Join(seed, ".keep"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	existing := &volume.Volume{Name: "models", Format: "squashfs", Size: 4096}
	if squashfsRecreateNeeded(existing, seed, false) {
		t.Fatal("empty seed must not recreate")
	}
	if err := os.WriteFile(filepath.Join(seed, "model.bin"), []byte("weights"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !squashfsRecreateNeeded(existing, seed, false) {
		t.Fatal("seed with content + tiny volume must recreate")
	}
	if squashfsRecreateNeeded(existing, seed, true) {
		t.Fatal("attached running must not recreate")
	}
	big := &volume.Volume{Name: "models", Format: "squashfs", Size: 10 << 20}
	if squashfsRecreateNeeded(big, seed, false) {
		t.Fatal("non-tiny volume must not recreate")
	}
}
