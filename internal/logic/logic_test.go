package logic

import (
	"math/rand"
	"testing"

	"github.com/coffeeinit/koto/internal/capacity"
	"github.com/coffeeinit/koto/internal/scheduler"
)

func TestPlanShedRules(t *testing.T) {
	now := int64(10_000)
	vms := []VM{
		{Name: "active", State: "running", MemoryMiB: 512, LastActiveUnix: now - 10},
		{Name: "idle-old", State: "running", MemoryMiB: 256, LastActiveUnix: now - 3600},
		{Name: "idle-new", State: "running", MemoryMiB: 256, LastActiveUnix: now - 900},
		{Name: "db", State: "running", MemoryMiB: 1024, LastActiveUnix: now - 7200, Protected: true},
		{Name: "unknown", State: "running", MemoryMiB: 512, LastActiveUnix: 0},
		{Name: "already", State: "hibernated", MemoryMiB: 512, LastActiveUnix: now - 7200},
	}
	plan := PlanShed(vms, now, 600, 300)
	if len(plan.Hibernate) != 2 || plan.Hibernate[0] != "idle-old" || plan.Hibernate[1] != "idle-new" {
		t.Fatalf("plan = %+v, want idlest first [idle-old idle-new]", plan)
	}
	if plan.FreedMiB != 512 || plan.ShortfallMiB != 0 {
		t.Fatalf("freed/shortfall = %d/%d", plan.FreedMiB, plan.ShortfallMiB)
	}
	// Need more than idle can give: shortfall, active untouched.
	plan = PlanShed(vms, now, 600, 4096)
	if plan.ShortfallMiB != 4096-512 {
		t.Fatalf("shortfall = %d", plan.ShortfallMiB)
	}
	for _, n := range plan.Hibernate {
		if n == "active" || n == "db" || n == "unknown" {
			t.Fatalf("shed protected/active/unknown: %s", n)
		}
	}
	// Clock drift backwards: nothing looks idle, nothing shed.
	if p := PlanShed(vms, now-7200, 600, 256); len(p.Hibernate) != 0 {
		t.Fatalf("backwards clock shed %v", p.Hibernate)
	}
}

func TestAdmitIgnoresHibernated(t *testing.T) {
	host := capacity.Host{CPUs: 4, MemTotalMiB: 4096}
	limits := capacity.Limits{MaxVMs: 10, CPUOvercommit: 4, MemOvercommit: 1, ReservedMemMiB: 512}
	vms := []VM{{Name: "a", State: "running", CPUs: 1, MemoryMiB: 3000},
		{Name: "b", State: "hibernated", CPUs: 1, MemoryMiB: 3000}}
	if err := Admit(host, limits, vms, 1, 512); err != nil {
		t.Fatalf("hibernated RAM counted against admission: %v", err)
	}
	if err := Admit(host, limits, vms, 1, 1024); err == nil {
		t.Fatal("over-budget admission accepted")
	}
}

// Deterministic simulation: seeded random fleet events (create,
// wake, hibernate, crash=VM vanishes, partition=node unreachable,
// clock drift) driven only through the pure decisions. Invariants
// after every step: capacity never exceeded, one owner per VM,
// active/protected never shed. Same seed = same run.
func TestSimulationInvariants(t *testing.T) {
	for _, seed := range []int64{1, 42, 2026} {
		rng := rand.New(rand.NewSource(seed))
		host := capacity.Host{CPUs: 8, MemTotalMiB: 16384}
		limits := capacity.Limits{MaxVMs: 50, CPUOvercommit: 4, MemOvercommit: 1, ReservedMemMiB: 512}
		nodes := []scheduler.Node{
			{ID: "n1", Ready: true, MaxVMs: 50, Allocatable: scheduler.Resources{VCPUs: 32, MemoryMiB: 15872}},
			{ID: "n2", Ready: true, MaxVMs: 50, Allocatable: scheduler.Resources{VCPUs: 32, MemoryMiB: 15872}},
		}
		owner := map[string]string{} // vm -> node, exactly one
		var vms []VM
		now := int64(1_000_000)
		for step := 0; step < 2000; step++ {
			now += int64(rng.Intn(120))
			if rng.Intn(50) == 0 {
				now -= int64(rng.Intn(3600)) // clock drift backwards
			}
			switch rng.Intn(5) {
			case 0: // create if admitted + placed
				name := string(rune('a'+rng.Intn(26))) + string(rune('0'+rng.Intn(10)))
				if owner[name] != "" {
					continue
				}
				mem := 128 * (1 + rng.Intn(8))
				if Admit(host, limits, vms, 1, mem) != nil {
					continue
				}
				placed, _ := Place([]scheduler.Request{{Service: name, Resources: scheduler.Resources{VCPUs: 1, MemoryMiB: mem}}}, nodes, nil)
				if len(placed) != 1 {
					continue
				}
				owner[name] = placed[0].NodeID
				vms = append(vms, VM{Name: name, State: "running", CPUs: 1, MemoryMiB: mem, LastActiveUnix: now, Protected: rng.Intn(10) == 0})
			case 1: // activity
				if len(vms) > 0 {
					vms[rng.Intn(len(vms))].LastActiveUnix = now
				}
			case 2: // pressure: shed idle only
				plan := PlanShed(vms, now, 600, 512)
				byName := map[string]*VM{}
				for i := range vms {
					byName[vms[i].Name] = &vms[i]
				}
				for _, n := range plan.Hibernate {
					v := byName[n]
					if v.Protected || now-v.LastActiveUnix < 600 {
						t.Fatalf("seed %d step %d: shed active/protected %s", seed, step, n)
					}
					v.State = "hibernated"
				}
			case 3: // wake if admitted
				for i := range vms {
					if vms[i].State == "hibernated" && Admit(host, limits, vms, 0, vms[i].MemoryMiB) == nil {
						// Admit counts the waking VM's RAM as new; its
						// own hibernated record holds none. CPUs already
						// counted via created? No: hibernated excluded
						// entirely, so pass its CPUs too.
						if Admit(host, limits, vms, vms[i].CPUs, vms[i].MemoryMiB) == nil {
							vms[i].State = "running"
							vms[i].LastActiveUnix = now
						}
						break
					}
				}
			case 4: // crash / partition: a VM or node vanishes
				if len(vms) > 0 && rng.Intn(2) == 0 {
					i := rng.Intn(len(vms))
					delete(owner, vms[i].Name)
					vms = append(vms[:i], vms[i+1:]...)
				} else {
					nodes[rng.Intn(len(nodes))].Ready = rng.Intn(2) == 0
				}
			}
			// Invariants.
			resident := 0
			for _, v := range vms {
				if Resident(v.State) {
					resident += v.MemoryMiB
				}
				if owner[v.Name] == "" {
					t.Fatalf("seed %d step %d: vm %s has no owner", seed, step, v.Name)
				}
			}
			if int64(resident) > host.MemTotalMiB-limits.ReservedMemMiB {
				t.Fatalf("seed %d step %d: resident %dMiB exceeds budget", seed, step, resident)
			}
		}
	}
}
