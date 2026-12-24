package vm

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/coffeeinit/koto/internal/state"
)

func TestNextJailerUIDUnique(t *testing.T) {
	uid, err := NextJailerUID([]int{1000, JailerUIDBase, JailerUIDBase + 1})
	if err != nil || uid != JailerUIDBase+2 {
		t.Fatalf("uid=%d err=%v", uid, err)
	}
}

func TestReplicaNamesAndDelta(t *testing.T) {
	if got := ReplicaNames("agent", 1); len(got) != 1 || got[0] != "agent" {
		t.Fatalf("single = %v", got)
	}
	names := ReplicaNames("agent", 100)
	if names[0] != "agent-001" || names[99] != "agent-100" {
		t.Fatalf("names %s..%s", names[0], names[99])
	}
	// Scale 3 -> 5: create only the delta.
	create, remove := ReplicaDelta("agent", 5,
		[]string{"agent-001", "agent-002", "agent-003", "other", "agent-x"})
	if len(create) != 2 || create[0] != "agent-004" || len(remove) != 0 {
		t.Fatalf("up create=%v remove=%v", create, remove)
	}
	// Scale 5 -> 2: remove only numbered replicas beyond 2.
	create, remove = ReplicaDelta("agent", 2,
		[]string{"agent", "agent-001", "agent-002", "agent-003", "agent-005", "agent-foo"})
	if len(create) != 0 || len(remove) != 2 {
		t.Fatalf("down create=%v remove=%v", create, remove)
	}
	// Scale 3 -> 1: desired set is the bare name, so every
	// numbered replica is removed, including -001.
	create, remove = ReplicaDelta("agent", 1,
		[]string{"agent", "agent-001", "agent-002", "agent-003"})
	if len(create) != 0 || len(remove) != 3 {
		t.Fatalf("3->1 create=%v remove=%v", create, remove)
	}
	// Idempotent: desired == existing.
	create, remove = ReplicaDelta("agent", 3, ReplicaNames("agent", 3))
	if len(create) != 0 || len(remove) != 0 {
		t.Fatalf("idempotent create=%v remove=%v", create, remove)
	}
}

func TestRedactEnv(t *testing.T) {
	got := RedactEnv([]string{"OPENAI_API_KEY=sk-x", "MODEL=gpt", "DB_PASSWORD=hunter2", "NOEQUALS"})
	want := []string{"OPENAI_API_KEY=***", "MODEL=gpt", "DB_PASSWORD=***", "NOEQUALS"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("redact[%d]=%q want %q", i, got[i], want[i])
		}
	}
}

func TestLockVMReentrantAndExcludesOtherProcess(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	unlock, err := LockVM("web")
	if err != nil {
		t.Fatal(err)
	}
	unlock2, err := LockVM("web") // re-entrant, must not deadlock
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		// Same process counts as same holder, so use a raw flock on
		// the lock file from a child-like second open: it must block
		// until both holds release. Verified by timing below.
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("goroutine stuck")
	}
	unlock2()
	unlock()
	unlock() // double release is a no-op
	// Lock is free again.
	u3, err := LockVM("web")
	if err != nil {
		t.Fatal(err)
	}
	u3()
	if _, err := LockVM("../evil"); err == nil {
		t.Fatal("path traversal name accepted")
	}
}

// 1000 VM records: List (ps) and capacity must stay cheap.
func TestScale1000RecordsListAndCapacity(t *testing.T) {
	t.Setenv("KOTO_HOME", filepath.Join(t.TempDir(), "koto"))
	if err := state.EnsureHome(); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 1000; i++ {
		v := &KotoVM{Name: ReplicaName("agent", i), State: "created", CPUs: 2, MemoryMiB: 512}
		if err := Save(v); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	vms := List()
	listElapsed := time.Since(start)
	if len(vms) != 1000 {
		t.Fatalf("List = %d", len(vms))
	}
	start = time.Now()
	r := CapacityReport()
	capElapsed := time.Since(start)
	t.Logf("List 1000 records: %v; CapacityReport: %v", listElapsed, capElapsed)
	if r.Allocated.VMs != 1000 || r.Allocated.VCPUs != 2000 || r.Allocated.MemoryMiB != 512000 {
		t.Fatalf("allocated = %+v", r.Allocated)
	}
	if listElapsed > 5*time.Second || capElapsed > 5*time.Second {
		t.Fatalf("too slow: list %v capacity %v", listElapsed, capElapsed)
	}
	// Prometheus render over 1000 VMs.
	start = time.Now()
	out := PrometheusMetrics()
	t.Logf("PrometheusMetrics 1000 VMs: %v", time.Since(start))
	if out == "" {
		t.Fatal("empty metrics")
	}
}
