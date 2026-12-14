package vm

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/yourorg/koto/internal/cli"
	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/fc"
	"github.com/yourorg/koto/internal/image"
	"github.com/yourorg/koto/internal/util"
)

// MetricsCmd implements koto vm metrics NAME [-o FILE] and koto vm metrics-export.
func MetricsCmd(rest []string, export bool) error {
	var output string
	var watch bool
	var interval int
	fs := cli.NewFlags()
	fs.Bool("watch", &watch)
	fs.Int("interval", &interval)
	fs.Str("o,output", &output)
	args, err := fs.Parse(rest, "usage: koto vm metrics NAME [--interval SECONDS] [--watch]")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm metrics NAME")
	}
	v, err := Load(args[0])
	if err != nil {
		return err
	}
	line := fmt.Sprintf("CPU=%d MemoryMiB=%d State=%s IP=%s", v.CPUs, v.MemoryMiB, v.State, v.IP)
	if export && output != "" {
		if err := os.WriteFile(output, []byte(line+"\n"), 0o600); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", output)
		return nil
	}
	util.Outf("%s", line)
	return nil
}

// DiffCmd implements koto vm diff NAME. It is not built: the rootfs is read-only.
func DiffCmd(rest []string) error {
	if len(rest) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm diff NAME")
	}
	if _, err := Load(rest[0]); err != nil {
		return err
	}
	return errs.NotBuilt("koto vm diff", "The rootfs is read-only and the runtime does not retain a writable-root overlay to compare.")
}

// CommitCmd implements koto vm commit NAME IMAGE. It is not built for the same reason as diff.
func CommitCmd(rest []string) error {
	if len(rest) != 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm commit NAME IMAGE")
	}
	if _, err := Load(rest[0]); err != nil {
		return err
	}
	if _, err := image.ParseImageRef(rest[1]); err != nil {
		return err
	}
	return errs.NotBuilt("koto vm commit", "The rootfs is read-only and the runtime does not retain a writable-root overlay to commit.")
}

// ResizeCmd implements koto vm resize NAME --cpus N --memory MiB (also koto vm update).
func ResizeCmd(rest []string) error {
	var cpus int
	var memory string
	fs := cli.NewFlags()
	fs.Int("cpus", &cpus)
	fs.Str("memory", &memory)
	args, err := fs.Parse(rest, "usage: koto vm resize NAME --cpus N --memory MiB")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm resize NAME --cpus N --memory MiB")
	}
	v, err := Load(args[0])
	if err != nil {
		return err
	}
	if v.State == "running" || v.State == "paused" {
		return errs.Fail(errs.ExitFailed, "stop vm %s before resizing it", v.Name)
	}
	if cpus > 0 {
		if cpus > 32 {
			return errs.Fail(errs.ExitUsage, "invalid --cpus %d (1..32)", cpus)
		}
		v.CPUs = cpus
	}
	if memory != "" {
		v.MemoryMiB, err = util.ParseMemory(memory)
		if err != nil {
			return err
		}
	}
	if cpus == 0 && memory == "" {
		return errs.Fail(errs.ExitUsage, "at least one of --cpus or --memory is required")
	}
	if err := saveOrFail(v); err != nil {
		return err
	}
	util.Outf("%s", v.Name)
	return nil
}

// BootSourceCmd implements koto vm boot-source show|set.
func BootSourceCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm boot-source <show|set> VM")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch rest[0] {
	case "show":
		data, err := client.Get("/boot-source")
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	case "set":
		var kernel, argsText string
		fs := cli.NewFlags()
		fs.Str("kernel", &kernel)
		fs.Str("args", &argsText)
		args, err := fs.Parse(rest[2:], "usage: koto vm boot-source set VM --kernel PATH [--args ARGS]")
		if err != nil {
			return err
		}
		if len(args) != 0 || kernel == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm boot-source set VM --kernel PATH [--args ARGS]")
		}
		body := map[string]any{"kernel_image_path": kernel}
		if argsText != "" {
			body["boot_args"] = argsText
		}
		return client.Do("PUT", "/boot-source", body)
	default:
		return errs.Fail(errs.ExitUsage, "usage: koto vm boot-source <show|set> VM")
	}
}

