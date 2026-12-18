package host

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/coffeeinit/koto/internal/state"
)

func TestNodeDetailLocalOnly(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	d := CollectNodeDetail()
	if d.Role != "standalone" || d.CPUs == 0 || d.StateDir == "" {
		t.Fatalf("bad node detail: %+v", d)
	}
	if err := NodeCmd([]string{"detail", "--json"}); err != nil {
		t.Fatal(err)
	}
	if err := NodeCmd([]string{"join", "x"}); err == nil {
		t.Fatal("cluster join must not be faked in v1")
	}
}

func TestNodeDetailNumericJSON(t *testing.T) {
	b, err := json.Marshal(CollectNodeDetail())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"cpus", "memory_bytes", "disk_free_bytes", "storage_bytes", "vms_total", "images", "volumes", "networks"} {
		if _, ok := m[k].(float64); !ok {
			t.Fatalf("%s is %T, want JSON number", k, m[k])
		}
	}
	for _, k := range []string{"kvm", "kvm_read_write", "kernel_present"} {
		if _, ok := m[k].(bool); !ok {
			t.Fatalf("%s is %T, want bool", k, m[k])
		}
	}
}
