package vm

import "testing"

func TestSnapshotVMInfoTrackDirtyPages(t *testing.T) {
	v := &KotoVM{Name: "web", State: "running", Image: "alpine:3.20", CPUs: 2, MemoryMiB: 512,
		Network: "default", IP: "172.20.0.2", TrackDirtyPages: true,
		Passthrough: []VMPassthroughConfig{{ID: "gpu0", PCIAddress: "0000:01:00.0"}}}
	info := SnapshotVMInfo(v)
	if !info.TrackDirtyPages || info.Passthrough != 1 || info.Name != "web" || info.CPUs != 2 {
		t.Fatalf("SnapshotVMInfo = %+v", info)
	}
	v.TrackDirtyPages = false
	if SnapshotVMInfo(v).TrackDirtyPages {
		t.Fatal("TrackDirtyPages must mirror the record")
	}
}
