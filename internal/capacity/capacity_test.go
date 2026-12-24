package capacity

import "testing"

func TestSumAllocatedSkipsExited(t *testing.T) {
	a := SumAllocated([]Usage{
		{Name: "a", CPUs: 2, MemoryMiB: 512, State: "running"},
		{Name: "b", CPUs: 1, MemoryMiB: 256, State: "created"},
		{Name: "c", CPUs: 8, MemoryMiB: 8192, State: "exited"},
	})
	if a.VMs != 2 || a.Running != 1 || a.VCPUs != 3 || a.MemoryMiB != 768 {
		t.Fatalf("allocated = %+v", a)
	}
}

func TestCheckRejectsOverMemoryAndVMCount(t *testing.T) {
	host := Host{CPUs: 8, MemTotalMiB: 16384}
	lim := DefaultLimits()
	// 100 agents x 512MiB = 51200MiB does not fit a 16GiB host.
	alloc := Allocated{VMs: 30, VCPUs: 60, MemoryMiB: 30 * 512}
	r := NewReport(host, alloc, lim)
	if err := r.Check(2, 512); err == nil {
		t.Fatal("expected memory rejection")
	}
	// Same request fits a 64GiB host.
	r2 := NewReport(Host{CPUs: 32, MemTotalMiB: 65536}, alloc, lim)
	if err := r2.Check(2, 512); err != nil {
		t.Fatalf("64GiB host should admit: %v", err)
	}
	// VM-count ceiling.
	r3 := NewReport(host, Allocated{VMs: 1000}, lim)
	if err := r3.Check(1, 16); err == nil {
		t.Fatal("expected max-VMs rejection")
	}
	// CPU overcommit ceiling: 8 CPUs x4 = 32 vCPUs.
	r4 := NewReport(host, Allocated{VMs: 16, VCPUs: 32, MemoryMiB: 1024}, lim)
	if err := r4.Check(1, 16); err == nil {
		t.Fatal("expected vCPU rejection")
	}
	if r2.FreeVMs != 970 || r2.FreeMemoryMiB <= 0 {
		t.Fatalf("headroom = %+v", r2)
	}
}

func TestLimitsFromEnv(t *testing.T) {
	t.Setenv("KOTO_MAX_VMS", "2000")
	t.Setenv("KOTO_MEM_OVERCOMMIT", "1.5")
	t.Setenv("KOTO_CPU_OVERCOMMIT", "junk")
	l := LimitsFromEnv()
	if l.MaxVMs != 2000 || l.MemOvercommit != 1.5 || l.CPUOvercommit != 4 {
		t.Fatalf("limits = %+v", l)
	}
}

func TestParseMeminfo(t *testing.T) {
	total, avail := ParseMeminfo("MemTotal:       16384000 kB\nMemFree: 100 kB\nMemAvailable:   8192000 kB\n")
	if total != 16000 || avail != 8000 {
		t.Fatalf("total=%d avail=%d", total, avail)
	}
}
