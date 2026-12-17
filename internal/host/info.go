package host

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/config"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

// HostMemTotal returns the total host memory in bytes, read from /proc/meminfo.
func HostMemTotal() uint64 {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				n, _ := strconv.ParseUint(f[1], 10, 64)
				return n * 1024
			}
		}
	}
	return 0
}

// InfoCmd implements koto info [--json] and koto system info.
func InfoCmd(rest []string) error {
	var asJSON bool
	fs := cli.NewFlags()
	fs.Bool("json", &asJSON)
	args, err := fs.Parse(rest, cli.UsageByCmd["info"])
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errs.Fail(errs.ExitUsage, "info takes no arguments")
	}
	fcVer := fc.Version()
	if fcVer == "" {
		fcVer = "not installed"
	}
	info := map[string]any{
		"KotoVersion":     KotoVersion,
		"HostCPUs":        runtime.NumCPU(),
		"HostMemory":      util.HumanSize(int64(HostMemTotal())),
		"KVM":             util.FileExists("/dev/kvm"),
		"Firecracker":     fcVer,
		"Kernel":          config.KernelPath(),
		"KernelPresent":   util.FileExists(config.KernelPath()),
		"Home":            homeDir(),
		"Images":          len(image.ListImages()),
		"VMs":             len(vm.List()),
		"Volumes":         len(volume.List()),
		"Networks":        len(network.List()),
		"DefaultNetwork":  errs.DefaultSubnet,
		"DefaultRegistry": config.DefaultRegistry(),
	}
	if asJSON {
		b, _ := json.MarshalIndent(info, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	keys := make([]string, 0, len(info))
	for k := range info {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "%s:\t%v\n", k, info[k])
	}
	return w.Flush()
}