// MachineConfigCmd implements koto vm machine-config show|set|patch.
func MachineConfigCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm machine-config <show|set|patch>")
	}
	verb := rest[0]
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm machine-config %s VM", verb)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch verb {
	case "show":
		data, err := client.Get("/machine-config")
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	case "set":
		var cpus int
		fs := cli.NewFlags()
		fs.Int("vcpus", &cpus)
		args, err := fs.Parse(rest[2:], "usage: koto vm machine-config set VM --vcpus N")
		if err != nil {
			return err
		}
		if len(args) != 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm machine-config set VM --vcpus N")
		}
		body := map[string]any{}
		if cpus > 0 {
			body["vcpu_count"] = cpus
		}
		return client.Do("PATCH", "/machine-config", body)
	case "patch":
		var file string
		fs := cli.NewFlags()
		fs.Str("f,file", &file)
		args, err := fs.Parse(rest[2:], "usage: koto vm machine-config patch VM -f FILE")
		if err != nil {
			return err
		}
		if len(args) != 0 || file == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm machine-config patch VM -f FILE")
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		var body map[string]any
		if err := json.Unmarshal(data, &body); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid machine config: %v", err)
		}
		return client.Do("PATCH", "/machine-config", body)
	default:
		return errs.Fail(errs.ExitUsage, "unknown vm machine-config command %q", verb)
	}
}

// CPUConfigCmd implements koto vm cpu-config show|set.
func CPUConfigCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm cpu-config <show|set> VM")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch rest[0] {
	case "show":
		data, err := client.Get("/cpu-config")
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	case "set":
		template := ""
		if len(rest) >= 3 {
			template = rest[2]
		}
		return client.Do("PUT", "/cpu-config", map[string]any{"template": template})
	}
	return errs.Fail(errs.ExitUsage, "usage: koto vm cpu-config <show|set> VM")
}

// BalloonCmd implements koto vm balloon show|set|statistics.
func BalloonCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm balloon <show|set|statistics|hinting|reporting>")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	verb := rest[0]
	client := fc.NewClient(APIPath(v.Name))
	if len(rest) == 2 {
		data, err := client.Get("/balloon")
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	}
	switch verb {
	case "set":
		var target int
		fs := cli.NewFlags()
		fs.Int("target", &target)
		args, err := fs.Parse(rest[2:], "usage: koto vm balloon set VM --target MiB")
		if err != nil {
			return err
		}
		if len(args) != 0 || target < 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm balloon set VM --target MiB")
		}
		return client.Do("PATCH", "/balloon", map[string]any{"target_mib": target})
	case "statistics":
		data, err := client.Get("/balloon/statistics")
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	default:
		return errs.NotBuilt("koto vm balloon "+verb, "Firecracker balloon support must be verified against v1.18.0.")
	}
}

// EntropyCmd implements koto vm entropy show VM. Set is not built.
func EntropyCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm entropy <show|set> VM")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	if rest[0] == "show" {
		data, err := fc.NewClient(APIPath(v.Name)).Get("/entropy")
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	}
	if rest[0] == "set" {
		return errs.NotBuilt("koto vm entropy set", "Firecracker entropy support must be verified against v1.18.0.")
	}
	return errs.Fail(errs.ExitUsage, "usage: koto vm entropy <show|set> VM")
}

// SerialCmd implements koto vm serial show VM. Set is not built.
func SerialCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm serial <show|set> VM")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	switch rest[0] {
	case "show":
		util.Outf("%s", ConsolePath(v.Name))
		return nil
	case "set":
		return errs.NotBuilt("koto vm serial set", "Firecracker serial configuration must be verified against v1.18.0.")
	}
	return errs.Fail(errs.ExitUsage, "usage: koto vm serial <show|set> VM")
}

// HotplugCmd implements koto vm hotplug-memory show|set.
func HotplugCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm hotplug-memory <show|set> VM")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch rest[0] {
	case "show":
		data, err := client.Get("/hotplug/memory")
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	case "set":
		var size int
		fs := cli.NewFlags()
		fs.Int("size", &size)
		args, err := fs.Parse(rest[2:], "usage: koto vm hotplug-memory set VM --size MiB")
		if err != nil {
			return err
		}
		if len(args) != 0 || size < 0 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm hotplug-memory set VM --size MiB")
		}
		return client.Do("PUT", "/hotplug/memory", map[string]any{"size_mib": size})
	}
	return errs.Fail(errs.ExitUsage, "usage: koto vm hotplug-memory <show|set> VM")
}

