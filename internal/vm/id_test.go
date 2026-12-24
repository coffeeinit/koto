package vm

import "testing"

func TestVMIDBackfillAndPrefixLoad(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	v := &KotoVM{Name: "shop-api", State: "created",
		Mounts: []VMMount{{Volume: "queue-data", Dest: "/data"}, {Dest: "/host"}}}
	if err := Save(v); err != nil {
		t.Fatal(err)
	}
	if len(v.ID) != 32 {
		t.Fatalf("ID not assigned: %q", v.ID)
	}
	if v.Mounts[0].DriveID != "queue_data" || v.Mounts[1].DriveID == "" {
		t.Fatalf("drive IDs: %+v", v.Mounts)
	}
	got, err := Load(v.ID[:12])
	if err != nil || got.Name != "shop-api" || got.ID != v.ID {
		t.Fatalf("prefix load: %+v err=%v", got, err)
	}
	// Stable across saves.
	if err := Save(got); err != nil || got.ID != v.ID {
		t.Fatalf("ID must be stable: %q vs %q", got.ID, v.ID)
	}
}
