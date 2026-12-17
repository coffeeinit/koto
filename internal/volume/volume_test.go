package volume

import (
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
)

func TestVolumeStoreAndAttachedQueries(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatalf("EnsureHome: %v", err)
	}

	v := &Volume{Name: "workspace", Size: 1024 * 1024 * 100, Created: "2026-01-01T00:00:00Z"}
	if err := Save(v); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load("workspace")
	if err != nil || loaded.Name != "workspace" {
		t.Fatalf("Load: %+v err=%v", loaded, err)
	}
	all := List()
	if len(all) != 1 || all[0].Name != "workspace" {
		t.Fatalf("List: %+v", all)
	}
	hooks := Hooks{
		VMs: func() []VMStatus {
			return []VMStatus{{Name: "py-vm", State: "running", Volumes: []string{"workspace"}}}
		},
	}
	att := AttachedTo(hooks, "workspace")
	if len(att) != 1 || att[0].Name != "py-vm" {
		t.Fatalf("AttachedTo: %+v", att)
	}
	if err := Remove("workspace"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
}
