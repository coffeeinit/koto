package compose

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

// Docker-style flags (user report: `compose -f file up -d` said
// unknown flag "-d"): up -d/--detach, down -v/--volumes, ps -a/--all,
// logs -f/--follow --tail N|all, rm -f/--force.
func TestComposeDockerFlags(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KOTO_HOME", home)
	p := writeCompose(t, "name: proj\nservices:\n  web:\n    image: nginx:alpine\n    volumes:\n      - data:/data\nvolumes:\n  data:\n")

	// Existing exited VM: up -d starts it via the injected StartVM.
	v := &vm.KotoVM{Name: "proj-web", Image: "nginx:alpine", State: "exited",
		Labels: map[string]string{"com.koto.project": "proj", "com.koto.service": "web"}}
	if err := vm.Save(v); err != nil {
		t.Fatal(err)
	}
	started := false
	cmds := vm.Cmds{StartVM: func(v *vm.KotoVM, fg bool) error { started = true; return nil }}
	if err := Group([]string{"-f", p, "up", "-d"}, cmds); err != nil {
		t.Fatalf("compose up -d: %v", err)
	}
	if !started {
		t.Fatal("up -d did not start the existing VM")
	}
	if err := Group([]string{"-f", p, "up", "--detach", "web"}, cmds); err != nil {
		t.Fatalf("compose up --detach web: %v", err)
	}

	// ps -a / --all parse (default hides exited, -a shows them).
	for _, args := range [][]string{
		{"-f", p, "ps"}, {"-f", p, "ps", "-a"}, {"-f", p, "ps", "--all"},
	} {
		if err := Group(args, vm.Cmds{}); err != nil {
			t.Fatalf("compose %v: %v", args, err)
		}
	}

	// logs -f/--follow returns once VMs exited; --tail N and --tail all.
	if err := os.MkdirAll(filepath.Dir(vm.ConsolePath("proj-web")), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vm.ConsolePath("proj-web"),
		[]byte("2026-12-18T00:00:00Z line1\n2026-12-18T00:00:01Z line2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-f", p, "logs"},
		{"-f", p, "logs", "-f"},
		{"-f", p, "logs", "--follow", "--tail", "1"},
		{"-f", p, "logs", "--tail=all", "-t"},
		{"-f", p, "logs", "--tail", "0", "web"},
	} {
		if err := Group(args, vm.Cmds{}); err != nil {
			t.Fatalf("compose %v: %v", args, err)
		}
	}
	if err := Group([]string{"-f", p, "logs", "--tail", "bogus"}, vm.Cmds{}); err == nil {
		t.Fatal("logs --tail bogus must error")
	}

	// down without -v keeps the named volume; down -v removes it.
	volFile := volume.PathFor("data", "ext4")
	if err := os.MkdirAll(filepath.Dir(volFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(volFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Group([]string{"-f", p, "down"}, vm.Cmds{}); err != nil {
		t.Fatalf("compose down: %v", err)
	}
	if _, err := os.Stat(volFile); err != nil {
		t.Fatalf("down without -v removed the volume: %v", err)
	}
	if err := Group([]string{"-f", p, "down", "-v"}, vm.Cmds{}); err != nil {
		t.Fatalf("compose down -v: %v", err)
	}
	if _, err := os.Stat(volFile); !os.IsNotExist(err) {
		t.Fatal("down -v did not remove the named volume")
	}
	// down --volumes with the volume already gone is fine.
	if err := Group([]string{"-f", p, "down", "--volumes"}, vm.Cmds{}); err != nil {
		t.Fatalf("compose down --volumes (gone): %v", err)
	}

	// rm -f parses (no VMs left for the project).
	if err := Group([]string{"-f", p, "rm", "-f"}, vm.Cmds{}); err != nil {
		t.Fatalf("compose rm -f: %v", err)
	}
	// Unknown flags still error.
	if err := Group([]string{"-f", p, "up", "--nope"}, vm.Cmds{}); err == nil {
		t.Fatal("up --nope must error")
	}
}