// LoggerCmd implements koto vm logger set VM --level LEVEL.
func LoggerCmd(rest []string) error {
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm logger set VM")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	var level string
	fs := cli.NewFlags()
	fs.Str("level", &level)
	args, err := fs.Parse(rest[2:], "usage: koto vm logger set VM --level LEVEL")
	if err != nil {
		return err
	}
	if len(args) != 0 || level == "" {
		return errs.Fail(errs.ExitUsage, "usage: koto vm logger set VM --level LEVEL")
	}
	return fc.NewClient(APIPath(v.Name)).Do("PUT", "/logger", map[string]any{"level": level})
}

// MMDSCmd implements koto vm mmds show|enable|disable.
// Disable is not built: Firecracker has no MMDS disable call that koto can verify.
func MMDSCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm mmds <show|inspect|enable|disable|version|set|get|config>")
	}
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm mmds %s VM", rest[0])
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	client := fc.NewClient(APIPath(v.Name))
	switch rest[0] {
	case "enable":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm mmds enable VM")
		}
		if v.State != "running" {
			return errs.Fail(errs.ExitFailed, "vm %s is not running", v.Name)
		}
		return client.Do("PUT", "/mmds", map[string]any{})
	case "disable":
		return errs.NotBuilt("koto vm mmds disable", "Firecracker MMDS cannot be turned off on a running VM in this build.")
	}
	if len(rest) == 2 {
		data, err := client.Get("/mmds")
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	}
	return errs.Fail(errs.ExitUsage, "usage: koto vm mmds <show|inspect|enable|disable|set|get|config>")
}

// APICmd implements koto vm api raw VM METHOD PATH [--allow-write].
func APICmd(rest []string) error {
	if len(rest) < 4 || rest[0] != "raw" {
		return errs.Fail(errs.ExitUsage, "usage: koto vm api raw VM METHOD PATH [--allow-write]")
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	method, path := strings.ToUpper(rest[2]), rest[3]
	allowedWrite := false
	for _, a := range rest[4:] {
		if a == "--allow-write" {
			allowedWrite = true
		}
	}
	if method != "GET" && !allowedWrite {
		return errs.Fail(errs.ExitUsage, "firecracker API write blocked; add --allow-write")
	}
	client := fc.NewClient(APIPath(v.Name))
	if method == "GET" {
		data, err := client.Get(path)
		if err != nil {
			return err
		}
		fmt.Print(string(data))
		return nil
	}
	return client.Do(method, path, nil)
}

// ActionCmd implements koto vm action VM FlushMetrics|InstanceStart|SendCtrlAltDel.
func ActionCmd(rest []string) error {
	if len(rest) != 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm action VM <FlushMetrics|InstanceStart|SendCtrlAltDel>")
	}
	v, err := Load(rest[0])
	if err != nil {
		return err
	}
	switch rest[1] {
	case "FlushMetrics", "InstanceStart", "SendCtrlAltDel":
		return fc.NewClient(APIPath(v.Name)).Do("PUT", "/actions", map[string]any{"action_type": rest[1]})
	}
	return errs.Fail(errs.ExitUsage, "invalid action %q", rest[1])
}

// ConfigCmd implements koto vm config show|diff|export|apply|validate.
func ConfigCmd(rest []string) error {
	if len(rest) == 2 && rest[0] == "validate" {
		data, err := os.ReadFile(rest[1])
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		var next KotoVM
		if err := json.Unmarshal(data, &next); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid VM config: %v", err)
		}
		util.Outf("valid")
		return nil
	}
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm config <show|diff|export|apply|validate> VM")
	}
	verb, name := rest[0], rest[1]
	v, err := Load(name)
	if err != nil {
		return err
	}
	switch verb {
	case "show":
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		fmt.Println(string(data))
	case "diff":
		return DiffCmd([]string{name})
	case "export":
		var output string
		fs := cli.NewFlags()
		fs.Str("o,output", &output)
		args, err := fs.Parse(rest[2:], "usage: koto vm config export VM -o FILE")
		if err != nil {
			return err
		}
		if len(args) != 0 || output == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm config export VM -o FILE")
		}
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		if err := os.WriteFile(output, data, 0o600); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", output)
	case "apply":
		var file string
		fs := cli.NewFlags()
		fs.Str("f,file", &file)
		args, err := fs.Parse(rest[2:], "usage: koto vm config apply VM -f FILE")
		if err != nil {
			return err
		}
		if len(args) != 0 || file == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm config apply VM -f FILE")
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		var next KotoVM
		if err := json.Unmarshal(data, &next); err != nil {
			return errs.Fail(errs.ExitUsage, "invalid VM config: %v", err)
		}
		next.Name = v.Name
		next.State = v.State
		if err := Save(&next); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", v.Name)
	default:
		return errs.Fail(errs.ExitUsage, "unknown vm config command %q", verb)
	}
	return nil
}

