package scheduler

import "testing"

func nodes() []Node {
	return []Node{
		{ID: "n1", Ready: true, MaxVMs: 1000, Allocatable: Resources{VCPUs: 128, MemoryMiB: 131072}},
		{ID: "n2", Ready: true, MaxVMs: 1000, Allocatable: Resources{VCPUs: 128, MemoryMiB: 131072},
			Allocated: Resources{VCPUs: 64, MemoryMiB: 65536}, VMCount: 16},
		{ID: "n3", Ready: false, Allocatable: Resources{VCPUs: 128, MemoryMiB: 131072}},
	}
}

func TestSpread100Agents(t *testing.T) {
	req := Request{Service: "agent", Replicas: 100, Strategy: Spread,
		Resources: Resources{VCPUs: 1, MemoryMiB: 512}}
	placed, unplaced := Schedule([]Request{req}, nodes(), nil)
	if len(unplaced) != 0 || len(placed) != 100 {
		t.Fatalf("placed=%d unplaced=%v", len(placed), unplaced)
	}
	counts := map[string]int{}
	for _, p := range placed {
		counts[p.NodeID]++
	}
	// n2 starts half full, so spread gives n1 more; n3 is not ready.
	if counts["n3"] != 0 || counts["n1"] <= counts["n2"] {
		t.Fatalf("spread counts = %v", counts)
	}
}

func TestBinpackAndAntiAffinityAndVolumePin(t *testing.T) {
	ns := nodes()
	ns[1].Volumes = map[string]bool{"pgdata": true}
	ns[0].Labels = map[string]string{"disk": "nvme"}
	placed, unplaced := Schedule([]Request{
		{Service: "db", Resources: Resources{VCPUs: 2, MemoryMiB: 1024}, RequireVolumes: []string{"pgdata"}},
		{Service: "app", Replicas: 2, Strategy: Binpack, AntiAffinityService: "app",
			Resources: Resources{VCPUs: 2, MemoryMiB: 512}},
	}, ns, nil)
	if len(unplaced) != 0 || len(placed) != 3 {
		t.Fatalf("placed=%v unplaced=%v", placed, unplaced)
	}
	if placed[0].NodeID != "n2" {
		t.Fatalf("db pinned to volume node, got %s", placed[0].NodeID)
	}
	if placed[1].NodeID == placed[2].NodeID {
		t.Fatalf("anti-affinity violated: %v", placed)
	}
}

func TestUnschedulableReasons(t *testing.T) {
	_, unplaced := Schedule([]Request{
		{Service: "huge", Resources: Resources{VCPUs: 2, MemoryMiB: 1 << 20}},
	}, nodes(), nil)
	if len(unplaced) != 1 || len(unplaced[0].Reasons) != 3 {
		t.Fatalf("unplaced = %+v", unplaced)
	}
}
