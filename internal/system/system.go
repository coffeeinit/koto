// Package system holds koto system: df, prune, start, stop, restart, logs and status.
package system

import (
	"io"
	"os"
	"path/filepath"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/host"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/supervisor"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

// Group implements koto system <verb>.
func Group(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageSystem)
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "df":
		return df(args)
	case "prune":
		return prune(args)
	case "start":
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageSystemStart)
		}
		names := vm.RestartableNames()
		if len(names) == 0 {
			util.Outf("no VMs configured for automatic restart")
			return nil
		}
		return supervisor.CmdStart(names)
	case "status", "info":
		return host.InfoCmd(args)
	case "logs":
		return logs(args)
	case "stop":
		names := args
		if len(names) == 0 {
			for _, v := range vm.List() {
				names = append(names, v.Name)
			}
		}
		return supervisor.CmdStop(names)
	case "restart":
		names := args
		if len(names) == 0 {
			for _, v := range vm.List() {
				names = append(names, v.Name)
			}
		}
		return supervisor.CmdRestart(names)
	case "-h", "--help", "help":
		return nil
	}
	return errs.Fail(errs.ExitUsage, "unknown system command %q. Run koto help system.", verb)
}

func df(args []string) error {
	var lf cli.ListFlags
	fs := cli.NewFlags()
	cli.AddListFlags(fs, &lf)
	args, err := fs.Parse(args, cli.UsageSystemDf)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "system df takes no arguments")
	}
	imgs := image.ListImages()
	// Allocated, inode-deduped: hardlinked tags/kernels count once.
	imgSize := util.DirSize(state.StatePath("images"))
	var shared int64
	for _, i := range imgs {
		shared += i.SharedBytes()
	}
	kernelSize := util.DirSize(state.StatePath("kernels"))
	vms := vm.List()
	vmSize := util.DirSize(state.StatePath("vms"))
	vols := volume.List()
	var volSize int64
	for _, v := range vols {
		volSize += volume.UsedBytes(v.Name)
	}
	rows := []map[string]any{
		{"Type": "Images", "Count": len(imgs), "Size": util.HumanSize(imgSize), "size_bytes": imgSize},
		{"Type": "Kernels", "Count": kernelCount(), "Size": util.HumanSize(kernelSize), "size_bytes": kernelSize},
		{"Type": "VMs", "Count": len(vms), "Size": util.HumanSize(vmSize), "size_bytes": vmSize},
		{"Type": "Volumes", "Count": len(vols), "Size": util.HumanSize(volSize), "size_bytes": volSize},
		{"Type": "Shared (deduped)", "Count": 0, "Size": util.HumanSize(shared), "size_bytes": shared},
		{"Type": "Total", "Count": len(imgs) + len(vms) + len(vols), "Size": util.HumanSize(imgSize + kernelSize + vmSize + volSize), "size_bytes": imgSize + kernelSize + vmSize + volSize},
	}
	cols := []cli.Column{{Key: "Type", Header: "TYPE"}, {Key: "Count", Header: "COUNT"}, {Key: "Size", Header: "SIZE"}}
	return cli.RenderRows(rows, cols, lf, "Type")
}

func prune(args []string) error {
	var force bool
	fs := cli.NewFlags()
	fs.Bool("f,force", &force)
	args, err := fs.Parse(args, cli.UsageSystemPrune)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "system prune takes no arguments")
	}
	var exited []*vm.KotoVM
	used := map[string]bool{}
	for _, v := range vm.List() {
		if v.State == "exited" {
			exited = append(exited, v)
		}
		used[v.Image] = true
		if ref, err := image.ParseImageRef(v.Image); err == nil {
			used[ref.Repo+":"+ref.Tag] = true
		}
	}
	var unused []*image.Image
	var reclaimed int64
	for _, img := range image.ListImages() {
		if !used[img.Ref().String()] && !used[img.Name+":"+img.Tag] {
			unused = append(unused, img)
			if util.LinkCount(img.Rootfs()) <= 1 {
				reclaimed += util.AllocatedBytes(img.Rootfs())
			}
		}
	}
	for _, v := range exited {
		reclaimed += util.DirSize(vm.Dir(v.Name))
	}
	reclaimed += util.DirSize(state.StatePath("tmp"))
	if err := util.Confirm(force, "remove exited VMs, unused images and build tmp ("+util.HumanSize(reclaimed)+")"); err != nil {
		return err
	}
	for _, v := range exited {
		vm.CleanupVM(v)
		util.Outf("vm %s", v.Name)
	}
	for _, img := range unused {
		_ = os.RemoveAll(img.Dir())
		state.EmitEvent("image", img.Ref().String(), "prune", "")
		util.Outf("image %s", img.Ref().String())
	}
	entries, _ := os.ReadDir(state.StatePath("tmp"))
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(state.StatePath("tmp"), e.Name()))
	}
	util.Outf("reclaimed %s", util.HumanSize(reclaimed))
	return nil
}

func logs(args []string) error {
	if len(args) > 0 && args[0] == "export" {
		var output string
		fs := cli.NewFlags()
		fs.Str("o,output", &output)
		restArgs, err := fs.Parse(args[1:], cli.UsageSystemLogsExport)
		if err != nil {
			return err
		}
		if len(restArgs) != 0 || output == "" {
			return errs.Fail(errs.ExitUsage, cli.UsageSystemLogsExport)
		}
		data, err := os.ReadFile(state.StatePath("events.log"))
		if err != nil && !os.IsNotExist(err) {
			return errs.Fail(errs.ExitFailed, "read system logs: %v", err)
		}
		if err := os.WriteFile(output, data, 0o600); err != nil {
			return errs.Fail(errs.ExitFailed, "export system logs: %v", err)
		}
		util.Outf("%s", output)
		return nil
	}
	if len(args) != 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageSystemLogs)
	}
	f, err := os.Open(state.StatePath("events.log"))
	if err != nil {
		if os.IsNotExist(err) {
			util.Outf("no system events")
			return nil
		}
		return errs.Fail(errs.ExitFailed, "open system logs: %v", err)
	}
	defer f.Close()
	if _, err := io.Copy(os.Stdout, f); err != nil {
		return errs.Fail(errs.ExitFailed, "read system logs: %v", err)
	}
	return nil
}

func kernelCount() int {
	entries, _ := os.ReadDir(state.StatePath("kernels"))
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			n++
		}
	}
	return n
}
