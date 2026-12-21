// Package scheduler is the pure placement function koto-central
// uses to decide which node a VM replica lands on. No I/O, no
// clock, deterministic: same inputs, same placements, so it is
// unit-testable without a fleet. Central owns persistence, leases
// and fencing; this package only answers "where, and if nowhere,
// why not" over heartbeat snapshots. See docs/SCALE.md.
package scheduler

import (
	"fmt"
	"sort"
)

// Strategy picks the scoring direction.
type Strategy int

const (
	// Binpack fills the fullest node that still fits (fewer hosts
	// awake, better for app/db consolidation).
	Binpack Strategy = iota
	// Spread fills the emptiest node (better for AI-agent pools:
	// one host loss takes out the fewest agents).
	Spread
)

// Resources is one VM's ask, or a node's budget.
type Resources struct {
	VCPUs     int `json:"vcpus"`
	MemoryMiB int `json:"memory_mib"`
	DiskGiB   int `json:"disk_gib,omitempty"`
}

// Node is one heartbeat snapshot of a koto host.
type Node struct {
	ID          string            `json:"id"`
	Region      string            `json:"region,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Allocatable Resources         `json:"allocatable"` // total minus host reserve
	Allocated   Resources         `json:"allocated"`   // sum of VM records on the node
	VMCount     int               `json:"vm_count"`
	MaxVMs      int               `json:"max_vms"` // 0 = no count limit
	Ready       bool              `json:"ready"`
	Cordoned    bool              `json:"cordoned,omitempty"` // draining: no new placements
	Images      map[string]bool   `json:"images,omitempty"`   // present locally (soft preference)
	Volumes     map[string]bool   `json:"volumes,omitempty"`  // local volumes (hard pin)
}

// Existing is a VM already placed, for anti-affinity accounting.
type Existing struct {
	Service string
	NodeID  string
}

// Request is one service's placement ask.
type Request struct {
	Service string
	// Replicas is how many VMs to place (default 1 when <= 0).
	Replicas  int
	Resources Resources
	Image     string
	// NodeSelector is a hard label match (e.g. disk=nvme).
	NodeSelector map[string]string
	// RequireVolumes hard-pins to a node holding these local volumes
	// (a DB VM cannot move away from its data).
	RequireVolumes []string
	// AntiAffinityService: at most one replica of this service per
	// node, counting Existing placements.
	AntiAffinityService string
	Strategy            Strategy
}

// Placement is one decided replica.
type Placement struct {
	Service string   `json:"service"`
	Replica int      `json:"replica"` // 1-based
	NodeID  string   `json:"node_id"`
	Score   float64  `json:"score"`
	Reasons []string `json:"reasons,omitempty"`
}

// Unschedulable is one replica that fit nowhere, with the per-node
// rejection reasons an operator needs.
type Unschedulable struct {
	Service string   `json:"service"`
	Replica int      `json:"replica"`
	Reasons []string `json:"reasons"`
}

// Schedule places every request's replicas in order. Each placement
// updates the in-memory allocation, so a batch of 100 agents spreads
// or packs correctly instead of all landing on the first node that
// fit the first one. Input slices are not mutated.
func Schedule(reqs []Request, nodes []Node, existing []Existing) ([]Placement, []Unschedulable) {
	work := make([]Node, len(nodes))
	copy(work, nodes)
	sort.Slice(work, func(i, j int) bool { return work[i].ID < work[j].ID })

	onNode := map[string]map[string]int{} // service -> node -> count
	for _, e := range existing {
		if onNode[e.Service] == nil {
			onNode[e.Service] = map[string]int{}
		}
		onNode[e.Service][e.NodeID]++
	}

	var placed []Placement
	var unplaced []Unschedulable
	for _, req := range reqs {
		replicas := req.Replicas
		if replicas <= 0 {
			replicas = 1
		}
		for r := 1; r <= replicas; r++ {
			best := -1
			var bestScore float64
			var reasons []string
			for i := range work {
				n := &work[i]
				if why := rejectReason(req, n, onNode); why != "" {
					reasons = append(reasons, fmt.Sprintf("%s: %s", n.ID, why))
					continue
				}
				score := scoreNode(req, n)
				if best < 0 || better(req.Strategy, score, bestScore) {
					best, bestScore = i, score
				}
			}
			if best < 0 {
				unplaced = append(unplaced, Unschedulable{Service: req.Service, Replica: r, Reasons: reasons})
				continue
			}
			n := &work[best]
			n.Allocated.VCPUs += req.Resources.VCPUs
			n.Allocated.MemoryMiB += req.Resources.MemoryMiB
			n.Allocated.DiskGiB += req.Resources.DiskGiB
			n.VMCount++
			if onNode[req.Service] == nil {
				onNode[req.Service] = map[string]int{}
			}
			onNode[req.Service][n.ID]++
			p := Placement{Service: req.Service, Replica: r, NodeID: n.ID, Score: bestScore}
			if req.Image != "" && n.Images[req.Image] {
				p.Reasons = append(p.Reasons, "image already present")
			}
			placed = append(placed, p)
		}
	}
	return placed, unplaced
}

func better(strategy Strategy, score, best float64) bool {
	if strategy == Spread {
		return score < best
	}
	return score > best
}

// rejectReason returns "" when the node can take the request.
func rejectReason(req Request, n *Node, onNode map[string]map[string]int) string {
	switch {
	case !n.Ready:
		return "not ready"
	case n.Cordoned:
		return "cordoned (draining)"
	case n.MaxVMs > 0 && n.VMCount+1 > n.MaxVMs:
		return fmt.Sprintf("VM count %d at limit %d", n.VMCount, n.MaxVMs)
	}
	for k, v := range req.NodeSelector {
		if n.Labels[k] != v {
			return fmt.Sprintf("label %s=%q, want %q", k, n.Labels[k], v)
		}
	}
	for _, vol := range req.RequireVolumes {
		if !n.Volumes[vol] {
			return fmt.Sprintf("volume %s not on this node", vol)
		}
	}
	if req.AntiAffinityService != "" && onNode[req.AntiAffinityService][n.ID] > 0 {
		return fmt.Sprintf("anti-affinity: %s already on this node", req.AntiAffinityService)
	}
	if n.Allocated.VCPUs+req.Resources.VCPUs > n.Allocatable.VCPUs {
		return fmt.Sprintf("vCPUs %d+%d > allocatable %d", n.Allocated.VCPUs, req.Resources.VCPUs, n.Allocatable.VCPUs)
	}
	if n.Allocated.MemoryMiB+req.Resources.MemoryMiB > n.Allocatable.MemoryMiB {
		return fmt.Sprintf("memory %d+%dMiB > allocatable %dMiB", n.Allocated.MemoryMiB, req.Resources.MemoryMiB, n.Allocatable.MemoryMiB)
	}
	if req.Resources.DiskGiB > 0 && n.Allocatable.DiskGiB > 0 &&
		n.Allocated.DiskGiB+req.Resources.DiskGiB > n.Allocatable.DiskGiB {
		return fmt.Sprintf("disk %d+%dGiB > allocatable %dGiB", n.Allocated.DiskGiB, req.Resources.DiskGiB, n.Allocatable.DiskGiB)
	}
	return ""
}

// scoreNode is dominant-resource utilisation after placement, with a
// small bonus when the image is already on the node (no pull).
func scoreNode(req Request, n *Node) float64 {
	util := func(used, add, total int) float64 {
		if total <= 0 {
			return 0
		}
		return float64(used+add) / float64(total)
	}
	score := util(n.Allocated.VCPUs, req.Resources.VCPUs, n.Allocatable.VCPUs)
	if m := util(n.Allocated.MemoryMiB, req.Resources.MemoryMiB, n.Allocatable.MemoryMiB); m > score {
		score = m
	}
	if req.Image != "" && n.Images[req.Image] {
		if req.Strategy == Spread {
			score -= 0.01
		} else {
			score += 0.01
		}
	}
	return score
}