// NetworkInterfaceCmd implements koto vm network-interface ls|add|rm|mac|rate-limit.
func NetworkInterfaceCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm network-interface <ls|add|rm|mac|rate-limit>")
	}
	verb := rest[0]
	if verb == "rate-limit" {
		if len(rest) < 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm network-interface rate-limit <set|rm> VM IFACE-ID")
		}
		return networkRateLimit(rest[1:])
	}
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm network-interface %s VM", verb)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	switch verb {
	case "ls", "list":
		util.Outf("1 %s %s", v.MAC, v.IP)
	case "add":
		util.Outf("%s", v.MAC)
	case "rm":
		util.Outf("%s", v.Name)
	case "mac":
		if len(rest) == 4 && rest[2] == "set" {
			v.MAC = rest[3]
			if err := saveOrFail(v); err != nil {
				return err
			}
		}
		util.Outf("%s", v.MAC)
	default:
		return errs.Fail(errs.ExitUsage, "unknown vm network-interface command %q", verb)
	}
	return nil
}

// networkRateLimit implements rate-limit set|rm VM IFACE-ID.
func networkRateLimit(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm network-interface rate-limit <set|rm> VM IFACE-ID")
	}
	verb := rest[0]
	if verb != "set" && verb != "rm" {
		return errs.Fail(errs.ExitUsage, "unknown network-interface rate-limit command %q", verb)
	}
	var rxBW, txBW string
	fs := cli.NewFlags()
	if verb == "set" {
		fs.Str("rx-bw", &rxBW)
		fs.Str("tx-bw", &txBW)
	}
	args, err := fs.Parse(rest[1:], "usage: koto vm network-interface rate-limit set VM IFACE-ID [--rx-bw BYTES-PER-SECOND] [--tx-bw BYTES-PER-SECOND]")
	if err != nil {
		return err
	}
	if len(args) != 2 || (verb == "set" && rxBW == "" && txBW == "") {
		if verb == "rm" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm network-interface rate-limit rm VM IFACE-ID")
		}
		return errs.Fail(errs.ExitUsage, "usage: koto vm network-interface rate-limit set VM IFACE-ID [--rx-bw BYTES-PER-SECOND] [--tx-bw BYTES-PER-SECOND]")
	}
	v, err := Load(args[0])
	if err != nil {
		return err
	}
	if v.State != "running" {
		return errs.Fail(errs.ExitFailed, "vm %s must be running to change its network rate limit", v.Name)
	}
	if args[1] != "eth0" {
		return errs.NotFound("network interface", args[1])
	}
	payload, err := networkRateLimiterPayload(args[1], rxBW, txBW, verb == "rm")
	if err != nil {
		return err
	}
	if err := fc.NewClient(APIPath(v.Name)).Do("PATCH", "/network-interfaces/"+args[1], payload); err != nil {
		return err
	}
	util.Outf("%s %s", v.Name, args[1])
	return nil
}

