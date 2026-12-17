package apply

import (
	"os"
	"path/filepath"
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
