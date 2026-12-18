package host

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"syscall"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/config"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

// NodeDetail is the local node report (v1: single host only).
// Cluster registration/join is v1.1 roadmap and is not faked here:
// Role is always "standalone" and Cluster always "none (v1.1)".
type NodeDetail struct {
	Hostname        string `json:"hostname"`
	Role            string `json:"role"`
	Cluster         string `json:"cluster"`
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	CPUs            int    `json:"cpus"`
	MemoryBytes     uint64 `json:"memory_bytes"`
	Memory          string `json:"memory"`
	KVM             bool   `json:"kvm"`
	KVMReadWrite    bool   `json:"kvm_read_write"`
	Firecracker     string `json:"firecracker"`
	FirecrackerWant string `json:"firecracker_target"`
	Kernel          string `json:"kernel"`
	KernelPresent   bool   `json:"kernel_present"`
	StateDir        string `json:"state_dir"`
	DiskFreeBytes   int64  `json:"disk_free_bytes"`
	DiskFree        string `json:"disk_free"`
	StorageBytes    int64  `json:"storage_bytes"`
	Storage         string `json:"storage"`
	VMsTotal        int    `json:"vms_total"`
	VMsRunning      int    `json:"vms_running"`
	VMsPaused       int    `json:"vms_paused"`
	VMsExited       int    `json:"vms_exited"`
	Images          int    `json:"images"`
	Volumes         int    `json:"volumes"`
	Networks        int    `json:"networks"`
}

// CollectNodeDetail gathers the local node report.
func CollectNodeDetail() NodeDetail {
	hostname, _ := os.Hostname()
	kvmRW := false
	if f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0); err == nil {
		f.Close()
		kvmRW = true
	}
	var free int64
	var st syscall.Statfs_t
	if err := syscall.Statfs(state.Home(), &st); err == nil {
		free = int64(st.Bavail) * st.Bsize
	}
	d := NodeDetail{
		Hostname: hostname, Role: "standalone", Cluster: "none (cluster joins in v1.1)",
		OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU(),
		MemoryBytes: HostMemTotal(), KVM: util.FileExists("/dev/kvm"), KVMReadWrite: kvmRW,
		Firecracker: fc.Version(), FirecrackerWant: fc.TargetVersion,
		Kernel: config.KernelPath(), KernelPresent: util.FileExists(config.KernelPath()),
		StateDir: state.Home(), DiskFreeBytes: free,
		StorageBytes: util.DirSize(state.Home()),
		Images:       len(image.ListImages()), Volumes: len(volume.List()), Networks: len(network.List()),
	}
	if d.Firecracker == "" {
		d.Firecracker = "not installed"
	}
	d.Memory = util.HumanSize(int64(d.MemoryBytes))
	d.DiskFree = util.HumanSize(free)
	d.Storage = util.HumanSize(d.StorageBytes)
	for _, v := range vm.List() {
		d.VMsTotal++
		switch v.State {
		case "running":
			d.VMsRunning++
		case "paused":
			d.VMsPaused++
		default:
			d.VMsExited++
		}
	}
	return d
}

// NodeCmd implements koto node [detail|ls] [--json] [-o json].
func NodeCmd(rest []string) error {
	var asJSON bool
	var output string
	fs := cli.NewFlags()
	fs.Bool("json", &asJSON)
	fs.Str("o,output", &output)
	args, err := fs.Parse(rest, cli.UsageByCmd["node"])
	if err != nil {
		return err
	}
	if output == "json" {
		asJSON = true
	} else if output != "" && output != "table" && output != "wide" {
		return errs.Fail(errs.ExitUsage, "invalid -o/--output %q (want table or json)", output)
	}
	if len(args) > 1 || (len(args) == 1 && args[0] != "detail" && args[0] != "ls" && args[0] != "list" && args[0] != "show") {
		return errs.Fail(errs.ExitUsage, "%s", cli.UsageByCmd["node"])
	}
	d := CollectNodeDetail()
	if asJSON {
		b, _ := json.MarshalIndent(d, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	util.Outf("node        %s (%s, %s)", d.Hostname, d.Role, d.Cluster)
	util.Outf("os/arch     %s/%s  cpus=%d  memory=%s", d.OS, d.Arch, d.CPUs, d.Memory)
	util.Outf("kvm         present=%v read_write=%v", d.KVM, d.KVMReadWrite)
	util.Outf("firecracker %s (target %s)", d.Firecracker, d.FirecrackerWant)
	util.Outf("kernel      %s (present=%v)", d.Kernel, d.KernelPresent)
	util.Outf("state       %s  storage=%s  disk_free=%s", d.StateDir, d.Storage, d.DiskFree)
	util.Outf("vms         total=%d running=%d paused=%d exited=%d", d.VMsTotal, d.VMsRunning, d.VMsPaused, d.VMsExited)
	util.Outf("images=%d volumes=%d networks=%d", d.Images, d.Volumes, d.Networks)
	return nil
}