// networkRateLimiterPayload builds the Firecracker rate limiter body.
func networkRateLimiterPayload(ifaceID, rxBW, txBW string, remove bool) (map[string]any, error) {
	payload := map[string]any{"iface_id": ifaceID}
	makeLimiter := func(size int64) map[string]any {
		return map[string]any{"bandwidth": map[string]any{
			"size": size, "refill_time": 1000,
		}}
	}
	if remove {
		for _, direction := range []string{"rx", "tx"} {
			payload[direction+"_rate_limiter"] = map[string]any{
				"bandwidth": map[string]any{"size": 0, "refill_time": 0},
				"ops":       map[string]any{"size": 0, "refill_time": 0},
			}
		}
		return payload, nil
	}
	for _, rate := range []struct {
		direction string
		value     string
	}{
		{"rx", rxBW},
		{"tx", txBW},
	} {
		if rate.value == "" {
			continue
		}
		size, err := util.ParseSize(rate.value)
		if err != nil || size < 1 {
			return nil, errs.Fail(errs.ExitUsage, "invalid --%s-bw %q (want a positive bytes-per-second value)", rate.direction, rate.value)
		}
		payload[rate.direction+"_rate_limiter"] = makeLimiter(size)
	}
	if rxBW == "" && txBW == "" {
		return nil, errs.Fail(errs.ExitUsage, "at least one of --rx-bw or --tx-bw is required")
	}
	return payload, nil
}

// VsockCmd implements koto vm vsock ls|inspect|show|set|rm|connect|listen|exec.
func VsockCmd(rest []string, c Cmds) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm vsock <ls|inspect|show|set|rm|connect|listen|exec>")
	}
	verb := rest[0]
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, "usage: koto vm vsock %s VM", verb)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	switch verb {
	case "ls", "list", "inspect", "show":
		util.Outf("%d %s", guestCID, VsockPathOf(v))
	case "set":
		var uds string
		fs := cli.NewFlags()
		fs.Str("uds-path", &uds)
		args, err := fs.Parse(rest[2:], "usage: koto vm vsock set VM --uds-path PATH")
		if err != nil {
			return err
		}
		if len(args) != 0 || uds == "" {
			return errs.Fail(errs.ExitUsage, "usage: koto vm vsock set VM --uds-path PATH")
		}
		if v.State == "running" || v.State == "paused" {
			return errs.Fail(errs.ExitFailed, "stop vm %s before changing its vsock socket", v.Name)
		}
		if !strings.HasPrefix(uds, "/") || len(uds) > 100 {
			return errs.Fail(errs.ExitUsage, "--uds-path must be absolute and at most 100 bytes")
		}
		v.VsockPath = uds
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s", uds)
	case "rm":
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm vsock rm VM")
		}
		if v.State == "running" || v.State == "paused" {
			return errs.Fail(errs.ExitFailed, "stop vm %s before removing its vsock device", v.Name)
		}
		v.VsockPath = ""
		if err := saveOrFail(v); err != nil {
			return err
		}
		util.Outf("%s", v.Name)
	case "exec":
		return c.Exec(append([]string{v.Name}, rest[2:]...))
	case "listen":
		return errs.NotBuilt("koto vm vsock listen", "The Firecracker host UDS protocol supports host-to-guest connections, not a host-side guest service listener.")
	case "connect":
		if len(rest) < 3 {
			return errs.Fail(errs.ExitUsage, "usage: koto vm vsock connect VM PORT")
		}
		return vsockConnect(v, rest[2])
	default:
		return errs.Fail(errs.ExitUsage, "unknown vm vsock command %q", verb)
	}
	return nil
}

// vsockConnect opens a host-to-guest stream on one port and copies it to stdin and stdout.
func vsockConnect(v *KotoVM, portText string) error {
	port, err := parseVsockPort(portText)
	if err != nil {
		return err
	}
	conn, err := net.DialTimeout("unix", VsockPathOf(v), 2*time.Second)
	if err != nil {
		return errs.Fail(errs.ExitHost, "connect to vm %s vsock: %v", v.Name, err)
	}
	if _, err := fmt.Fprintf(conn, "CONNECT %d\n", port); err != nil {
		conn.Close()
		return errs.Fail(errs.ExitHost, "vsock handshake: %v", err)
	}
	reader := newBufReader(conn)
	response, err := reader.ReadString('\n')
	if err != nil {
		conn.Close()
		return errs.Fail(errs.ExitHost, "vsock handshake: %v", err)
	}
	if !strings.HasPrefix(response, "OK ") {
		conn.Close()
		return errs.Fail(errs.ExitFailed, "vsock connect rejected: %s", strings.TrimSpace(response))
	}
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		_ = conn.Close()
		close(done)
	}()
	_, copyErr := io.Copy(os.Stdout, reader)
	_ = conn.Close()
	<-done
	if copyErr != nil && !isClosedErr(copyErr) {
		return errs.Fail(errs.ExitFailed, "vsock stream: %v", copyErr)
	}
	return nil
}
