package guestagent

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/coffeeinit/koto/internal/agentproto"
	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
)

// CmdStats implements koto stats [--json] NAME...
func CmdStats(rest []string) error {
	var lf cli.ListFlags
	fs := cli.NewFlags()
	cli.AddListFlags(fs, &lf)
	args, err := fs.Parse(rest, cli.UsageByCmd["stats"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageStats)
	}
	var rows []map[string]any
	var firstErr error
	seen := map[string]bool{}
	for _, name := range args {
		if seen[name] {
			continue
		}
		seen[name] = true
		v, err := vm.Load(name)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		c, err := Dial(v)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		resp, err := c.Request(agentproto.Msg{Op: "stats"})
		c.Close()
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		s := resp.Stats
		if s == nil {
			if firstErr == nil {
				firstErr = errs.Fail(errs.ExitFailed, "guest in vm %s returned no stats", name)
			}
			continue
		}
		rows = append(rows, map[string]any{
			"Name": v.Name,
			"CPU":  fmt.Sprintf("%.1f%%", s.CPUPercent),
			"Mem":  fmt.Sprintf("%s / %s", util.HumanSize(int64(s.MemUsed)), util.HumanSize(int64(s.MemTotal))),
			"Disk": fmt.Sprintf("%s / %s", util.HumanSize(int64(s.DiskRead)), util.HumanSize(int64(s.DiskWrite))),
			"Net":  fmt.Sprintf("%s / %s", util.HumanSize(int64(s.NetRX)), util.HumanSize(int64(s.NetTX))),
			// Numeric fields for UI/widgets (koto-central): never parse human strings.
			"cpu_percent": s.CPUPercent, "mem_used_bytes": s.MemUsed, "mem_total_bytes": s.MemTotal,
			"disk_read_bytes": s.DiskRead, "disk_write_bytes": s.DiskWrite,
			"net_rx_bytes": s.NetRX, "net_tx_bytes": s.NetTX,
		})
	}
	cols := []cli.Column{{Key: "Name", Header: "NAME"}, {Key: "CPU", Header: "CPU"}, {Key: "Mem", Header: "MEM"}, {Key: "Disk", Header: "DISK R/W"}, {Key: "Net", Header: "NET RX/TX"}}
	if len(rows) > 0 {
		if err := cli.RenderRows(rows, cols, lf, "Name"); err != nil {
			return err
		}
	}
	return firstErr
}

// CmdTop implements koto top NAME... It lists the processes of the guest.
func CmdTop(rest []string) error {
	args, err := cli.NewFlags().Parse(rest, cli.UsageByCmd["top"])
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageTop)
	}
	for _, name := range args {
		v, err := vm.Load(name)
		if err != nil {
			return err
		}
		c, err := Dial(v)
		if err != nil {
			return err
		}
		resp, err := c.Request(agentproto.Msg{Op: "top"})
		c.Close()
		if err != nil {
			return err
		}
		if len(args) > 1 {
			util.Outf("%s:", name)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 3, ' ', 0)
		fmt.Fprintln(w, "PID\tPPID\tUSER\tTIME\tCOMMAND")
		for _, p := range resp.Procs {
			fmt.Fprintf(w, "%d\t%d\t%s\t%s\t%s\n", p.PID, p.PPID, p.User, p.Time, p.Command)
		}
		_ = w.Flush()
	}
	return nil
}
