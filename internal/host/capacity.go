package host

import (
	"encoding/json"
	"fmt"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

// CapacityCmd implements koto host capacity [--json]: host size,
// allocated VM capacity, limits and headroom (docs/SCALE.md).
func CapacityCmd(rest []string) error {
	var asJSON bool
	fs := cli.NewFlags()
	fs.Bool("json", &asJSON)
	args, err := fs.Parse(rest, cli.UsageByCmd["host capacity"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["host capacity"])
	}
	r := vm.CapacityReport()
	if asJSON {
		b, _ := json.MarshalIndent(r, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	util.Outf("host:      %d CPUs, %dMiB RAM (%dMiB available), disk %dMiB free of %dMiB",
		r.Host.CPUs, r.Host.MemTotalMiB, r.Host.MemAvailMiB, r.Host.DiskFreeMiB, r.Host.DiskTotalMiB)
	util.Outf("allocated: %d VMs (%d running), %d vCPUs, %dMiB guest RAM",
		r.Allocated.VMs, r.Allocated.Running, r.Allocated.VCPUs, r.Allocated.MemoryMiB)
	util.Outf("limits:    max %d VMs, cpu overcommit x%.1f, mem overcommit x%.2f, reserved %dMiB (KOTO_MAX_VMS/KOTO_CPU_OVERCOMMIT/KOTO_MEM_OVERCOMMIT)",
		r.Limits.MaxVMs, r.Limits.CPUOvercommit, r.Limits.MemOvercommit, r.Limits.ReservedMemMiB)
	util.Outf("headroom:  %d VMs, %d vCPUs, %dMiB guest RAM", r.FreeVMs, r.FreeVCPUs, r.FreeMemoryMiB)
	// The two canonical shapes, so the number is never abstract.
	if r.FreeMemoryMiB > 0 {
		util.Outf("fits:      ~%d more ai-agent VMs (2 vCPU/512MiB) by RAM, ~%d by vCPU",
			r.FreeMemoryMiB/512, r.FreeVCPUs/2)
	}
	return nil
}
