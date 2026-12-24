package apply

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/vm"
)

func TestApplyPreflightListsAllMissingPaths(t *testing.T) {
	dir := t.TempDir()
	yml := filepath.Join(dir, "firecracker.yml")
	body := "koto: 1\nname: t\n" +
		"kernels:\n  edge: {path: ./kernels/vmlinux-edge}\n" +
		"volumes:\n  models: {size: 1G, format: squashfs, seed: ./seed/models, read_only: true}\n" +
		"services:\n  api:\n    image: app\n    kernel: nosuchkernel\n    env_file: [.env.missing]\n"
	if err := os.WriteFile(yml, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	err := ApplyCmd([]string{"-f", yml, "--dry-run"}, vm.Cmds{})
	if err == nil {
		t.Fatal("want preflight error")
	}
	for _, want := range []string{"seed/models", "vmlinux-edge", ".env.missing", "nosuchkernel", "nothing created"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("preflight error missing %q:\n%v", want, err)
		}
	}
}

func TestExamplesFullPathsResolve(t *testing.T) {
	for _, f := range []string{"../../firecracker.yml", "../../examples/full/firecracker.yml"} {
		if err := ApplyCmd([]string{"-f", f, "--dry-run"}, vm.Cmds{}); err != nil {
			t.Fatalf("apply --dry-run %s: %v", f, err)
		}
	}
}
