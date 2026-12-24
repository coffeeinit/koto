// Package logic is koto's pure decision core (celld's logic-crate
// lesson, CLI-sized): admission, placement and shedding decisions as
// pure functions over plain structs. No I/O, no clock reads, no
// globals — callers pass time in, so the simulation tests can inject
// crashes, partitions and clock drift deterministically and prove
// invariants without KVM. Fleet/central concerns (leases, fencing,
// ownership records) deliberately do NOT live here; they arrive with
// koto-central. This package only answers local questions: does it
// fit, where does it go, what gets hibernated under pressure.
package logic

import (
	"sort"

	"github.com/coffeeinit/koto/internal/capacity"
	"github.com/coffeeinit/koto/internal/scheduler"
)

// VM is one local VM as the decision core sees it.
type VM struct {
	Name      string
	State     string // created|running|paused|hibernated|exited
	CPUs      int
	MemoryMiB int
	// LastActiveUnix is the last guest activity (exec/port traffic)
	// the caller observed; 0 = unknown, treated as active (never
	// shed what we cannot prove idle).
	LastActiveUnix int64
	// Protected VMs (db, control) are never shed.
	Protected bool
}

// Resident reports whether the VM holds guest RAM right now.
// Hibernated and exited VMs hold disk only — that is the whole
// point of hibernation.
func Resident(state string) bool {
	return state == "created" || state == "running" || state == "paused"
}

// Admit decides whether one more VM fits the host, using the same
// capacity model as doctor/scheduler. Hibernated VMs do not count
// against RAM, so waking one is an admission decision too.
func Admit(host capacity.Host, limits capacity.Limits, vms []VM, cpus, memoryMiB int) error {
	usages := make([]capacity.Usage, 0, len(vms))
	for _, v := range vms {
		usages = append(usages, capacity.Usage{Name: v.Name, CPUs: v.CPUs, MemoryMiB: v.MemoryMiB, State: v.State})
	}
	return capacity.NewReport(host, capacity.SumAllocated(usages), limits).Check(cpus, memoryMiB)
}

// Place is the placement decision, delegated to the pure scheduler.
func Place(reqs []scheduler.Request, nodes []scheduler.Node, existing []scheduler.Existing) ([]scheduler.Placement, []scheduler.Unschedulable) {
	return scheduler.Schedule(reqs, nodes, existing)
}

// ShedPlan is the hibernation decision under memory pressure.
type ShedPlan struct {
	// Hibernate lists VM names to hibernate, idlest first.
	Hibernate []string
	// FreedMiB is the guest RAM the plan releases.
	FreedMiB int
	// ShortfallMiB > 0 means even shedding every idle VM does not
	// reach the target; the caller must refuse admission instead of
	// touching active VMs.
	ShortfallMiB int
}

// PlanShed picks idle VMs to hibernate until needMiB is freed.
// Rules, in order: never shed active (idle < idleAfterSec), never
// shed protected, never shed unknown-activity, idlest first, name
// tie-break for determinism. nowUnix is passed in (clock-drift
// safe: a backwards clock makes VMs look less idle, never more).
func PlanShed(vms []VM, nowUnix, idleAfterSec int64, needMiB int) ShedPlan {
	if needMiB <= 0 {
		return ShedPlan{}
	}
	var idle []VM
	for _, v := range vms {
		if v.State != "running" || v.Protected || v.LastActiveUnix <= 0 {
			continue
		}
		if nowUnix-v.LastActiveUnix < idleAfterSec {
			continue
		}
		idle = append(idle, v)
	}
	sort.Slice(idle, func(i, j int) bool {
		if idle[i].LastActiveUnix != idle[j].LastActiveUnix {
			return idle[i].LastActiveUnix < idle[j].LastActiveUnix
		}
		return idle[i].Name < idle[j].Name
	})
	var plan ShedPlan
	for _, v := range idle {
		if plan.FreedMiB >= needMiB {
			break
		}
		plan.Hibernate = append(plan.Hibernate, v.Name)
		plan.FreedMiB += v.MemoryMiB
	}
	if plan.FreedMiB < needMiB {
		plan.ShortfallMiB = needMiB - plan.FreedMiB
	}
	return plan
}
