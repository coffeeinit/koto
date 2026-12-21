package vm

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/state"
)

// PrometheusMetrics renders host/VM/image/firewall gauges in
// Prometheus text exposition format for `koto metrics prometheus`.
// Scrape it from cron/systemd-timer into a node-exporter textfile,
// or serve it from any tiny HTTP wrapper; koto has no daemon.
func PrometheusMetrics() string {
	vms := List()
	byState := map[string]int{}
	denyDefault, openEgress, jailed := 0, 0, 0
	for _, v := range vms {
		byState[v.State]++
		if v.Egress == "nat" {
			openEgress++
		} else {
			denyDefault++
		}
		if v.Jailer != nil && v.Jailer.Enabled {
			jailed++
		}
	}
	r := CapacityReport()
	var b strings.Builder
	gauge := func(name, help string, value float64, labels string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s gauge\n%s%s %v\n", name, help, name, name, labels, value)
	}
	states := make([]string, 0, len(byState))
	for st := range byState {
		states = append(states, st)
	}
	sort.Strings(states)
	b.WriteString("# HELP koto_vms VMs by state.\n# TYPE koto_vms gauge\n")
	for _, st := range states {
		fmt.Fprintf(&b, "koto_vms{state=%q} %d\n", st, byState[st])
	}
	gauge("koto_vms_allocated", "Non-exited VMs holding capacity.", float64(r.Allocated.VMs), "")
	gauge("koto_vcpus_allocated", "Allocated vCPUs.", float64(r.Allocated.VCPUs), "")
	gauge("koto_guest_memory_allocated_mib", "Allocated guest RAM MiB.", float64(r.Allocated.MemoryMiB), "")
	gauge("koto_host_cpus", "Host CPUs.", float64(r.Host.CPUs), "")
	gauge("koto_host_memory_total_mib", "Host RAM MiB.", float64(r.Host.MemTotalMiB), "")
	gauge("koto_capacity_free_vms", "VM slots left under KOTO_MAX_VMS.", float64(r.FreeVMs), "")
	gauge("koto_capacity_free_memory_mib", "Guest RAM budget left MiB.", float64(r.FreeMemoryMiB), "")
	gauge("koto_images", "Images in the local store.", float64(len(image.ListImages())), "")
	gauge("koto_vms_firewall_deny_default", "VMs with deny-default egress.", float64(denyDefault), "")
	gauge("koto_vms_firewall_open_egress", "VMs with explicit open NAT egress.", float64(openEgress), "")
	gauge("koto_vms_jailed", "VMs with jailer isolation.", float64(jailed), "")
	// DNS-filter refusals are the deny counter we can read without
	// root/nft: one audit line per refused name.
	if data, err := os.ReadFile(filepath.Join(state.Home(), "firewall", "dns-audit.log")); err == nil {
		refused := 0
		for _, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, "DENY dns") {
				refused++
			}
		}
		fmt.Fprintf(&b, "# HELP koto_dns_refused_total Non-allowlisted DNS names refused by the host filter.\n# TYPE koto_dns_refused_total counter\nkoto_dns_refused_total %d\n", refused)
	}
	return b.String()
}
