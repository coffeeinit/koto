package image

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/yamlx"
)

// YMLNetwork describes a network under networks: in firecracker.yml (koto: 1).
type YMLNetwork struct {
	Name                 string
	Driver               string // nat|isolated|bridged
	Bridge               string
	Subnet               string
	Gateway              string
	IPv6CIDR             string
	MTU                  int
	DNS                  []string
	IsolateLocalhost     *bool
	Outbound             string // nat|none|restricted
	OutboundAllow        []string
	OutboundDeny         []string
	Inbound              string // deny|allow
	InboundAllow         []string
	NetworkingMode       string
	NetworkingErr        string
	NetworkingDeprecated bool
	Labels               map[string]string
}

// YMLCopy describes a host-to-guest file copy step inside firecracker.yml images.
type YMLCopy struct {
	Src   string
	Dst   string
	Mode  string // copy mode: octal chmod applied to copied file(s), e.g. "0755"
	Chown string // copy chown: "uid:gid" applied in rootfs
}

// YMLJailer describes Firecracker jailer & sandbox parameters inside firecracker.yml.
// It is the parsed form of both the legacy jailer:/security: blocks and
// firecracker.jailer (swagger/jailer-CLI names: chroot_base_dir,
// new_pid_ns, resource_limits, cgroups).
type YMLJailer struct {
	Enabled       bool
	ID            string // jailer --id (default: VM name)
	ExecFile      string // jailer --exec-file (default: firecracker binary)
	UID           int
	UIDAuto       bool // uid: auto — per-VM allocated uid, never root
	UIDSet        bool // uid key present (explicit 0 is an error)
	GID           int
	GIDSet        bool
	ExtraArgs     []string // extra jailer argv, allowlist-validated
	ChrootDir     string   // chroot_dir (legacy) or chroot_base_dir (firecracker.jailer)
	NetNS         string
	PIDNS         bool
	NewPidNS      *bool // firecracker.jailer.new_pid_ns (explicit false honoured)
	Daemonize     *bool
	CgroupVersion string
	ParentCgroup  string
	NoFile        int               // resource_limits.no_file
	FSizeBytes    int64             // resource_limits.fsize (bytes; "2G" also accepted)
	Cgroups       map[string]string // cgroups: {file: value} -> jailer --cgroup file=value
	CgroupCPU     string
	CgroupMem     string
}

// YMLImage describes a YAML-native microVM image recipe under images: or top-level in firecracker.yml.
type YMLImage struct {
	Name           string
	From           string
	Kernel         string
	Context        string
	RootfsFormat   string // squashfs|ext4 (accepts format: or rootfs_format:)
	Size           string // optional ext4 size (e.g. "512M", "2G")
	SquashfsComp   string // zstd|gzip|xz|lz4
	Packages       []string
	Copy           []YMLCopy
	Symlinks       map[string]string
	Run            []string
	Steps          []string
	Labels         map[string]string
	Env            map[string]string
	User           string
	Workdir        string
	StopSignal     string
	Exposed        []string          // exposed:/expose: ports baked into image config
	Args           map[string]string // args:/build_args: defaults, ${VAR} substitution
	Healthcheck    string            // healthcheck: baked into image config
	Volumes        []string          // volumes: guest paths declared as volumes
	Strip          []string
	Keep           []string
	UsesDockerfile bool
	// Per-image baked firewall (images.<name>.firewall): each agent
	// type carries its own allowlist, even in a multi-image file.
	Profile              string
	Egress               string
	AllowOut             []string
	AllowIn              []string
	HasFirewall          bool
	NetworkingMode       string
	NetworkingErr        string
	NetworkingDeprecated bool
}

// YMLKernel describes a kernel under kernels: in firecracker.yml (koto: 1).
type YMLKernel struct {
	Name, Path, URL, Version, Arch, SHA256 string
	Default                                bool
}

// YMLDrive describes an extra block drive on a service.
type YMLDrive struct {
	ID, Volume, Path, Mount, IOEngine, CacheType, ImageFormat, PartUUID string
	Socket                                                              string
	ReadOnly, Discard, IsRoot                                           bool
	NumQueues, BlkSize, DmbSizeMiB                                      int
	RateLimiter                                                         *fc.RateLimiter
	Topology                                                            *fc.DriveTopology
}

// YMLPmem describes a virtio-pmem device on a service (pmem: or devices.pmem:).
type YMLPmem struct {
	ID, Path, Volume  string
	ReadOnly, RootDev bool
	RateLimiter       *fc.RateLimiter
}

// YMLPassthrough describes a device-passthrough device on a service.
type YMLPassthrough struct {
	ID, Type, HostDevice, PCIAddress, IOMMUGroup string
	MSIVectors, BarSizeMiB                       int
}

// YMLRunProfile describes a service/VM under services: or top-level runtime defaults in firecracker.yml.
type YMLRunProfile struct {
	Name                 string
	Image                string
	Kernel               string
	BuildContext         string
	StopTimeout          int
	Hostname             string
	Networks             []string
	DNS                  []string
	IP                   string
	DependsOn            []string
	Restart              string
	AutoRemove           bool
	Protected            bool
	Locked               bool
	Labels               map[string]string
	Annotations          map[string]string
	CPUs                 int
	Memory               string
	SMT                  bool
	CPUTemplate          string
	CPUConfig            string // path to cpu-config.json OR key in CustomCPUTemplates
	HugePages            string
	TrackDirtyPages      bool
	PCIeHotplugPorts     int
	BootArgs             string
	InitPath             string
	Initrd               string
	BalloonTarget        string
	MemHotplugTotal      string
	EntropyEnabled       bool
	MMDSVersion          string
	MMDSDisableHost      bool
	EnclaveEnabled       bool
	Jailer               *YMLJailer
	Seccomp              string // advanced|basic|off|FILE
	SeccompFilter        string // firecracker.seccomp.filter_path
	Firecracker          *YMLFirecracker
	Egress               string // nat|none|restricted (empty = deny-default)
	EgressAllow          []string
	EgressDeny           []string
	InboundAllow         []string
	NetworkingMode       string
	NetworkingErr        string
	NetworkingDeprecated bool
	Profile              string // e.g. ai-agent
	Replicas             int    // replicas: N -> name-001..name-NNN (0/1 = single VM)
	TTL                  string // e.g. 30m, 2h (supervisor kills VM after)
	IsolateLocalhost     *bool
	Drives               []YMLDrive
	Pmem                 []YMLPmem
	Passthrough          []YMLPassthrough
}

// YMLFirecracker is the canonical firecracker: block: raw Firecracker
// config mirroring the swagger FullVmConfiguration. The hyphenated
// FullVmConfiguration keys (machine-config, boot-source, cpu-config,
// memory-hotplug, mmds-config, network-interfaces, drives, pmem,
// device-passthrough) are canonical; the underscore spellings
// (machine_config, boot_source, cpu_config, memory_hotplug, mmds,
// network_interface) are accepted aliases. Pointer fields
// distinguish "unset" (inherit/default) from an explicit false/0.
// The legacy shortcut blocks (balloon:, memory_hotplug:, entropy:,
// enclave:, metadata.mmds:, boot:) are folded into this struct at
// parse time, with firecracker: winning on conflict, so hydration has
// exactly one source. Per-service, also under defaults: (inherited).
type YMLFirecracker struct {
	Machine           *YMLFCMachine
	Boot              *YMLFCBoot
	CPUConfig         *fc.CpuConfig // inline cpu-config: map, or cpu-config: "path.json" resolved at load (PUT /cpu-config)
	CPUConfigPath     string        // cpu-config: "path.json" as written; resolved into CPUConfig by LoadKotoYML
	Balloon           *YMLFCBalloon
	MemoryHotplug     *YMLFCHotplug
	Entropy           *YMLFCEntropy
	Serial            *YMLFCSerial
	Logger            *YMLFCLogger
	Metrics           *YMLFCMetrics
	MMDS              *YMLFCMMDS
	Vsock             *YMLFCVsock
	Enclave           *YMLFCEnclave
	NetworkInterface  *YMLFCNetIface   // eth0 (singular network_interface, or the eth0 network-interfaces[] entry)
	NetworkInterfaces []YMLFCNetIface  // network-interfaces[] verbatim (eth0 + extras)
	Drives            []YMLDrive       // firecracker.drives[] — folded into service Drives
	Pmem              []YMLPmem        // firecracker.pmem[] — folded into service Pmem
	Passthrough       []YMLPassthrough // firecracker.device-passthrough[] — folded into service Passthrough
	RootDrive         *YMLFCRootDrive
	Jailer            *YMLJailer
	Seccomp           *YMLFCSeccomp
	Process           *YMLFCProcess
}

// YMLFCProcess mirrors the Firecracker process flags (argv, not API):
// firecracker: {api_sock, config_file, seccomp_filter, enable_pci,
// log_path, metrics_path, level, show_level, show_log_origin,
// boot_timer, http_api_max_payload_size, mmds_size_limit, no_api,
// metadata}. Pointer bools distinguish unset from explicit false.
type YMLFCProcess struct {
	APISock               string
	ConfigFile            string
	SeccompFilter         string
	EnablePCI             *bool
	LogPath               string
	MetricsPath           string
	Level                 string
	ShowLevel             *bool
	ShowLogOrigin         *bool
	BootTimer             *bool
	HTTPAPIMaxPayloadSize int64
	MMDSSizeLimit         int64
	NoAPI                 *bool
	Metadata              string
}

// YMLFCMachine mirrors machine_config (PUT /machine-config).
type YMLFCMachine struct {
	VcpuCount        int
	MemSizeMiB       int
	SMT              *bool
	CPUTemplate      string
	HugePages        string
	TrackDirtyPages  *bool
	PCIeHotplugPorts *int
	MemBackendType   string // mem_backend.backend_type
	MemBackendPath   string // mem_backend.backend_path
}

// YMLFCBoot mirrors boot_source (PUT /boot-source).
type YMLFCBoot struct {
	KernelImagePath string
	BootArgs        string
	InitrdPath      string
}

// YMLFCBalloon mirrors balloon (PUT /balloon).
type YMLFCBalloon struct {
	AmountMiB             *int
	DeflateOnOOM          *bool
	StatsPollingIntervalS *int
	FreePageReporting     *bool
	FreePageHinting       *bool
}

// YMLFCHotplug mirrors memory_hotplug (PUT /hotplug/memory).
type YMLFCHotplug struct {
	Enabled          *bool // legacy memory_hotplug.enabled only
	TotalSizeMiB     int
	SlotSizeMiB      int
	BlockSizeMiB     int
	RequestedSizeMiB int
}

// YMLFCEntropy mirrors entropy (PUT /entropy).
type YMLFCEntropy struct {
	Enabled     *bool
	RateLimiter *fc.RateLimiter
}

// YMLFCSerial mirrors serial (PUT /serial).
type YMLFCSerial struct {
	OutPath     string // serial_out_path
	RateLimiter *fc.RateLimiter
}

// YMLFCLogger mirrors logger (PUT /logger).
type YMLFCLogger struct {
	LogPath       string
	Level         string
	ShowLevel     *bool
	ShowLogOrigin *bool
	Module        string
}

// YMLFCMetrics mirrors metrics (PUT /metrics).
type YMLFCMetrics struct {
	MetricsPath string
	EmitID      *bool
	Properties  map[string]string
}

// YMLFCMMDS mirrors mmds (PUT /mmds/config + PUT /mmds for data).
type YMLFCMMDS struct {
	Version           string
	IPv4Address       string
	NetworkInterfaces []string
	ImdsCompat        *bool
	DisableHostGet    *bool
	Data              map[string]any
}

// YMLFCVsock mirrors vsock (PUT /vsock).
type YMLFCVsock struct {
	GuestCID   int
	UDSPath    string
	VsockID    string
	DmbSizeMiB int
	Disabled   *bool
}

// YMLFCEnclave mirrors enclave (PUT /enclave).
type YMLFCEnclave struct {
	Enabled *bool
	Config  map[string]any
}

// YMLFCNetIface mirrors swagger NetworkInterface
// (PUT /network-interfaces/{iface_id}). The singular
// network_interface block is eth0 (iface_id, when set, must be
// eth0; host_dev_name overrides koto's generated TAP name);
// network-interfaces[] entries with another iface_id become extra
// interfaces and must name their host_dev_name (user-managed TAP).
type YMLFCNetIface struct {
	IfaceID     string
	HostDevName string
	GuestMAC    string
	MTU         int
	DmbSizeMiB  int
	RxRateLimit *fc.RateLimiter
	TxRateLimit *fc.RateLimiter
}

// YMLFCRootDrive mirrors root_drive (root drive rate_limiter).
type YMLFCRootDrive struct {
	RateLimiter *fc.RateLimiter
}

// YMLFCSeccomp mirrors seccomp (jailer/Firecracker seccomp selection).
type YMLFCSeccomp struct {
	Mode       string // advanced|basic|off
	FilterPath string
}

// KotoYML supports both Simple single-image/single-VM YAML mode and Full `koto: 1` manifest mode.
type KotoYML struct {
	Koto               int // 1 when koto: 1 is specified
	Version            int // legacy version: 1
	Name, Tag          string
	Include            []string
	SourceImage        string
	SourceKernel       string
	BuildContext       string
	FilterRemove       []string
	FilterKeep         []string
	Networks           []YMLNetwork
	Kernels            []YMLKernel
	Images             []YMLImage
	Profiles           []YMLRunProfile
	CustomCPUTemplates map[string]fc.CpuConfig
	Defaults           map[string]any
	DefaultRun         YMLRunProfile
	HasSimpleRunConfig bool
	Env                map[string]string
	User               string
	Command            []string
	Entrypoint         []string
	WorkingDir         string
	Environment        map[string]string
	Expose             []string
	StopSignal         string
	CPUs               int
	Memory             string
	CPUTemplate        string
	CPUConfig          string
	Restart            string
	NetworkName        string
	UsesDockerfile     bool
	Unused             []string
	// Warnings are non-fatal schema deprecations found while loading
	// (e.g. flat networking: keys instead of networking.firewall).
	Warnings []string
}

var buildKeys = []string{"name", "tag", "from", "context", "format", "rootfs_format", "size",
	"squashfs_comp", "packages", "copy", "symlinks", "run", "steps", "raw",
	"labels", "args", "build_args", "strip", "keep"}

var officialTopKeys = append([]string{"build", "networking"},
	"balloon", "drives", "boot-source", "cpu-config", "enclave", "logger",
	"machine-config", "metrics", "memory-hotplug", "mmds-config",
	"network-interfaces", "pmem", "vsock", "entropy", "device-passthrough")

func validateOfficialTop(m map[string]any) []string {
	issues := checkKeys("top-level", m, officialTopKeys...)
	buildMap := yamlx.Map(m["build"])
	if b := buildMap; len(b) > 0 {
		issues = append(issues, checkKeys("build", b,
			"name", "tag", "from", "context", "format", "rootfs_format", "size",
			"squashfs_comp", "packages", "copy", "symlinks", "run", "steps", "raw",
			"labels", "args", "build_args", "strip", "keep", "networking")...)
		issues = append(issues, checkNetworking("build.networking", yamlx.Map(b["networking"]))...)
		for i, item := range yamlx.List(b["copy"]) {
			if cm := yamlx.Map(item); len(cm) > 0 {
				issues = append(issues, checkKeys(fmt.Sprintf("build.copy[%d]", i), cm,
					"src", "from", "dst", "to", "mode", "chmod", "chown")...)
			}
		}
	}
	issues = append(issues, checkNetworking("networking", yamlx.Map(m["networking"]))...)
	return issues
}

// normalizeOfficialYML folds official top keys into the internal
// firecracker block and build recipe into one image. User config
// stays official-only; internal structs remain run/build plumbing.
func normalizeOfficialYML(m map[string]any) map[string]any {
	out := map[string]any{}
	fcBlock := map[string]any{}
	for _, k := range officialTopKeys[2:] {
		if v, ok := m[k]; ok {
			fcBlock[k] = v
		}
	}
	if len(fcBlock) > 0 {
		out["firecracker"] = fcBlock
	}
	if nw, ok := m["networking"]; ok {
		out["networking"] = nw
	}
	buildMap := yamlx.Map(m["build"])
	if b := buildMap; len(b) > 0 {
		name := yamlx.Str(b["name"])
		if name == "" {
			name = "app"
		}
		out["name"] = name
		if tag := yamlx.Str(b["tag"]); tag != "" {
			out["tag"] = tag
		}
		img := map[string]any{}
		for k, v := range b {
			if k != "name" && k != "tag" {
				img[k] = v
			}
		}
		if _, ok := img["networking"]; !ok {
			if nw, ok := m["networking"]; ok {
				img["networking"] = nw
			}
		}
		imgName := name
		if tag := yamlx.Str(b["tag"]); tag != "" && !strings.Contains(name, ":") {
			imgName = name + ":" + tag
		}
		out["images"] = map[string]any{imgName: img}
		out["image"] = name
		if tag := yamlx.Str(b["tag"]); tag != "" && !strings.Contains(name, ":") {
			out["image"] = name + ":" + tag
		}
	}
	return out
}

// LoadKotoYML reads one firecracker.yml: build + official FullVmConfiguration + networking.firewall only.
func LoadKotoYML(path string) (*KotoYML, error) {
	WarnLegacyConfigName(path)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errs.Fail(errs.ExitUsage, "cannot read %s: %v", path, err)
	}
	m, err := yamlx.Parse(data)
	if err != nil {
		return nil, err
	}
	if issues := validateOfficialTop(m); len(issues) > 0 {
		sort.Strings(issues)
		return nil, errs.Fail(errs.ExitUsage, "invalid %s: %s", path, strings.Join(issues, "; "))
	}
	m = normalizeOfficialYML(m)
	y := &KotoYML{
		Koto:               yamlx.Int(m["koto"]),
		Version:            yamlx.Int(m["version"]),
		Name:               yamlx.Str(m["name"]),
		Tag:                yamlx.Str(m["tag"]),
		Include:            yamlx.StrList(m["include"]),
		Defaults:           yamlx.Map(m["defaults"]),
		CustomCPUTemplates: map[string]fc.CpuConfig{},
		Env:                map[string]string{},
		Environment:        map[string]string{},
		UsesDockerfile:     yamlx.Str(m["dockerfile"]) != "",
	}
	for k, v := range yamlx.Map(m["env"]) {
		y.Env[k] = yamlx.Str(v)
	}
	for name, raw := range yamlx.Map(m["cpu_templates"]) {
		cfgMap := yamlx.Map(raw)
		if len(cfgMap) > 0 {
			b, err := json.Marshal(cpuConfigValue(cfgMap))
			if err == nil {
				var c fc.CpuConfig
				if json.Unmarshal(b, &c) == nil {
					y.CustomCPUTemplates[name] = c
				}
			}
		}
	}

	// Legacy single-image build sections (0.1.0 compatibility)
	src := yamlx.Map(m["source"])
	y.SourceImage = yamlx.Str(src["image"])
	y.SourceKernel = yamlx.Str(src["kernel"])
	b := yamlx.Map(src["build"])
	y.BuildContext = yamlx.Str(b["context"])
	filter := yamlx.Map(m["filter"])
	y.FilterRemove = yamlx.StrList(filter["remove"])
	y.FilterKeep = yamlx.StrList(filter["keep"])

	rt := yamlx.Map(m["runtime"])
	y.User = yamlx.Str(rt["user"])
	y.Command = parseCmdOrString(rt["command"])
	y.Entrypoint = parseCmdOrString(rt["entrypoint"])
	y.WorkingDir = yamlx.Str(rt["working_dir"])
	y.Expose = yamlx.StrList(rt["expose"])
	y.StopSignal = yamlx.Str(rt["stop_signal"])
	for k, v := range yamlx.Map(rt["environment"]) {
		y.Environment[k] = yamlx.Str(v)
	}
	vmCfg := yamlx.Map(m["vm"])
	y.CPUs = yamlx.Int(vmCfg["cpus"])
	y.Memory = yamlx.Str(vmCfg["memory"])
	y.CPUTemplate = yamlx.Str(vmCfg["cpu_template"])
	y.CPUConfig = yamlx.Str(vmCfg["cpu_config"])
	y.Restart = yamlx.Str(vmCfg["restart"])
	netCfg := yamlx.Map(m["network"])
	y.NetworkName = yamlx.Str(netCfg["name"])
	if y.NetworkName == "" {
		if s, ok := m["network"].(string); ok {
			y.NetworkName = s
		}
	}

	// networks map (internal; user file is official keys only)
	for name, raw := range yamlx.Map(m["networks"]) {
		nm := yamlx.Map(raw)
		netRec := YMLNetwork{
			Name:     name,
			Driver:   yamlx.Str(nm["driver"]),
			Bridge:   yamlx.Str(nm["bridge"]),
			Subnet:   yamlx.Str(nm["subnet"]),
			Gateway:  yamlx.Str(nm["gateway"]),
			IPv6CIDR: yamlx.Str(nm["ipv6_cidr"]),
			MTU:      yamlx.Int(nm["mtu"]),
			DNS:      yamlx.StrList(nm["dns"]),
			Labels:   strMap(yamlx.Map(nm["labels"])),
		}
		if network.LegacyNetworkingKeys(nm) {
			netRec.NetworkingErr = network.LegacyNetworkingError
		}
		if nw := yamlx.Map(nm["networking"]); len(nw) > 0 {
			parsed, perr := network.ParseNetworkingBlock(nw, network.LegacyNetworkingKeys(nm))
			if perr != nil {
				netRec.NetworkingErr = perr.Error()
			} else {
				netRec.NetworkingMode = parsed.Mode
				netRec.NetworkingDeprecated = parsed.Deprecated
				netRec.Outbound = parsed.Egress()
				netRec.OutboundAllow = parsed.AllowOut
				netRec.InboundAllow = parsed.AllowIn
			}
		}
		if bVal, ok := yamlx.BoolOk(nm["isolate_localhost"]); ok {
			netRec.IsolateLocalhost = &bVal
		}
		y.Networks = append(y.Networks, netRec)
	}
	sort.Slice(y.Networks, func(i, j int) bool { return y.Networks[i].Name < y.Networks[j].Name })

	// koto: 1 kernels map
	for name, raw := range yamlx.Map(m["kernels"]) {
		km := yamlx.Map(raw)
		y.Kernels = append(y.Kernels, YMLKernel{
			Name:    name,
			Path:    yamlx.Str(km["path"]),
			URL:     yamlx.Str(km["url"]),
			Version: yamlx.Str(km["version"]),
			Arch:    yamlx.Str(km["arch"]),
			SHA256:  yamlx.Str(km["sha256"]),
			Default: yamlx.Bool(km["default"]),
		})
	}
	sort.Slice(y.Kernels, func(i, j int) bool { return y.Kernels[i].Name < y.Kernels[j].Name })

	// koto: 1 images map (pure YAML recipes only)
	for name, raw := range yamlx.Map(m["images"]) {
		im := yamlx.Map(raw)
		img := parseYMLImageMap(name, im)
		y.Images = append(y.Images, img)
	}
	sort.Slice(y.Images, func(i, j int) bool { return y.Images[i].Name < y.Images[j].Name })

	// Simple top-level Docker-like YAML image mode (`from:`, `packages:`, `copy:`, `run:`, `format: squashfs|ext4`)
	if len(y.Images) == 0 && (yamlx.Str(m["from"]) != "" || len(yamlx.StrList(m["steps"])) > 0) {
		imgName := y.Name
		if imgName == "" {
			base := strings.ToLower(filepath.Base(filepath.Dir(path)))
			if base == "" || base == "." || base == "/" {
				base = "koto-image"
			}
			imgName = base
		}
		if y.Tag != "" && !strings.Contains(imgName, ":") {
			imgName += ":" + y.Tag
		}
		simpleImg := parseYMLImageMap(imgName, m)
		y.Images = append(y.Images, simpleImg)
	}

	// Build DefaultRun from `defaults:` + top-level VM/runtime/security keys
	y.DefaultRun = parseServiceMap("default", m, y.Defaults)
	if y.DefaultRun.CPUs == 0 && y.CPUs > 0 {
		y.DefaultRun.CPUs = y.CPUs
	}
	if y.DefaultRun.Memory == "" && y.Memory != "" {
		y.DefaultRun.Memory = y.Memory
	}
	if y.DefaultRun.CPUTemplate == "" && y.CPUTemplate != "" {
		y.DefaultRun.CPUTemplate = y.CPUTemplate
	}
	if y.DefaultRun.CPUConfig == "" && y.CPUConfig != "" {
		y.DefaultRun.CPUConfig = y.CPUConfig
	}
	if y.DefaultRun.NetworkNameOrFirst() == "" && y.NetworkName != "" {
		y.DefaultRun.Networks = []string{y.NetworkName}
	}
	if y.DefaultRun.Restart == "" && y.Restart != "" {
		y.DefaultRun.Restart = y.Restart
	}
	if y.DefaultRun.CPUs > 0 || y.DefaultRun.Memory != "" || y.DefaultRun.CPUTemplate != "" ||
		y.DefaultRun.CPUConfig != "" || len(y.DefaultRun.Networks) > 0 || y.DefaultRun.Jailer != nil ||
		y.DefaultRun.Seccomp != "" || y.DefaultRun.Egress != "" || y.DefaultRun.IsolateLocalhost != nil ||
		y.DefaultRun.Firecracker != nil || y.DefaultRun.BootArgs != "" || y.DefaultRun.Initrd != "" ||
		len(y.DefaultRun.Drives) > 0 || len(y.DefaultRun.Pmem) > 0 || len(y.DefaultRun.Passthrough) > 0 {
		y.HasSimpleRunConfig = true
	}

	// koto: 1 services map (inheriting `defaults:` if present)
	for name, raw := range yamlx.Map(m["services"]) {
		sm := yamlx.Map(raw)
		s := parseServiceMap(name, sm, y.Defaults)
		y.Profiles = append(y.Profiles, s)
	}
	sort.Slice(y.Profiles, func(i, j int) bool { return y.Profiles[i].Name < y.Profiles[j].Name })

	for _, section := range []string{"jobs", "databases", "configs", "secrets"} {
		if _, ok := m[section]; ok {
			y.Unused = append(y.Unused, section)
		}
	}
	// Strict schema: an unknown key is a typo that would otherwise be
	// silently ignored, so it is an error naming the key and section.
	// x-* extension keys are rejected anywhere. Legacy networking keys
	// are allowlisted here so they surface as the migration error from
	// ValidateKotoYML, not as "unknown key".
	deprecatedNetworking := y.DefaultRun.NetworkingDeprecated
	for _, svc := range y.Profiles {
		deprecatedNetworking = deprecatedNetworking || svc.NetworkingDeprecated
	}
	for _, img := range y.Images {
		deprecatedNetworking = deprecatedNetworking || img.NetworkingDeprecated
	}
	for _, n := range y.Networks {
		deprecatedNetworking = deprecatedNetworking || n.NetworkingDeprecated
	}
	if deprecatedNetworking {
		w := "networking: {mode, allow_out, allow_in} is deprecated; use networking: {firewall: {mode, allow_out, allow_in}} (firewall allowlist)"
		y.Warnings = append(y.Warnings, w)
		util.Logf("warn  %s: %s", path, w)
	}
	// Non-fatal but loud: SharedMemfd hands guest memory to another
	// process; passthrough hands a host PCI device to the guest.
	for _, svc := range append([]YMLRunProfile{y.DefaultRun}, y.Profiles...) {
		if svc.Firecracker != nil && svc.Firecracker.Machine != nil &&
			svc.Firecracker.Machine.MemBackendType == "SharedMemfd" {
			w := "firecracker.machine_config.mem_backend SharedMemfd: guest memory is shared with the process listening on backend_path; failing to connect fails boot"
			y.Warnings = append(y.Warnings, w)
			util.Logf("warn  %s: %s", path, w)
		}
		if len(svc.Passthrough) > 0 {
			w := "devices.passthrough: host PCI device(s) are handed to the guest (VFIO); the guest controls the device — only pass through devices you trust the guest with"
			y.Warnings = append(y.Warnings, w)
			util.Logf("warn  %s: %s", path, w)
		}
	}
	// cpu-config as a string is a path to a JSON fc.CpuConfig file
	// (top-level cpu-config: "x.json", or the legacy cpu_config:
	// string when it is not a cpu_templates: name). Resolve it now:
	// an unreadable or invalid file is a load error naming the path,
	// never a silently dropped custom template at boot.
	if err := resolveCPUConfigPaths(y, filepath.Dir(path)); err != nil {
		return nil, err
	}
	errsList := append(validateUnknownKeys(m), ValidateKotoYML(y)...)
	errsList = append(errsList, validateFileSplit(path, m)...)
	sort.Strings(errsList)
	if len(errsList) > 0 {
		return nil, errs.Fail(errs.ExitUsage, "invalid %s: %s", path, strings.Join(errsList, "; "))
	}
	return y, nil
}

// readCPUConfigFile reads one cpu-config JSON file into fc.CpuConfig,
// strict about unknown fields (a typo must not vanish). A relative
// path is tried as written (cwd) first, then relative to the yml
// file's directory — the same rule --cpu-config uses.
func readCPUConfigFile(path, ymlDir string) (*fc.CpuConfig, error) {
	candidates := []string{path}
	if !filepath.IsAbs(path) && ymlDir != "" && ymlDir != "." {
		candidates = append(candidates, filepath.Join(ymlDir, path))
	}
	var data []byte
	var err error
	for _, cand := range candidates {
		data, err = os.ReadFile(cand)
		if err == nil {
			path = cand
			break
		}
	}
	if err != nil {
		return nil, errs.Fail(errs.ExitUsage, "cpu-config: cannot read %s: %v", path, err)
	}
	var cfg fc.CpuConfig
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return nil, errs.Fail(errs.ExitUsage, "cpu-config: invalid JSON in %s: %v (want one CpuConfig object: kvm_capabilities, cpuid_modifiers, msr_modifiers, reg_modifiers, vcpu_features)", path, err)
	}
	if dec.More() {
		return nil, errs.Fail(errs.ExitUsage, "cpu-config: %s has trailing data after the CpuConfig object", path)
	}
	return &cfg, nil
}

// resolveCPUConfigPaths folds every cpu-config string path in the
// document into the profile's Firecracker.CPUConfig.
func resolveCPUConfigPaths(y *KotoYML, ymlDir string) error {
	profiles := make([]*YMLRunProfile, 0, len(y.Profiles)+1)
	profiles = append(profiles, &y.DefaultRun)
	for i := range y.Profiles {
		profiles = append(profiles, &y.Profiles[i])
	}
	for _, s := range profiles {
		var paths []string
		if s.Firecracker != nil && s.Firecracker.CPUConfigPath != "" {
			paths = append(paths, s.Firecracker.CPUConfigPath)
		}
		if s.CPUConfig != "" {
			if _, isTemplate := y.CustomCPUTemplates[s.CPUConfig]; !isTemplate {
				paths = append(paths, s.CPUConfig)
			}
		}
		for _, p := range paths {
			if s.Firecracker != nil && s.Firecracker.CPUConfig != nil &&
				s.Firecracker.CPUConfigPath == p {
				continue // already resolved (shared defaults pointer)
			}
			cfg, err := readCPUConfigFile(p, ymlDir)
			if err != nil {
				return err
			}
			if s.Firecracker == nil {
				s.Firecracker = &YMLFirecracker{}
			}
			if s.Firecracker.CPUConfig != nil {
				return errs.Fail(errs.ExitUsage, "cpu-config is set twice (inline map and %q); use one", p)
			}
			s.Firecracker.CPUConfig = cfg
		}
	}
	return nil
}

// Firewall returns the service's firewall allowlist as declared in
// firecracker.yml (networking.firewall): mode plus allow_out/allow_in. This
// is the baked baseline; a host-operator mutable live override, when
// present, layers over it at runtime and is not part of this schema.
func (s YMLRunProfile) Firewall() (mode string, allowOut, allowIn []string) {
	return s.NetworkingMode, s.EgressAllow, s.InboundAllow
}

func (s YMLRunProfile) NetworkNameOrFirst() string {
	if len(s.Networks) > 0 {
		return s.Networks[0]
	}
	return ""
}

func parseYMLImageMap(name string, im map[string]any) YMLImage {
	fmtStr := firstNonEmpty(yamlx.Str(im["rootfs_format"]), yamlx.Str(im["format"]))
	img := YMLImage{
		Name:           name,
		From:           yamlx.Str(im["from"]),
		Kernel:         yamlx.Str(im["kernel"]),
		Context:        yamlx.Str(im["context"]),
		RootfsFormat:   strings.ToLower(fmtStr),
		Size:           yamlx.Str(im["size"]),
		SquashfsComp:   strings.ToLower(yamlx.Str(im["squashfs_comp"])),
		Packages:       yamlx.StrList(im["packages"]),
		Symlinks:       strMap(yamlx.Map(im["symlinks"])),
		Run:            yamlx.StrList(im["run"]),
		Steps:          append(yamlx.StrList(im["steps"]), yamlx.StrList(im["raw"])...), // raw: = raw build steps
		Labels:         strMap(yamlx.Map(im["labels"])),
		Env:            strMap(yamlx.Map(im["env"])),
		User:           yamlx.Str(im["user"]),
		Workdir:        yamlx.Str(im["workdir"]),
		StopSignal:     firstNonEmpty(yamlx.Str(im["stop_signal"]), yamlx.Str(im["stopsignal"])),
		Exposed:        append(yamlx.StrList(im["exposed"]), yamlx.StrList(im["expose"])...),
		Args:           mergeStrMaps(strMap(yamlx.Map(im["args"])), strMap(yamlx.Map(im["build_args"]))),
		Healthcheck:    parseHealthcheck(im["healthcheck"]),
		Volumes:        absPathsOnly(yamlx.StrList(im["volumes"])), // declaration; mount strings stay run config
		Strip:          yamlx.StrList(im["strip"]),
		Keep:           yamlx.StrList(im["keep"]),
		UsesDockerfile: yamlx.Str(im["dockerfile"]) != "",
	}
	for _, cpRaw := range yamlx.List(im["copy"]) {
		if cm := yamlx.Map(cpRaw); len(cm) > 0 {
			srcP := firstNonEmpty(yamlx.Str(cm["src"]), yamlx.Str(cm["from"]))
			dstP := firstNonEmpty(yamlx.Str(cm["dst"]), yamlx.Str(cm["to"]))
			if srcP != "" && dstP != "" {
				img.Copy = append(img.Copy, YMLCopy{Src: srcP, Dst: dstP,
					Mode:  firstNonEmpty(yamlx.Str(cm["mode"]), yamlx.Str(cm["chmod"])),
					Chown: yamlx.Str(cm["chown"])})
			}
		} else if s := yamlx.Str(cpRaw); s != "" {
			if left, right, ok := strings.Cut(s, ":"); ok {
				img.Copy = append(img.Copy, YMLCopy{Src: strings.TrimSpace(left), Dst: strings.TrimSpace(right)})
			}
		}
	}
	img.Profile = yamlx.Str(im["profile"])
	if network.LegacyNetworkingKeys(im) {
		img.NetworkingErr = network.LegacyNetworkingError
	}
	if nw := yamlx.Map(im["networking"]); len(nw) > 0 {
		parsed, perr := network.ParseNetworkingBlock(nw, network.LegacyNetworkingKeys(im))
		if perr != nil {
			img.NetworkingErr = perr.Error()
		} else {
			img.HasFirewall = true
			img.NetworkingMode = parsed.Mode
			img.NetworkingDeprecated = parsed.Deprecated
			img.Egress = parsed.Egress()
			img.AllowOut = parsed.AllowOut
			img.AllowIn = parsed.AllowIn
		}
	}
	if bMap := yamlx.Map(im["build"]); len(bMap) > 0 {
		if img.Context == "" {
			img.Context = yamlx.Str(bMap["context"])
		}
		if yamlx.Str(bMap["dockerfile"]) != "" {
			img.UsesDockerfile = true
		}
	}
	return img
}

func parseServiceMap(name string, sm, defaults map[string]any) YMLRunProfile {
	s := YMLRunProfile{
		Name:        name,
		Image:       yamlx.Str(sm["image"]),
		Kernel:      firstNonEmpty(yamlx.Str(sm["kernel"]), yamlx.Str(defaults["kernel"])),
		StopTimeout: firstPositive(yamlx.Int(sm["stop_timeout"]), yamlx.Int(defaults["stop_timeout"])),
		Hostname:    firstNonEmpty(yamlx.Str(sm["hostname"]), yamlx.Str(defaults["hostname"])),
		Networks:    firstNonEmptySlice(yamlx.StrList(sm["networks"]), yamlx.StrList(defaults["networks"])),
		DNS:         firstNonEmptySlice(yamlx.StrList(sm["dns"]), yamlx.StrList(defaults["dns"])),
		IP:          yamlx.Str(sm["ip"]),
		DependsOn:   yamlx.StrList(sm["depends_on"]),
		Restart:     firstNonEmpty(yamlx.Str(sm["restart"]), yamlx.Str(defaults["restart"])),
		AutoRemove:  yamlx.Bool(sm["auto_remove"]) || yamlx.Bool(defaults["auto_remove"]),
		Protected:   yamlx.Bool(sm["protected"]) || yamlx.Bool(defaults["protected"]),
		Locked:      yamlx.Bool(sm["locked"]) || yamlx.Bool(defaults["locked"]),
		Labels:      mergeStrMaps(strMap(yamlx.Map(defaults["labels"])), strMap(yamlx.Map(sm["labels"]))),
		Annotations: mergeStrMaps(strMap(yamlx.Map(defaults["annotations"])), strMap(yamlx.Map(sm["annotations"]))),
	}
	if len(s.Networks) == 0 {
		if netSingle := firstNonEmpty(yamlx.Str(sm["network"]), yamlx.Str(defaults["network"])); netSingle != "" {
			s.Networks = []string{netSingle}
		}
	}
	switch b := sm["build"].(type) {
	case string:
		s.BuildContext = b
	case map[string]any:
		s.BuildContext = yamlx.Str(b["context"])
	}
	// Firecracker hardware blocks (service `vm:` > flat keys > `defaults:`)
	vm := yamlx.Map(sm["vm"])
	defVM := yamlx.Map(defaults["vm"])
	s.CPUs = firstSetInt(vm["cpus"], sm["cpus"], defVM["cpus"], defaults["cpus"])
	s.Memory = firstNonEmpty(yamlx.Str(vm["memory"]), yamlx.Str(sm["memory"]), yamlx.Str(defVM["memory"]), yamlx.Str(defaults["memory"]))
	s.SMT = yamlx.Bool(vm["smt"]) || yamlx.Bool(sm["smt"]) || yamlx.Bool(defVM["smt"]) || yamlx.Bool(defaults["smt"])
	s.CPUTemplate = firstNonEmpty(yamlx.Str(vm["cpu_template"]), yamlx.Str(sm["cpu_template"]), yamlx.Str(defVM["cpu_template"]), yamlx.Str(defaults["cpu_template"]))
	s.CPUConfig = firstNonEmpty(yamlx.Str(vm["cpu_config"]), yamlx.Str(sm["cpu_config"]), yamlx.Str(defVM["cpu_config"]), yamlx.Str(defaults["cpu_config"]))
	s.HugePages = firstNonEmpty(yamlx.Str(vm["huge_pages"]), yamlx.Str(sm["huge_pages"]), yamlx.Str(defVM["huge_pages"]), yamlx.Str(defaults["huge_pages"]))
	s.TrackDirtyPages = yamlx.Bool(vm["track_dirty_pages"]) || yamlx.Bool(sm["track_dirty_pages"]) || yamlx.Bool(defVM["track_dirty_pages"]) || yamlx.Bool(defaults["track_dirty_pages"])
	s.PCIeHotplugPorts = firstSetInt(vm["pcie_hotplug_ports"], sm["pcie_hotplug_ports"], defVM["pcie_hotplug_ports"], defaults["pcie_hotplug_ports"])

	// Security block (jailer + seccomp)
	secMap := yamlx.Map(sm["security"])
	if len(secMap) == 0 {
		secMap = yamlx.Map(defaults["security"])
	}
	s.Seccomp = firstNonEmpty(yamlx.Str(secMap["seccomp"]), yamlx.Str(sm["seccomp"]), yamlx.Str(defaults["seccomp"]))
	s.Jailer = parseJailer(sm, secMap, defaults)

	// Networking: one simple way only (networking: block below).
	if network.LegacyNetworkingKeys(sm) || network.LegacyNetworkingKeys(defaults) {
		s.NetworkingErr = network.LegacyNetworkingError
	}
	nw := yamlx.Map(sm["networking"])
	if len(nw) == 0 {
		nw = yamlx.Map(defaults["networking"])
	}
	if len(nw) > 0 {
		legacy := network.LegacyNetworkingKeys(sm) || network.LegacyNetworkingKeys(defaults)
		parsed, perr := network.ParseNetworkingBlock(nw, legacy)
		if perr != nil {
			s.NetworkingErr = perr.Error()
		} else {
			s.NetworkingMode = parsed.Mode
			s.NetworkingDeprecated = parsed.Deprecated
			s.Egress = parsed.Egress()
			s.EgressAllow = parsed.AllowOut
			s.InboundAllow = parsed.AllowIn
		}
	}
	s.Profile = firstNonEmpty(yamlx.Str(sm["profile"]), yamlx.Str(defaults["profile"]))
	s.Replicas = yamlx.Int(sm["replicas"])
	s.TTL = firstNonEmpty(yamlx.Str(sm["ttl"]), yamlx.Str(sm["timeout"]), yamlx.Str(defaults["ttl"]), yamlx.Str(defaults["timeout"]))
	if s.Profile == "ai-agent" {
		// AI-agent preset: deny-default networking, jailer+seccomp,
		// capped size, TTL. Explicit fields in the file still win;
		// published ports are rejected in validation.
		if s.Egress == "" {
			if len(s.EgressAllow) > 0 {
				s.Egress = "restricted"
			} else {
				s.Egress = "none"
			}
		}
		if s.Seccomp == "" {
			s.Seccomp = "advanced"
		}
		if s.CPUs == 0 {
			s.CPUs = 2
		}
		if s.Memory == "" {
			s.Memory = "512M"
		}
		if s.TTL == "" {
			s.TTL = "30m"
		}
		if s.IsolateLocalhost == nil {
			t := true
			s.IsolateLocalhost = &t
		}
	}
	if bVal, ok := yamlx.BoolOk(sm["isolate_localhost"]); ok {
		s.IsolateLocalhost = &bVal
	} else if bVal, ok := yamlx.BoolOk(defaults["isolate_localhost"]); ok {
		s.IsolateLocalhost = &bVal
	}

	// Firecracker config: legacy shortcut blocks and the canonical
	// firecracker: block fold into one YMLFirecracker. Precedence,
	// low to high: defaults legacy < defaults firecracker: <
	// service legacy < service firecracker: (canonical wins).
	fcCfg := &YMLFirecracker{}
	overlayFirecracker(fcCfg, legacyFirecracker(defaults))
	overlayFirecracker(fcCfg, parseFirecrackerBlock(yamlx.Map(defaults["firecracker"])))
	overlayFirecracker(fcCfg, legacyFirecracker(sm))
	overlayFirecracker(fcCfg, parseFirecrackerBlock(yamlx.Map(sm["firecracker"])))
	// The eth0 entry of network-interfaces[] is the primary
	// interface: fold it into NetworkInterface (the singular
	// network_interface block wins field-by-field) so eth0 has one
	// source. Extra entries stay in NetworkInterfaces and are
	// applied as extra interfaces at hydration.
	for _, ni := range fcCfg.NetworkInterfaces {
		if ni.IfaceID != "" && ni.IfaceID != "eth0" {
			continue
		}
		if fcCfg.NetworkInterface == nil {
			eth0 := ni
			fcCfg.NetworkInterface = &eth0
		} else {
			n := fcCfg.NetworkInterface
			if n.HostDevName == "" {
				n.HostDevName = ni.HostDevName
			}
			if n.GuestMAC == "" {
				n.GuestMAC = ni.GuestMAC
			}
			if n.MTU == 0 {
				n.MTU = ni.MTU
			}
			if n.DmbSizeMiB == 0 {
				n.DmbSizeMiB = ni.DmbSizeMiB
			}
			if n.RxRateLimit == nil {
				n.RxRateLimit = ni.RxRateLimit
			}
			if n.TxRateLimit == nil {
				n.TxRateLimit = ni.TxRateLimit
			}
		}
		break
	}
	if !firecrackerEmpty(fcCfg) {
		s.Firecracker = fcCfg
	}
	// Legacy scalar fields stay populated for existing consumers,
	// derived from the folded config so both spellings agree.
	if fcCfg.Boot != nil {
		s.BootArgs = fcCfg.Boot.BootArgs
		s.Initrd = fcCfg.Boot.InitrdPath
		if fcCfg.Boot.KernelImagePath != "" {
			s.Kernel = fcCfg.Boot.KernelImagePath
		}
	}
	if boot := yamlx.Map(sm["boot"]); len(boot) > 0 {
		s.InitPath = yamlx.Str(boot["init"])
	} else if boot := yamlx.Map(defaults["boot"]); len(boot) > 0 {
		s.InitPath = yamlx.Str(boot["init"])
	}
	if fcCfg.Balloon != nil && fcCfg.Balloon.AmountMiB != nil {
		s.BalloonTarget = fmt.Sprintf("%dM", *fcCfg.Balloon.AmountMiB)
	}
	if fcCfg.MemoryHotplug != nil && fcCfg.MemoryHotplug.TotalSizeMiB != 0 &&
		(fcCfg.MemoryHotplug.Enabled == nil || *fcCfg.MemoryHotplug.Enabled) {
		s.MemHotplugTotal = fmt.Sprintf("%dM", fcCfg.MemoryHotplug.TotalSizeMiB)
	}
	if fcCfg.Entropy != nil && fcCfg.Entropy.Enabled != nil {
		s.EntropyEnabled = *fcCfg.Entropy.Enabled
	}
	if fcCfg.Enclave != nil && fcCfg.Enclave.Enabled != nil {
		s.EnclaveEnabled = *fcCfg.Enclave.Enabled
	}
	if fcCfg.MMDS != nil {
		s.MMDSVersion = fcCfg.MMDS.Version
		// Host-side GET of MMDS data is off by default: the host
		// already knows what it seeded, and an open host GET
		// endpoint is one more surface. Explicit false opts in.
		s.MMDSDisableHost = true
		if fcCfg.MMDS.DisableHostGet != nil {
			s.MMDSDisableHost = *fcCfg.MMDS.DisableHostGet
		}
	}
	// machine_config / seccomp / jailer fold back into the flat
	// service fields the run/apply flag hydration already consumes;
	// the canonical block wins over vm:/flat shortcuts.
	if fcCfg.Machine != nil {
		mc := fcCfg.Machine
		if mc.VcpuCount != 0 {
			s.CPUs = mc.VcpuCount
		}
		if mc.MemSizeMiB != 0 {
			s.Memory = fmt.Sprintf("%dM", mc.MemSizeMiB)
		}
		if mc.SMT != nil {
			s.SMT = *mc.SMT
		}
		if mc.CPUTemplate != "" {
			s.CPUTemplate = mc.CPUTemplate
		}
		if mc.HugePages != "" {
			s.HugePages = mc.HugePages
		}
		if mc.TrackDirtyPages != nil {
			s.TrackDirtyPages = *mc.TrackDirtyPages
		}
		if mc.PCIeHotplugPorts != nil {
			s.PCIeHotplugPorts = *mc.PCIeHotplugPorts
		}
	}
	if fcCfg.Seccomp != nil {
		if fcCfg.Seccomp.Mode != "" {
			s.Seccomp = fcCfg.Seccomp.Mode
		}
		if fcCfg.Seccomp.FilterPath != "" {
			s.SeccompFilter = fcCfg.Seccomp.FilterPath
		}
	}
	if fcCfg.Jailer != nil {
		// Presence of firecracker.jailer means the jailer is on
		// unless enabled: false says otherwise; its fields merge
		// over any legacy jailer:/security: block.
		if s.Jailer == nil {
			s.Jailer = fcCfg.Jailer
		} else {
			merged := *s.Jailer
			overlayJailer(&merged, fcCfg.Jailer)
			s.Jailer = &merged
		}
	}
	s.Drives = append(s.Drives, parseDriveList(yamlx.List(sm["drives"]))...)
	s.Pmem = append(s.Pmem, parsePmemList(yamlx.List(sm["pmem"]))...)
	if devs := yamlx.Map(sm["devices"]); len(devs) > 0 {
		s.Pmem = append(s.Pmem, parsePmemList(yamlx.List(devs["pmem"]))...)
		s.Passthrough = append(s.Passthrough, parsePassthroughList(yamlx.List(devs["passthrough"]))...)
	}
	// firecracker.drives/pmem/device-passthrough fold into the same
	// service lists the boot path consumes (appended, never dropped;
	// duplicate ids fail at boot naming the device).
	if fcCfg != nil {
		s.Drives = append(s.Drives, fcCfg.Drives...)
		s.Pmem = append(s.Pmem, fcCfg.Pmem...)
		s.Passthrough = append(s.Passthrough, fcCfg.Passthrough...)
	}
	return s
}

// parseDriveList reads drives[] entries (service drives: and
// firecracker.drives: share the swagger Drive shape + koto aliases).
func parseDriveList(items []any) []YMLDrive {
	var out []YMLDrive
	for _, item := range items {
		dm := yamlx.Map(item)
		d := YMLDrive{
			ID:          firstNonEmpty(yamlx.Str(dm["drive_id"]), yamlx.Str(dm["id"])),
			Volume:      yamlx.Str(dm["volume"]),
			Path:        firstNonEmpty(yamlx.Str(dm["path"]), yamlx.Str(dm["path_on_host"])),
			Mount:       yamlx.Str(dm["mount"]),
			IOEngine:    yamlx.Str(dm["io_engine"]),
			CacheType:   yamlx.Str(dm["cache_type"]),
			ImageFormat: yamlx.Str(dm["image_format"]),
			PartUUID:    yamlx.Str(dm["partuuid"]),
			Socket:      yamlx.Str(dm["socket"]),
			ReadOnly:    yamlx.Bool(dm["is_read_only"]) || yamlx.Bool(dm["read_only"]),
			Discard:     yamlx.Bool(dm["discard"]),
			IsRoot:      yamlx.Bool(dm["is_root_device"]),
			NumQueues:   yamlx.Int(dm["num_queues"]),
			BlkSize:     yamlx.Int(dm["blk_size"]),
			DmbSizeMiB:  yamlx.Int(dm["dmb_size_mib"]),
			RateLimiter: parseRateLimiter(yamlx.Map(dm["rate_limiter"])),
		}
		if topo := yamlx.Map(dm["topology"]); len(topo) > 0 {
			d.Topology = &fc.DriveTopology{
				PhysicalBlockExp: yamlx.Int(topo["physical_block_exp"]),
				AlignmentOffset:  yamlx.Int(topo["alignment_offset"]),
				MinIOSize:        yamlx.Int(topo["min_io_size"]),
				OptIOSize:        yamlx.Int(topo["opt_io_size"]),
			}
		}
		out = append(out, d)
	}
	return out
}

// parsePmemList reads pmem[] entries (service pmem:/devices.pmem:
// and firecracker.pmem: share the swagger Pmem shape).
func parsePmemList(items []any) []YMLPmem {
	var out []YMLPmem
	for _, item := range items {
		pm := yamlx.Map(item)
		out = append(out, YMLPmem{
			ID:          yamlx.Str(pm["id"]),
			Path:        firstNonEmpty(yamlx.Str(pm["path"]), yamlx.Str(pm["path_on_host"])),
			Volume:      yamlx.Str(pm["volume"]),
			ReadOnly:    yamlx.Bool(pm["read_only"]),
			RootDev:     yamlx.Bool(pm["root_device"]),
			RateLimiter: parseRateLimiter(yamlx.Map(pm["rate_limiter"])),
		})
	}
	return out
}

// parsePassthroughList reads device-passthrough[] entries (service
// devices.passthrough: and firecracker.device-passthrough: share
// the swagger DevicePassthrough shape + koto aliases).
func parsePassthroughList(items []any) []YMLPassthrough {
	var out []YMLPassthrough
	for _, item := range items {
		pt := yamlx.Map(item)
		out = append(out, YMLPassthrough{
			ID:         yamlx.Str(pt["id"]),
			Type:       yamlx.Str(pt["type"]),
			HostDevice: yamlx.Str(pt["host_device"]),
			PCIAddress: firstNonEmpty(yamlx.Str(pt["sbdf"]), yamlx.Str(pt["pci_address"])),
			IOMMUGroup: yamlx.Str(pt["iommu_group"]),
			MSIVectors: yamlx.Int(pt["msi_vectors"]),
			BarSizeMiB: yamlx.Int(pt["bar_size_mib"]),
		})
	}
	return out
}

// parseNetIfaceMap reads one swagger NetworkInterface map.
func parseNetIfaceMap(ni map[string]any) YMLFCNetIface {
	return YMLFCNetIface{
		IfaceID:     yamlx.Str(ni["iface_id"]),
		HostDevName: yamlx.Str(ni["host_dev_name"]),
		GuestMAC:    yamlx.Str(ni["guest_mac"]),
		MTU:         yamlx.Int(ni["mtu"]),
		DmbSizeMiB:  yamlx.Int(ni["dmb_size_mib"]),
		RxRateLimit: parseRateLimiter(yamlx.Map(ni["rx_rate_limiter"])),
		TxRateLimit: parseRateLimiter(yamlx.Map(ni["tx_rate_limiter"])),
	}
}

// firecrackerHyphenKeys maps canonical FullVmConfiguration hyphen
// keys to the internal underscore names the parser reads. The
// underscore spellings remain accepted aliases; spelling one block
// both ways in one firecracker: is an error (checkFirecracker).
var firecrackerHyphenKeys = map[string]string{
	"machine-config":     "machine_config",
	"boot-source":        "boot_source",
	"cpu-config":         "cpu_config",
	"memory-hotplug":     "memory_hotplug",
	"mmds-config":        "mmds",
	"network-interfaces": "network_interfaces",
	"device-passthrough": "device_passthrough",
}

// normalizeFirecrackerBlock returns a copy of one firecracker: map
// with hyphen keys renamed to the internal underscore names. When
// both spellings are present the hyphen (canonical) one wins here;
// checkFirecracker reports the clash as an error.
func normalizeFirecrackerBlock(fm map[string]any) map[string]any {
	out := make(map[string]any, len(fm))
	for k, v := range fm {
		out[k] = v
	}
	for hyphen, under := range firecrackerHyphenKeys {
		if v, ok := fm[hyphen]; ok {
			out[under] = v
			delete(out, hyphen)
		}
	}
	return out
}

func mergeStrMaps(base, over map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}

func boolPtr(v any) *bool {
	if b, ok := yamlx.BoolOk(v); ok {
		return &b
	}
	return nil
}

func intPtr(v any) *int {
	if n, ok := yamlx.IntOk(v); ok {
		return &n
	}
	return nil
}

// parseMiBValue reads a MiB amount written as a plain number (MiB) or
// a size string ("128M", "1G"). Returns 0 when unset/unparseable;
// validation of the folded value happens in ValidateKotoYML.
func parseMiBValue(v any) int {
	s := strings.TrimSpace(yamlx.Str(v))
	if s == "" {
		return 0
	}
	if n, ok := yamlx.IntOk(s); ok {
		return n
	}
	if b, err := util.ParseSize(s); err == nil {
		return int(b >> 20)
	}
	return 0
}

func parseTokenBucket(m map[string]any) *fc.TokenBucket {
	if len(m) == 0 {
		return nil
	}
	size := func(v any) int64 {
		s := strings.TrimSpace(yamlx.Str(v))
		if s == "" {
			return 0
		}
		if b, err := util.ParseSize(s); err == nil {
			return b
		}
		return 0
	}
	return &fc.TokenBucket{
		Size:         size(m["size"]),
		OneTimeBurst: size(m["one_time_burst"]),
		RefillTime:   int64(yamlx.Int(m["refill_time"])),
	}
}

// parseRateLimiter reads {bandwidth: {size, refill_time, one_time_burst},
// ops: {...}} — the Firecracker RateLimiter shape used everywhere.
func parseRateLimiter(m map[string]any) *fc.RateLimiter {
	if len(m) == 0 {
		return nil
	}
	rl := &fc.RateLimiter{
		Bandwidth: parseTokenBucket(yamlx.Map(m["bandwidth"])),
		Ops:       parseTokenBucket(yamlx.Map(m["ops"])),
	}
	if rl.Bandwidth == nil && rl.Ops == nil {
		return nil
	}
	return rl
}

// coerceDataValue turns YAML scalars (all strings) in free-form data
// (mmds.data, enclave.config) back into JSON types for seeding.
func coerceDataValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, val := range t {
			out[k] = coerceDataValue(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = coerceDataValue(val)
		}
		return out
	case string:
		if b, ok := yamlx.BoolOk(t); ok {
			return b
		}
		if n, ok := yamlx.IntOk(t); ok {
			return n
		}
		return t
	default:
		return v
	}
}

func coerceDataMap(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out, _ := coerceDataValue(m).(map[string]any)
	return out
}

// parseJailerMap reads the map form shared by jailer: and
// firecracker.jailer (legacy aliases chroot_dir/pid_ns/cgroup_cpu/
// cgroup_mem plus canonical chroot_base_dir/new_pid_ns/...).
func parseJailerMap(jm map[string]any) *YMLJailer {
	j := &YMLJailer{
		Enabled:       true,
		ID:            yamlx.Str(jm["id"]),
		ExecFile:      yamlx.Str(jm["exec_file"]),
		UID:           yamlx.Int(jm["uid"]),
		UIDAuto:       strings.EqualFold(yamlx.Str(jm["uid"]), "auto"),
		GID:           yamlx.Int(jm["gid"]),
		ExtraArgs:     yamlx.StrList(jm["extra_args"]),
		ChrootDir:     firstNonEmpty(yamlx.Str(jm["chroot_base_dir"]), yamlx.Str(jm["chroot_dir"])),
		NetNS:         yamlx.Str(jm["netns"]),
		PIDNS:         yamlx.Bool(jm["pid_ns"]),
		NewPidNS:      boolPtr(jm["new_pid_ns"]),
		Daemonize:     boolPtr(jm["daemonize"]),
		CgroupVersion: yamlx.Str(jm["cgroup_version"]),
		ParentCgroup:  yamlx.Str(jm["parent_cgroup"]),
		CgroupCPU:     yamlx.Str(jm["cgroup_cpu"]),
		CgroupMem:     yamlx.Str(jm["cgroup_mem"]),
	}
	if b, ok := yamlx.BoolOk(jm["enabled"]); ok {
		j.Enabled = b
	}
	_, j.UIDSet = jm["uid"]
	_, j.GIDSet = jm["gid"]
	if lim := yamlx.Map(jm["resource_limits"]); len(lim) > 0 {
		j.NoFile = yamlx.Int(lim["nofile"])
		if j.NoFile == 0 {
			j.NoFile = yamlx.Int(lim["no_file"])
		}
		if s := strings.TrimSpace(yamlx.Str(lim["fsize"])); s != "" {
			if b, err := util.ParseSize(s); err == nil {
				j.FSizeBytes = b
			}
		}
	}
	if cg := yamlx.Map(jm["cgroups"]); len(cg) > 0 {
		j.Cgroups = strMap(cg)
	}
	// cgroups: ["memory.max=536870912", ...] list form (jailer
	// --cgroup file=value pairs verbatim).
	for _, item := range yamlx.List(jm["cgroups"]) {
		if file, value, ok := strings.Cut(yamlx.Str(item), "="); ok && file != "" {
			if j.Cgroups == nil {
				j.Cgroups = map[string]string{}
			}
			j.Cgroups[file] = value
		}
	}
	return j
}

// overlayJailer copies non-zero fields of src over dst.
func overlayJailer(dst, src *YMLJailer) {
	if src == nil {
		return
	}
	dst.Enabled = src.Enabled
	if src.ID != "" {
		dst.ID = src.ID
	}
	if src.ExecFile != "" {
		dst.ExecFile = src.ExecFile
	}
	if src.UIDAuto {
		dst.UIDAuto = true
		dst.UID = 0
	}
	if src.UIDSet {
		dst.UIDSet = true
	}
	if src.GIDSet {
		dst.GIDSet = true
	}
	if len(src.ExtraArgs) > 0 {
		dst.ExtraArgs = src.ExtraArgs
	}
	if src.UID > 0 {
		dst.UID = src.UID
	}
	if src.GID > 0 {
		dst.GID = src.GID
	}
	if src.ChrootDir != "" {
		dst.ChrootDir = src.ChrootDir
	}
	if src.NetNS != "" {
		dst.NetNS = src.NetNS
	}
	if src.PIDNS {
		dst.PIDNS = true
	}
	if src.NewPidNS != nil {
		dst.NewPidNS = src.NewPidNS
	}
	if src.Daemonize != nil {
		dst.Daemonize = src.Daemonize
	}
	if src.CgroupVersion != "" {
		dst.CgroupVersion = src.CgroupVersion
	}
	if src.ParentCgroup != "" {
		dst.ParentCgroup = src.ParentCgroup
	}
	if src.NoFile > 0 {
		dst.NoFile = src.NoFile
	}
	if src.FSizeBytes > 0 {
		dst.FSizeBytes = src.FSizeBytes
	}
	if len(src.Cgroups) > 0 {
		if dst.Cgroups == nil {
			dst.Cgroups = map[string]string{}
		}
		for k, v := range src.Cgroups {
			dst.Cgroups[k] = v
		}
	}
	if src.CgroupCPU != "" {
		dst.CgroupCPU = src.CgroupCPU
	}
	if src.CgroupMem != "" {
		dst.CgroupMem = src.CgroupMem
	}
}

// legacyFirecracker folds the shortcut blocks of one map (service or
// defaults) into a YMLFirecracker: boot:, balloon:, memory_hotplug:,
// entropy:, enclave:, metadata.mmds:.
func legacyFirecracker(sm map[string]any) *YMLFirecracker {
	out := &YMLFirecracker{}
	if boot := yamlx.Map(sm["boot"]); len(boot) > 0 {
		out.Boot = &YMLFCBoot{
			KernelImagePath: yamlx.Str(boot["kernel"]),
			BootArgs:        yamlx.Str(boot["args"]),
			InitrdPath:      yamlx.Str(boot["initrd"]),
		}
	}
	if bal := yamlx.Map(sm["balloon"]); len(bal) > 0 {
		out.Balloon = parseBalloonMap(bal)
	}
	if hp := yamlx.Map(sm["memory_hotplug"]); len(hp) > 0 {
		out.MemoryHotplug = &YMLFCHotplug{
			Enabled:          boolPtr(hp["enabled"]),
			TotalSizeMiB:     parseMiBValue(hp["total_size_mib"]),
			SlotSizeMiB:      parseMiBValue(hp["slot_size_mib"]),
			BlockSizeMiB:     parseMiBValue(hp["block_size_mib"]),
			RequestedSizeMiB: parseMiBValue(hp["requested_size_mib"]),
		}
	}
	if ent := yamlx.Map(sm["entropy"]); len(ent) > 0 {
		out.Entropy = &YMLFCEntropy{
			Enabled:     boolPtr(ent["enabled"]),
			RateLimiter: parseRateLimiter(yamlx.Map(ent["rate_limiter"])),
		}
	}
	if enc := yamlx.Map(sm["enclave"]); len(enc) > 0 {
		out.Enclave = parseEnclaveMap(enc)
	}
	if md := yamlx.Map(sm["metadata"]); len(md) > 0 {
		if mmds := yamlx.Map(md["mmds"]); len(mmds) > 0 {
			out.MMDS = parseMMDSMap(mmds)
		}
	}
	return out
}

// parseEnclaveMap reads enclave: in both spellings: the koto toggle
// {enabled, config: {...}} and the swagger EnclaveConfig fields
// directly {cpu_ids, debug_mode, direct_mode, cpu_overcommit,
// cpu_accounting, hotplug_mode, numa_nodes}. Swagger fields present
// imply enabled unless enabled: false says otherwise.
func parseEnclaveMap(enc map[string]any) *YMLFCEnclave {
	out := &YMLFCEnclave{
		Enabled: boolPtr(enc["enabled"]),
		Config:  coerceDataMap(yamlx.Map(enc["config"])),
	}
	swagger := map[string]any{}
	for _, k := range []string{"cpu_ids", "debug_mode", "direct_mode",
		"cpu_overcommit", "cpu_accounting", "hotplug_mode", "numa_nodes"} {
		if v, ok := enc[k]; ok {
			swagger[k] = coerceDataValue(v)
		}
	}
	if len(swagger) > 0 {
		if out.Config == nil {
			out.Config = map[string]any{}
		}
		for k, v := range swagger {
			out.Config[k] = v
		}
	}
	// A config (either spelling) implies enabled unless enabled:
	// false says otherwise — otherwise enclave: {config: {...}}
	// would parse and then silently never enable at hydration.
	if len(out.Config) > 0 && out.Enabled == nil {
		t := true
		out.Enabled = &t
	}
	return out
}

func parseBalloonMap(bal map[string]any) *YMLFCBalloon {
	b := &YMLFCBalloon{
		DeflateOnOOM:          boolPtr(bal["deflate_on_oom"]),
		StatsPollingIntervalS: intPtr(bal["stats_polling_interval_s"]),
		FreePageReporting:     boolPtr(bal["free_page_reporting"]),
		FreePageHinting:       boolPtr(bal["free_page_hinting"]),
	}
	if _, ok := bal["amount_mib"]; ok {
		n := parseMiBValue(bal["amount_mib"])
		b.AmountMiB = &n
	}
	return b
}

func parseMMDSMap(mmds map[string]any) *YMLFCMMDS {
	return &YMLFCMMDS{
		Version:           yamlx.Str(mmds["version"]),
		IPv4Address:       yamlx.Str(mmds["ipv4_address"]),
		NetworkInterfaces: yamlx.StrList(mmds["network_interfaces"]),
		ImdsCompat:        boolPtr(mmds["imds_compat"]),
		DisableHostGet:    boolPtr(mmds["disable_host_get"]),
		Data:              coerceDataMap(yamlx.Map(mmds["data"])),
	}
}

// cpuConfigValue prepares an inline cpu_config map for JSON
// round-trip into fc.CpuConfig: YAML scalars are strings, but
// flags/index are ints in the swagger; everything else stays a
// string (kvm_capabilities, leaf, bitmap, ...).
func cpuConfigValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, val := range t {
			if k == "flags" || k == "index" {
				if n, ok := yamlx.IntOk(yamlx.Str(val)); ok {
					out[k] = n
					continue
				}
			}
			out[k] = cpuConfigValue(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = cpuConfigValue(val)
		}
		return out
	default:
		return v
	}
}

// normalizeLogLevel canonicalizes a logger level case-insensitively
// to the swagger spelling (Error|Warning|Info|Debug|Trace|Off, the
// swagger description says the level is case-insensitive). An
// unrecognized level is returned as-is for validation to reject.
func normalizeLogLevel(level string) string {
	if level == "" {
		return ""
	}
	if canonical, err := fc.NormalizeLogLevel(level); err == nil {
		return canonical
	}
	return level
}

// parseFirecrackerBlock parses one firecracker: map. Unknown keys are
// rejected by validateUnknownKeys; this only reads known keys.
// Canonical FullVmConfiguration hyphen keys are normalized first.
func parseFirecrackerBlock(fm map[string]any) *YMLFirecracker {
	if len(fm) == 0 {
		return nil
	}
	fm = normalizeFirecrackerBlock(fm)
	out := &YMLFirecracker{}
	if mc := yamlx.Map(fm["machine_config"]); len(mc) > 0 {
		m := &YMLFCMachine{
			VcpuCount:        yamlx.Int(mc["vcpu_count"]),
			MemSizeMiB:       parseMiBValue(mc["mem_size_mib"]),
			SMT:              boolPtr(mc["smt"]),
			CPUTemplate:      yamlx.Str(mc["cpu_template"]),
			HugePages:        yamlx.Str(mc["huge_pages"]),
			TrackDirtyPages:  boolPtr(mc["track_dirty_pages"]),
			PCIeHotplugPorts: intPtr(mc["pcie_hotplug_ports"]),
		}
		if mb := yamlx.Map(mc["mem_backend"]); len(mb) > 0 {
			m.MemBackendType = yamlx.Str(mb["backend_type"])
			m.MemBackendPath = yamlx.Str(mb["backend_path"])
		}
		out.Machine = m
	}
	if bs := yamlx.Map(fm["boot_source"]); len(bs) > 0 {
		out.Boot = &YMLFCBoot{
			KernelImagePath: yamlx.Str(bs["kernel_image_path"]),
			BootArgs:        yamlx.Str(bs["boot_args"]),
			InitrdPath:      yamlx.Str(bs["initrd_path"]),
		}
	}
	if path := yamlx.Str(fm["cpu_config"]); path != "" {
		// cpu-config: "path/to/cpu-config.json" — a JSON file holding
		// one fc.CpuConfig, resolved relative to the yml file by
		// LoadKotoYML (unreadable/invalid is a load error, never a
		// silently dropped custom template).
		out.CPUConfigPath = path
	} else if cc := yamlx.Map(fm["cpu_config"]); len(cc) > 0 {
		// Inline CpuConfig via JSON round-trip (same as cpu_templates:).
		if b, err := json.Marshal(cpuConfigValue(cc)); err == nil {
			var c fc.CpuConfig
			if json.Unmarshal(b, &c) == nil {
				out.CPUConfig = &c
			}
		}
	}
	if bal := yamlx.Map(fm["balloon"]); len(bal) > 0 {
		out.Balloon = parseBalloonMap(bal)
	}
	if hp := yamlx.Map(fm["memory_hotplug"]); len(hp) > 0 {
		out.MemoryHotplug = &YMLFCHotplug{
			TotalSizeMiB:     parseMiBValue(hp["total_size_mib"]),
			SlotSizeMiB:      parseMiBValue(hp["slot_size_mib"]),
			BlockSizeMiB:     parseMiBValue(hp["block_size_mib"]),
			RequestedSizeMiB: parseMiBValue(hp["requested_size_mib"]),
		}
	}
	if ent := yamlx.Map(fm["entropy"]); len(ent) > 0 {
		out.Entropy = &YMLFCEntropy{
			Enabled:     boolPtr(ent["enabled"]),
			RateLimiter: parseRateLimiter(yamlx.Map(ent["rate_limiter"])),
		}
	}
	if ser := yamlx.Map(fm["serial"]); len(ser) > 0 {
		out.Serial = &YMLFCSerial{OutPath: yamlx.Str(ser["serial_out_path"])}
		// Swagger SerialDevice.rate_limiter is a single TokenBucket
		// {size, refill_time, one_time_burst}; the {bandwidth: {...}}
		// RateLimiter spelling is also accepted.
		rl := yamlx.Map(ser["rate_limiter"])
		if _, ok := rl["size"]; ok {
			if bucket := parseTokenBucket(rl); bucket != nil {
				out.Serial.RateLimiter = &fc.RateLimiter{Bandwidth: bucket}
			}
		} else {
			out.Serial.RateLimiter = parseRateLimiter(rl)
		}
	}
	if lg := yamlx.Map(fm["logger"]); len(lg) > 0 {
		out.Logger = &YMLFCLogger{
			LogPath:       yamlx.Str(lg["log_path"]),
			Level:         normalizeLogLevel(yamlx.Str(lg["level"])),
			ShowLevel:     boolPtr(lg["show_level"]),
			ShowLogOrigin: boolPtr(lg["show_log_origin"]),
			Module:        yamlx.Str(lg["module"]),
		}
	}
	if mt := yamlx.Map(fm["metrics"]); len(mt) > 0 {
		out.Metrics = &YMLFCMetrics{
			MetricsPath: yamlx.Str(mt["metrics_path"]),
			EmitID:      boolPtr(mt["emit_id"]),
			Properties:  strMap(yamlx.Map(mt["properties"])),
		}
		if len(out.Metrics.Properties) == 0 {
			out.Metrics.Properties = nil
		}
	}
	if md := yamlx.Map(fm["mmds"]); len(md) > 0 {
		out.MMDS = parseMMDSMap(md)
	}
	if vs := yamlx.Map(fm["vsock"]); len(vs) > 0 {
		out.Vsock = &YMLFCVsock{
			GuestCID:   yamlx.Int(vs["guest_cid"]),
			UDSPath:    yamlx.Str(vs["uds_path"]),
			VsockID:    yamlx.Str(vs["vsock_id"]),
			DmbSizeMiB: yamlx.Int(vs["dmb_size_mib"]),
			Disabled:   boolPtr(vs["disabled"]),
		}
	}
	if enc := yamlx.Map(fm["enclave"]); len(enc) > 0 {
		out.Enclave = parseEnclaveMap(enc)
	}
	if ni := yamlx.Map(fm["network_interface"]); len(ni) > 0 {
		parsed := parseNetIfaceMap(ni)
		out.NetworkInterface = &parsed
	}
	for _, item := range yamlx.List(fm["network_interfaces"]) {
		out.NetworkInterfaces = append(out.NetworkInterfaces, parseNetIfaceMap(yamlx.Map(item)))
	}
	out.Drives = parseDriveList(yamlx.List(fm["drives"]))
	out.Pmem = parsePmemList(yamlx.List(fm["pmem"]))
	out.Passthrough = parsePassthroughList(yamlx.List(fm["device_passthrough"]))
	if rd := yamlx.Map(fm["root_drive"]); len(rd) > 0 {
		out.RootDrive = &YMLFCRootDrive{RateLimiter: parseRateLimiter(yamlx.Map(rd["rate_limiter"]))}
	}
	if bVal, ok := yamlx.BoolOk(fm["jailer"]); ok {
		out.Jailer = &YMLJailer{Enabled: bVal}
	} else if jm := yamlx.Map(fm["jailer"]); len(jm) > 0 {
		out.Jailer = parseJailerMap(jm)
	}
	// Process flags live flat in firecracker: (argv names, snake_case).
	if hasAnyKey(fm, processKeys...) {
		size := func(v any) int64 {
			if b, err := util.ParseSize(strings.TrimSpace(yamlx.Str(v))); err == nil {
				return b
			}
			return 0
		}
		out.Process = &YMLFCProcess{
			APISock:               yamlx.Str(fm["api_sock"]),
			ConfigFile:            yamlx.Str(fm["config_file"]),
			SeccompFilter:         yamlx.Str(fm["seccomp_filter"]),
			EnablePCI:             boolPtr(fm["enable_pci"]),
			LogPath:               yamlx.Str(fm["log_path"]),
			MetricsPath:           yamlx.Str(fm["metrics_path"]),
			Level:                 normalizeLogLevel(yamlx.Str(fm["level"])),
			ShowLevel:             boolPtr(fm["show_level"]),
			ShowLogOrigin:         boolPtr(fm["show_log_origin"]),
			BootTimer:             boolPtr(fm["boot_timer"]),
			HTTPAPIMaxPayloadSize: size(fm["http_api_max_payload_size"]),
			MMDSSizeLimit:         size(fm["mmds_size_limit"]),
			NoAPI:                 boolPtr(fm["no_api"]),
			Metadata:              yamlx.Str(fm["metadata"]),
		}
	}
	if sc := yamlx.Map(fm["seccomp"]); len(sc) > 0 {
		out.Seccomp = &YMLFCSeccomp{
			Mode:       yamlx.Str(sc["mode"]),
			FilterPath: yamlx.Str(sc["filter_path"]),
		}
	}
	return out
}

func firecrackerEmpty(f *YMLFirecracker) bool {
	return f == nil || (f.Machine == nil && f.Boot == nil && f.CPUConfig == nil && f.CPUConfigPath == "" &&
		f.Balloon == nil && f.MemoryHotplug == nil && f.Entropy == nil &&
		f.Serial == nil && f.Logger == nil && f.Metrics == nil && f.MMDS == nil &&
		f.Vsock == nil && f.Enclave == nil && f.NetworkInterface == nil &&
		len(f.NetworkInterfaces) == 0 && len(f.Drives) == 0 &&
		len(f.Pmem) == 0 && len(f.Passthrough) == 0 &&
		f.RootDrive == nil && f.Jailer == nil && f.Seccomp == nil && f.Process == nil)
}

// overlayFirecracker copies set fields of src over dst (src wins).
func overlayFirecracker(dst, src *YMLFirecracker) {
	if src == nil {
		return
	}
	if src.Machine != nil {
		if dst.Machine == nil {
			dst.Machine = &YMLFCMachine{}
		}
		m, s := dst.Machine, src.Machine
		if s.VcpuCount != 0 { // negative propagates to validation, not dropped
			m.VcpuCount = s.VcpuCount
		}
		if s.MemSizeMiB != 0 {
			m.MemSizeMiB = s.MemSizeMiB
		}
		if s.SMT != nil {
			m.SMT = s.SMT
		}
		if s.CPUTemplate != "" {
			m.CPUTemplate = s.CPUTemplate
		}
		if s.HugePages != "" {
			m.HugePages = s.HugePages
		}
		if s.TrackDirtyPages != nil {
			m.TrackDirtyPages = s.TrackDirtyPages
		}
		if s.PCIeHotplugPorts != nil {
			m.PCIeHotplugPorts = s.PCIeHotplugPorts
		}
		if s.MemBackendType != "" {
			m.MemBackendType = s.MemBackendType
		}
		if s.MemBackendPath != "" {
			m.MemBackendPath = s.MemBackendPath
		}
	}
	if src.Boot != nil {
		if dst.Boot == nil {
			dst.Boot = &YMLFCBoot{}
		}
		if src.Boot.KernelImagePath != "" {
			dst.Boot.KernelImagePath = src.Boot.KernelImagePath
		}
		if src.Boot.BootArgs != "" {
			dst.Boot.BootArgs = src.Boot.BootArgs
		}
		if src.Boot.InitrdPath != "" {
			dst.Boot.InitrdPath = src.Boot.InitrdPath
		}
	}
	if src.CPUConfig != nil {
		dst.CPUConfig = src.CPUConfig
	}
	if src.CPUConfigPath != "" {
		dst.CPUConfigPath = src.CPUConfigPath
	}
	if src.Balloon != nil {
		if dst.Balloon == nil {
			dst.Balloon = &YMLFCBalloon{}
		}
		b, s := dst.Balloon, src.Balloon
		if s.AmountMiB != nil {
			b.AmountMiB = s.AmountMiB
		}
		if s.DeflateOnOOM != nil {
			b.DeflateOnOOM = s.DeflateOnOOM
		}
		if s.StatsPollingIntervalS != nil {
			b.StatsPollingIntervalS = s.StatsPollingIntervalS
		}
		if s.FreePageReporting != nil {
			b.FreePageReporting = s.FreePageReporting
		}
		if s.FreePageHinting != nil {
			b.FreePageHinting = s.FreePageHinting
		}
	}
	if src.MemoryHotplug != nil {
		if dst.MemoryHotplug == nil {
			dst.MemoryHotplug = &YMLFCHotplug{}
		}
		h, s := dst.MemoryHotplug, src.MemoryHotplug
		if s.Enabled != nil {
			h.Enabled = s.Enabled
		}
		if s.TotalSizeMiB != 0 {
			h.TotalSizeMiB = s.TotalSizeMiB
		}
		if s.SlotSizeMiB != 0 {
			h.SlotSizeMiB = s.SlotSizeMiB
		}
		if s.BlockSizeMiB != 0 {
			h.BlockSizeMiB = s.BlockSizeMiB
		}
		if s.RequestedSizeMiB != 0 {
			h.RequestedSizeMiB = s.RequestedSizeMiB
		}
	}
	if src.Entropy != nil {
		if dst.Entropy == nil {
			dst.Entropy = &YMLFCEntropy{}
		}
		if src.Entropy.Enabled != nil {
			dst.Entropy.Enabled = src.Entropy.Enabled
		}
		if src.Entropy.RateLimiter != nil {
			dst.Entropy.RateLimiter = src.Entropy.RateLimiter
		}
	}
	if src.Serial != nil {
		if dst.Serial == nil {
			dst.Serial = &YMLFCSerial{}
		}
		if src.Serial.OutPath != "" {
			dst.Serial.OutPath = src.Serial.OutPath
		}
		if src.Serial.RateLimiter != nil {
			dst.Serial.RateLimiter = src.Serial.RateLimiter
		}
	}
	if src.Logger != nil {
		if dst.Logger == nil {
			dst.Logger = &YMLFCLogger{}
		}
		l, s := dst.Logger, src.Logger
		if s.LogPath != "" {
			l.LogPath = s.LogPath
		}
		if s.Level != "" {
			l.Level = s.Level
		}
		if s.ShowLevel != nil {
			l.ShowLevel = s.ShowLevel
		}
		if s.ShowLogOrigin != nil {
			l.ShowLogOrigin = s.ShowLogOrigin
		}
		if s.Module != "" {
			l.Module = s.Module
		}
	}
	if src.Metrics != nil {
		if dst.Metrics == nil {
			dst.Metrics = &YMLFCMetrics{}
		}
		if src.Metrics.MetricsPath != "" {
			dst.Metrics.MetricsPath = src.Metrics.MetricsPath
		}
		if src.Metrics.EmitID != nil {
			dst.Metrics.EmitID = src.Metrics.EmitID
		}
		if len(src.Metrics.Properties) > 0 {
			dst.Metrics.Properties = mergeStrMaps(dst.Metrics.Properties, src.Metrics.Properties)
		}
	}
	if src.MMDS != nil {
		if dst.MMDS == nil {
			dst.MMDS = &YMLFCMMDS{}
		}
		d, s := dst.MMDS, src.MMDS
		if s.Version != "" {
			d.Version = s.Version
		}
		if s.IPv4Address != "" {
			d.IPv4Address = s.IPv4Address
		}
		if len(s.NetworkInterfaces) > 0 {
			d.NetworkInterfaces = s.NetworkInterfaces
		}
		if s.ImdsCompat != nil {
			d.ImdsCompat = s.ImdsCompat
		}
		if s.DisableHostGet != nil {
			d.DisableHostGet = s.DisableHostGet
		}
		if len(s.Data) > 0 {
			if d.Data == nil {
				d.Data = map[string]any{}
			}
			for k, v := range s.Data {
				d.Data[k] = v
			}
		}
	}
	if src.Vsock != nil {
		if dst.Vsock == nil {
			dst.Vsock = &YMLFCVsock{}
		}
		v, s := dst.Vsock, src.Vsock
		if s.GuestCID != 0 {
			v.GuestCID = s.GuestCID
		}
		if s.UDSPath != "" {
			v.UDSPath = s.UDSPath
		}
		if s.VsockID != "" {
			v.VsockID = s.VsockID
		}
		if s.DmbSizeMiB != 0 {
			v.DmbSizeMiB = s.DmbSizeMiB
		}
		if s.Disabled != nil {
			v.Disabled = s.Disabled
		}
	}
	if src.Enclave != nil {
		if dst.Enclave == nil {
			dst.Enclave = &YMLFCEnclave{}
		}
		if src.Enclave.Enabled != nil {
			dst.Enclave.Enabled = src.Enclave.Enabled
		}
		if len(src.Enclave.Config) > 0 {
			if dst.Enclave.Config == nil {
				dst.Enclave.Config = map[string]any{}
			}
			for k, v := range src.Enclave.Config {
				dst.Enclave.Config[k] = v
			}
		}
	}
	if src.NetworkInterface != nil {
		if dst.NetworkInterface == nil {
			dst.NetworkInterface = &YMLFCNetIface{}
		}
		n, s := dst.NetworkInterface, src.NetworkInterface
		if s.IfaceID != "" {
			n.IfaceID = s.IfaceID
		}
		if s.HostDevName != "" {
			n.HostDevName = s.HostDevName
		}
		if s.GuestMAC != "" {
			n.GuestMAC = s.GuestMAC
		}
		if s.MTU != 0 {
			n.MTU = s.MTU
		}
		if s.DmbSizeMiB != 0 {
			n.DmbSizeMiB = s.DmbSizeMiB
		}
		if s.RxRateLimit != nil {
			n.RxRateLimit = s.RxRateLimit
		}
		if s.TxRateLimit != nil {
			n.TxRateLimit = s.TxRateLimit
		}
	}
	if len(src.NetworkInterfaces) > 0 {
		dst.NetworkInterfaces = src.NetworkInterfaces
	}
	if len(src.Drives) > 0 {
		dst.Drives = src.Drives
	}
	if len(src.Pmem) > 0 {
		dst.Pmem = src.Pmem
	}
	if len(src.Passthrough) > 0 {
		dst.Passthrough = src.Passthrough
	}
	if src.RootDrive != nil && src.RootDrive.RateLimiter != nil {
		dst.RootDrive = &YMLFCRootDrive{RateLimiter: src.RootDrive.RateLimiter}
	}
	if src.Jailer != nil {
		if dst.Jailer == nil {
			j := *src.Jailer
			dst.Jailer = &j
		} else {
			overlayJailer(dst.Jailer, src.Jailer)
		}
	}
	if src.Seccomp != nil {
		if dst.Seccomp == nil {
			dst.Seccomp = &YMLFCSeccomp{}
		}
		if src.Seccomp.Mode != "" {
			dst.Seccomp.Mode = src.Seccomp.Mode
		}
		if src.Seccomp.FilterPath != "" {
			dst.Seccomp.FilterPath = src.Seccomp.FilterPath
		}
	}
	if src.Process != nil {
		if dst.Process == nil {
			dst.Process = &YMLFCProcess{}
		}
		d, p := dst.Process, src.Process
		if p.APISock != "" {
			d.APISock = p.APISock
		}
		if p.ConfigFile != "" {
			d.ConfigFile = p.ConfigFile
		}
		if p.SeccompFilter != "" {
			d.SeccompFilter = p.SeccompFilter
		}
		if p.EnablePCI != nil {
			d.EnablePCI = p.EnablePCI
		}
		if p.LogPath != "" {
			d.LogPath = p.LogPath
		}
		if p.MetricsPath != "" {
			d.MetricsPath = p.MetricsPath
		}
		if p.Level != "" {
			d.Level = p.Level
		}
		if p.ShowLevel != nil {
			d.ShowLevel = p.ShowLevel
		}
		if p.ShowLogOrigin != nil {
			d.ShowLogOrigin = p.ShowLogOrigin
		}
		if p.BootTimer != nil {
			d.BootTimer = p.BootTimer
		}
		if p.HTTPAPIMaxPayloadSize > 0 {
			d.HTTPAPIMaxPayloadSize = p.HTTPAPIMaxPayloadSize
		}
		if p.MMDSSizeLimit > 0 {
			d.MMDSSizeLimit = p.MMDSSizeLimit
		}
		if p.NoAPI != nil {
			d.NoAPI = p.NoAPI
		}
		if p.Metadata != "" {
			d.Metadata = p.Metadata
		}
	}
}

func parseJailer(sm, secMap, defaults map[string]any) *YMLJailer {
	if bVal, ok := yamlx.BoolOk(sm["jailer"]); ok {
		return &YMLJailer{Enabled: bVal}
	}
	if jm := yamlx.Map(sm["jailer"]); len(jm) > 0 {
		return parseJailerMap(jm)
	}
	if bVal, ok := yamlx.BoolOk(secMap["jailer"]); ok {
		j := &YMLJailer{
			Enabled: bVal,
			PIDNS:   yamlx.Bool(secMap["pid_ns"]),
			NetNS:   yamlx.Str(secMap["netns"]),
		}
		if lim := yamlx.Map(secMap["limits"]); len(lim) > 0 {
			j.CgroupCPU = yamlx.Str(lim["cpu"])
			j.CgroupMem = yamlx.Str(lim["memory"])
			j.NoFile = yamlx.Int(lim["nofile"])
			if s := strings.TrimSpace(yamlx.Str(lim["fsize"])); s != "" {
				if b, err := util.ParseSize(s); err == nil {
					j.FSizeBytes = b
				}
			}
		}
		return j
	}
	if jm := yamlx.Map(defaults["jailer"]); len(jm) > 0 {
		return parseJailerMap(jm)
	}
	if bVal, ok := yamlx.BoolOk(defaults["jailer"]); ok {
		// defaults: jailer: false is an explicit opt-out of the
		// new-VM jailer default, not an absence of configuration.
		return &YMLJailer{Enabled: bVal}
	}
	return nil
}

// ResolveRunProfile selects service/VM defaults matching imageOrService (or top-level Simple defaults).
func (y *KotoYML) ResolveRunProfile(imageOrService string) (YMLRunProfile, bool) {
	if y == nil {
		return YMLRunProfile{}, false
	}
	// Exact service name wins over image match: services sharing one
	// image (api + migrate on app) must not inherit each other's
	// drives/pmem/ip/firecracker block.
	for _, s := range y.Profiles {
		if s.Name == imageOrService {
			return s, true
		}
	}
	for _, s := range y.Profiles {
		if s.Image == imageOrService {
			return s, true
		}
	}
	if len(y.Profiles) == 1 && imageOrService == "" {
		return y.Profiles[0], true
	}
	if y.HasSimpleRunConfig || len(y.Defaults) > 0 {
		return y.DefaultRun, true
	}
	return YMLRunProfile{}, false
}

// ---- strict unknown-key validation ----
//
// Every section has an allowlist of the keys the parser actually
// reads. An unknown key is an error naming key + section (a typo must
// never silently do nothing); x-* extension keys are rejected. Free-form maps (env, labels, annotations, symlinks,
// mmds.data, enclave.config, metrics.properties, jailer.cgroups)
// are not key-checked; cpu_config internals and enclave
// numa_nodes[] are strict (swagger shapes, typos must not vanish
// in the JSON round-trip).

// processKeys are the Firecracker process-flag keys accepted flat in
// firecracker: (see YMLFCProcess).
var processKeys = []string{"api_sock", "config_file", "seccomp_filter",
	"enable_pci", "log_path", "metrics_path", "level", "show_level",
	"show_log_origin", "boot_timer", "http_api_max_payload_size",
	"mmds_size_limit", "no_api", "metadata"}

func hasAnyKey(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

var legacyNetworkingKeyList = []string{
	"firewall", "egress", "outbound", "egress_allow", "outbound_allow",
	"egress_deny", "outbound_deny", "inbound", "inbound_allow",
}

func checkKeys(section string, m map[string]any, allowed ...string) []string {
	if len(m) == 0 {
		return nil
	}
	ok := map[string]bool{}
	for _, k := range allowed {
		ok[k] = true
	}
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var issues []string
	for _, k := range keys {
		if ok[k] {
			continue
		}
		issues = append(issues, fmt.Sprintf("unknown key %q in %s", k, section))
	}
	return issues
}

var (
	vmKeys = []string{"cpus", "memory", "smt", "cpu_template", "cpu_config",
		"huge_pages", "track_dirty_pages", "pcie_hotplug_ports"}
	bootKeys    = []string{"args", "init", "initrd", "kernel"}
	balloonKeys = []string{"amount_mib", "deflate_on_oom", "stats_polling_interval_s",
		"free_page_reporting", "free_page_hinting"}
	hotplugKeys  = []string{"enabled", "total_size_mib", "slot_size_mib", "block_size_mib", "requested_size_mib"}
	entropyKeys  = []string{"enabled", "rate_limiter"}
	enclaveKeys  = []string{"enabled", "config", "cpu_ids", "debug_mode", "direct_mode", "cpu_overcommit", "cpu_accounting", "hotplug_mode", "numa_nodes"}
	mmdsKeys     = []string{"version", "ipv4_address", "network_interfaces", "imds_compat", "disable_host_get", "data"}
	securityKeys = []string{"seccomp", "jailer", "pid_ns", "netns", "limits"}
	jailerKeys   = []string{"enabled", "id", "exec_file", "uid", "gid", "chroot_dir", "chroot_base_dir", "netns",
		"pid_ns", "new_pid_ns", "daemonize", "cgroup_version", "parent_cgroup",
		"resource_limits", "cgroups", "cgroup_cpu", "cgroup_mem", "extra_args"}
	networkingKeys = []string{"firewall"}
	firewallKeys   = []string{"mode", "allow_out", "allow_in"}
	driveKeys      = []string{"drive_id", "id", "volume", "path", "path_on_host", "mount", "io_engine",
		"cache_type", "image_format", "partuuid", "socket", "is_read_only", "read_only", "discard",
		"is_root_device", "num_queues", "blk_size", "dmb_size_mib", "rate_limiter", "topology"}
	pmemKeys = []string{"id", "path", "path_on_host", "volume", "read_only", "root_device", "rate_limiter"}
	// Swagger DevicePassthrough is id+sbdf only (pci_address is a
	// working koto alias for sbdf). type/host_device/iommu_group/
	// msi_vectors/bar_size_mib have no Firecracker equivalent and
	// are rejected by name in checkPassthroughList.
	passthroughKeys = []string{"id", "pci_address", "sbdf"}
	cpuConfigKeys   = []string{"kvm_capabilities", "cpuid_modifiers", "msr_modifiers",
		"reg_modifiers", "vcpu_features"}
	netIfaceKeys = []string{"iface_id", "host_dev_name", "guest_mac", "mtu",
		"dmb_size_mib", "rx_rate_limiter", "tx_rate_limiter"}
	rateLimiterKeys = []string{"bandwidth", "ops"}
	tokenBucketKeys = []string{"size", "refill_time", "one_time_burst"}
)

// serviceKeys are the keys parseServiceMap reads from a service map
// (and, for the inheritable subset, from defaults: — defaults uses
// the same list; service-only keys there are simply inherited or
// ignored by construction of parseServiceMap, never silently: every
// key below is read from defaults too except image/ip/depends_on/
// replicas/ports/volumes/drives/pmem/devices, which are rejected in
// defaults by validateUnknownKeys).
var serviceKeys = append([]string{
	"image", "kernel", "build", "command", "cmd", "entrypoint", "user",
	"working_dir", "workdir", "stop_signal", "stop_timeout", "hostname",
	"env", "environment", "env_file", "ports", "volumes", "tmpfs",
	"network", "networks", "dns", "ip",
	"auto_remove", "protected", "locked", "labels", "annotations",
	"cpus", "memory", "smt", "cpu_template", "cpu_config", "huge_pages",
	"track_dirty_pages", "pcie_hotplug_ports", "vm", "boot", "balloon",
	"memory_hotplug", "entropy", "enclave", "metadata", "security",
	"jailer", "seccomp", "networking", "isolate_localhost", "drives", "pmem", "devices",
	"firecracker",
}, legacyNetworkingKeyList...)

var imageKeys = append([]string{
	"from", "kernel", "context", "rootfs_format", "format", "size",
	"squashfs_comp", "packages", "copy", "symlinks", "run", "steps",
	"labels", "env", "cmd", "entrypoint", "user", "workdir", "raw",
	"stop_signal", "stopsignal", "exposed", "expose", "strip", "keep", "dockerfile",
	"args", "build_args", "healthcheck", "volumes",
	"networking", "build",
}, legacyNetworkingKeyList...)

// checkTokenBucket validates one raw token-bucket map: size and
// refill_time are required and positive, one_time_burst >= 0.
// Without this, size: -5 / size: 0 / a missing refill_time parsed
// to a zero bucket and was silently dropped at boot.
func checkTokenBucket(section string, m map[string]any) []string {
	if len(m) == 0 {
		return []string{fmt.Sprintf("%s: token bucket is empty; give size and refill_time or omit the bucket", section)}
	}
	var issues []string
	issues = append(issues, checkKeys(section, m, tokenBucketKeys...)...)
	size := func(key string, required bool) {
		raw, ok := m[key]
		if !ok {
			if required {
				issues = append(issues, fmt.Sprintf("%s.%s is required (positive byte count, e.g. 10485760 or 10M)", section, key))
			}
			return
		}
		s := strings.TrimSpace(yamlx.Str(raw))
		if s == "0" && !required {
			return // explicit zero burst
		}
		if b, err := util.ParseSize(s); err != nil || b < 1 {
			issues = append(issues, fmt.Sprintf("%s.%s %q must be a positive byte count (e.g. 10485760 or 10M)", section, key, s))
		}
	}
	size("size", true)
	size("one_time_burst", false)
	if raw, ok := m["refill_time"]; !ok {
		issues = append(issues, fmt.Sprintf("%s.refill_time is required (positive milliseconds, e.g. 1000)", section))
	} else if n, ok := yamlx.IntOk(raw); !ok || n < 1 {
		issues = append(issues, fmt.Sprintf("%s.refill_time %q must be a positive number of milliseconds", section, yamlx.Str(raw)))
	}
	return issues
}

func checkRateLimiter(section string, m map[string]any) []string {
	if len(m) == 0 {
		return nil
	}
	issues := checkKeys(section, m, rateLimiterKeys...)
	for _, side := range []string{"bandwidth", "ops"} {
		if _, ok := m[side]; ok {
			issues = append(issues, checkTokenBucket(section+"."+side, yamlx.Map(m[side]))...)
		}
	}
	return issues
}

// checkMMDSData requires mmds.data to be a mapping when present:
// a scalar/list data value was silently dropped by the parser.
func checkMMDSData(section string, mmds map[string]any) []string {
	if raw, ok := mmds["data"]; ok {
		if _, isMap := raw.(map[string]any); !isMap {
			return []string{fmt.Sprintf("%s.data must be a mapping (JSON object), got %q", section, yamlx.Str(raw))}
		}
	}
	return nil
}

// checkNetworking validates a networking: block: canonical
// networking.firewall {mode, allow_out, allow_in}, with the flat
// keys as a deprecated alias (warned about at load, not here).
func checkNetworking(section string, m map[string]any) []string {
	issues := checkKeys(section, m, networkingKeys...)
	issues = append(issues, checkKeys(section+".firewall", yamlx.Map(m["firewall"]), firewallKeys...)...)
	return issues
}

// checkCpuConfig validates one cpu_config map strictly, including
// the nested swagger modifier shapes: cpuid_modifiers[]
// {leaf, subleaf, flags, modifiers[{register, bitmap}]},
// msr_modifiers[]/reg_modifiers[] {addr, bitmap},
// vcpu_features[] {index, bitmap}, kvm_capabilities[] (strings).
// register must be the swagger enum eax|ebx|ecx|edx.
func checkCpuConfig(section string, m map[string]any) []string {
	issues := checkKeys(section, m, cpuConfigKeys...)
	for i, item := range yamlx.List(m["cpuid_modifiers"]) {
		cm := yamlx.Map(item)
		sec := fmt.Sprintf("%s.cpuid_modifiers[%d]", section, i)
		issues = append(issues, checkKeys(sec, cm, "leaf", "subleaf", "flags", "modifiers")...)
		for j, mod := range yamlx.List(cm["modifiers"]) {
			mm := yamlx.Map(mod)
			msec := fmt.Sprintf("%s.modifiers[%d]", sec, j)
			issues = append(issues, checkKeys(msec, mm, "register", "bitmap")...)
			if reg := yamlx.Str(mm["register"]); reg != "" && !fc.IsValidCpuidRegister(reg) {
				issues = append(issues, fmt.Sprintf("%s.register %q must be eax|ebx|ecx|edx", msec, reg))
			}
		}
	}
	for _, listKey := range []string{"msr_modifiers", "reg_modifiers"} {
		for i, item := range yamlx.List(m[listKey]) {
			issues = append(issues, checkKeys(
				fmt.Sprintf("%s.%s[%d]", section, listKey, i),
				yamlx.Map(item), "addr", "bitmap")...)
		}
	}
	for i, item := range yamlx.List(m["vcpu_features"]) {
		issues = append(issues, checkKeys(
			fmt.Sprintf("%s.vcpu_features[%d]", section, i),
			yamlx.Map(item), "index", "bitmap")...)
	}
	return issues
}

// checkEnclaveNuma validates enclave.numa_nodes[] entries strictly
// ({parent_numa, vcpu_count, mem_size_mib}), in both the direct
// swagger spelling and inside the free-form enclave.config map.
func checkEnclaveNuma(section string, enc map[string]any) []string {
	var issues []string
	check := func(sec string, v any) {
		for i, item := range yamlx.List(v) {
			issues = append(issues, checkKeys(
				fmt.Sprintf("%s.numa_nodes[%d]", sec, i),
				yamlx.Map(item), "parent_numa", "vcpu_count", "mem_size_mib")...)
		}
	}
	check(section, enc["numa_nodes"])
	if cfg := yamlx.Map(enc["config"]); len(cfg) > 0 {
		check(section+".config", cfg["numa_nodes"])
	}
	return issues
}

// checkDriveList / checkPmemList / checkPassthroughList validate
// device list entries wherever they are spelled (service lists and
// firecracker.drives/pmem/device-passthrough).
func checkDriveList(section string, items []any) []string {
	var issues []string
	for i, item := range items {
		dm := yamlx.Map(item)
		sec := fmt.Sprintf("%s[%d]", section, i)
		issues = append(issues, checkKeys(sec, dm, driveKeys...)...)
		issues = append(issues, checkRateLimiter(sec+".rate_limiter", yamlx.Map(dm["rate_limiter"]))...)
		issues = append(issues, checkKeys(sec+".topology", yamlx.Map(dm["topology"]),
			"physical_block_exp", "alignment_offset", "min_io_size", "opt_io_size")...)
		if yamlx.Str(dm["socket"]) != "" {
			// vhost-user block: upstream accepts only drive_id,
			// partuuid, is_root_device, cache_type, socket. Presence
			// of any virtio-block field (even a default value like
			// io_engine: Sync) is rejected by Firecracker, so reject
			// it here naming the field.
			for _, bad := range []string{"io_engine", "num_queues", "blk_size",
				"image_format", "rate_limiter", "dmb_size_mib", "discard",
				"topology", "is_read_only", "read_only", "path_on_host",
				"path", "volume", "mount"} {
				if _, ok := dm[bad]; ok {
					issues = append(issues, fmt.Sprintf("%s.%s is not supported on a vhost-user (socket) drive (allowed: drive_id, partuuid, is_root_device, cache_type, socket); remove %s", sec, bad, bad))
				}
			}
		}
	}
	return issues
}

func checkPmemList(section string, items []any) []string {
	var issues []string
	for i, item := range items {
		pm := yamlx.Map(item)
		sec := fmt.Sprintf("%s[%d]", section, i)
		issues = append(issues, checkKeys(sec, pm, pmemKeys...)...)
		issues = append(issues, checkRateLimiter(sec+".rate_limiter", yamlx.Map(pm["rate_limiter"]))...)
	}
	return issues
}

func checkPassthroughList(section string, items []any) []string {
	var issues []string
	for i, item := range items {
		pm := yamlx.Map(item)
		sec := fmt.Sprintf("%s[%d]", section, i)
		for _, bad := range []string{"type", "host_device", "iommu_group", "msi_vectors", "bar_size_mib"} {
			if _, ok := pm[bad]; ok {
				issues = append(issues, fmt.Sprintf("%s.%s is not a Firecracker device-passthrough field (swagger DevicePassthrough is id+sbdf only); remove %s — it would be silently dropped", sec, bad, bad))
			}
		}
		if _, hasSBDF := pm["sbdf"]; hasSBDF {
			if _, hasPCI := pm["pci_address"]; hasPCI {
				issues = append(issues, fmt.Sprintf("%s: both sbdf and pci_address are set; use sbdf only", sec))
			}
		}
		issues = append(issues, checkKeys(sec, pm, append(append([]string{}, passthroughKeys...),
			"type", "host_device", "iommu_group", "msi_vectors", "bar_size_mib")...)...)
	}
	return issues
}

// checkBalloonRaw: balloon present requires amount_mib (swagger
// Balloon.amount_mib is required; without it koto would boot a
// 0MiB balloon the user never asked for).
func checkBalloonRaw(section string, parent map[string]any) []string {
	raw, ok := parent["balloon"]
	if !ok {
		return nil
	}
	bal := yamlx.Map(raw)
	var issues []string
	issues = append(issues, checkKeys(section, bal, balloonKeys...)...)
	if _, ok := bal["amount_mib"]; !ok {
		issues = append(issues, fmt.Sprintf("%s.amount_mib is required when balloon is present (swagger Balloon.amount_mib); give amount_mib or remove balloon", section))
	}
	return issues
}

// checkEntropyRaw: entropy enabled: false with a rate_limiter is a
// limiter that would never apply — clear error, not a silent no-op.
func checkEntropyRaw(section string, parent map[string]any) []string {
	ent := yamlx.Map(parent["entropy"])
	if len(ent) == 0 {
		return nil
	}
	var issues []string
	issues = append(issues, checkKeys(section, ent, entropyKeys...)...)
	issues = append(issues, checkRateLimiter(section+".rate_limiter", yamlx.Map(ent["rate_limiter"]))...)
	if enabled, ok := yamlx.BoolOk(ent["enabled"]); ok && !enabled {
		if _, hasRL := ent["rate_limiter"]; hasRL {
			issues = append(issues, fmt.Sprintf("%s.rate_limiter is set but %s.enabled is false; the limiter would never apply — remove rate_limiter or enable entropy", section, section))
		}
	}
	return issues
}

// enclaveSwaggerKeys are the swagger EnclaveConfig properties.
var enclaveSwaggerKeys = []string{"cpu_ids", "debug_mode", "direct_mode",
	"cpu_overcommit", "cpu_accounting", "hotplug_mode", "numa_nodes"}

// checkEnclaveRaw validates enclave: including the nested config:
// map — unknown config keys are typos that would vanish on
// PUT /enclave, so they are errors naming the key.
func checkEnclaveRaw(section string, enc map[string]any) []string {
	if len(enc) == 0 {
		return nil
	}
	var issues []string
	issues = append(issues, checkKeys(section, enc, enclaveKeys...)...)
	if cfg, ok := enc["config"]; ok {
		cfgMap, isMap := cfg.(map[string]any)
		if !isMap {
			issues = append(issues, fmt.Sprintf("%s.config must be a mapping (swagger EnclaveConfig), got %q", section, yamlx.Str(cfg)))
		} else {
			for k := range cfgMap {
				found := false
				for _, allowed := range enclaveSwaggerKeys {
					if k == allowed {
						found = true
					}
				}
				if !found {
					issues = append(issues, fmt.Sprintf("unknown key %q in %s.config (swagger EnclaveConfig fields: %s)", k, section, strings.Join(enclaveSwaggerKeys, ", ")))
				}
			}
		}
	}
	issues = append(issues, checkEnclaveNuma(section, enc)...)
	return issues
}

// checkNetIface validates one NetworkInterface map + its limiters.
func checkNetIface(section string, ni map[string]any) []string {
	issues := checkKeys(section, ni, netIfaceKeys...)
	issues = append(issues, checkRateLimiter(section+".rx_rate_limiter", yamlx.Map(ni["rx_rate_limiter"]))...)
	issues = append(issues, checkRateLimiter(section+".tx_rate_limiter", yamlx.Map(ni["tx_rate_limiter"]))...)
	return issues
}

// checkServiceNested validates the nested blocks of a service/defaults/
// top-level map. section is the display prefix, e.g. "services.web".
func checkServiceNested(section string, sm map[string]any) []string {
	var issues []string
	issues = append(issues, checkKeys(section+".vm", yamlx.Map(sm["vm"]), vmKeys...)...)
	issues = append(issues, checkKeys(section+".boot", yamlx.Map(sm["boot"]), bootKeys...)...)
	issues = append(issues, checkBalloonRaw(section+".balloon", sm)...)
	issues = append(issues, checkKeys(section+".memory_hotplug", yamlx.Map(sm["memory_hotplug"]), hotplugKeys...)...)
	issues = append(issues, checkEntropyRaw(section+".entropy", sm)...)
	issues = append(issues, checkEnclaveRaw(section+".enclave", yamlx.Map(sm["enclave"]))...)
	issues = append(issues, checkKeys(section+".metadata", yamlx.Map(sm["metadata"]), "mmds")...)
	if md := yamlx.Map(sm["metadata"]); len(md) > 0 {
		issues = append(issues, checkKeys(section+".metadata.mmds", yamlx.Map(md["mmds"]), mmdsKeys...)...)
		issues = append(issues, checkMMDSData(section+".metadata.mmds", yamlx.Map(md["mmds"]))...)
	}
	issues = append(issues, checkKeys(section+".security", yamlx.Map(sm["security"]), securityKeys...)...)
	if sec := yamlx.Map(sm["security"]); len(sec) > 0 {
		issues = append(issues, checkKeys(section+".security.limits", yamlx.Map(sec["limits"]),
			"cpu", "memory", "nofile", "fsize")...)
	}
	issues = append(issues, checkJailer(section+".jailer", sm["jailer"])...)
	issues = append(issues, checkNetworking(section+".networking", yamlx.Map(sm["networking"]))...)
	if b := yamlx.Map(sm["build"]); len(b) > 0 {
		issues = append(issues, checkKeys(section+".build", b, "context")...)
	}
	issues = append(issues, checkDriveList(section+".drives", yamlx.List(sm["drives"]))...)
	issues = append(issues, checkPmemList(section+".pmem", yamlx.List(sm["pmem"]))...)
	if devs := yamlx.Map(sm["devices"]); len(devs) > 0 {
		issues = append(issues, checkKeys(section+".devices", devs, "passthrough", "pmem")...)
		issues = append(issues, checkPassthroughList(section+".devices.passthrough", yamlx.List(devs["passthrough"]))...)
		issues = append(issues, checkPmemList(section+".devices.pmem", yamlx.List(devs["pmem"]))...)
	}
	issues = append(issues, checkFirecracker(section+".firecracker", yamlx.Map(sm["firecracker"]))...)
	return issues
}

func checkJailer(section string, v any) []string {
	jm := yamlx.Map(v)
	if len(jm) == 0 {
		return nil // bool form or absent
	}
	issues := checkKeys(section, jm, jailerKeys...)
	issues = append(issues, checkKeys(section+".resource_limits",
		yamlx.Map(jm["resource_limits"]), "nofile", "no_file", "fsize")...)
	return issues
}

// firecrackerKeys is the strict allowlist for one firecracker:
// block: canonical FullVmConfiguration hyphen keys, their underscore
// aliases, koto-only additions (serial, mmds, network_interface,
// root_drive, jailer, seccomp) and the flat process-flag keys.
// The swagger drift test asserts every FullVmConfiguration key is
// in this list.
var firecrackerKeys = append([]string{
	// FullVmConfiguration (swagger) — hyphen canonical.
	"balloon", "drives", "boot-source", "cpu-config", "enclave",
	"logger", "machine-config", "metrics", "memory-hotplug",
	"mmds-config", "network-interfaces", "pmem", "vsock", "entropy",
	"device-passthrough",
	// Underscore aliases for the hyphen keys.
	"machine_config", "boot_source", "cpu_config", "memory_hotplug",
	"mmds", "network_interfaces", "device_passthrough",
	// Koto-only additions (not in FullVmConfiguration).
	"serial", "network_interface", "root_drive", "jailer", "seccomp",
}, processKeys...)

// checkFirecracker validates the canonical firecracker: block.
func checkFirecracker(section string, fm map[string]any) []string {
	if len(fm) == 0 {
		return nil
	}
	var issues []string
	issues = append(issues, checkKeys(section, fm, firecrackerKeys...)...)
	// One block, one spelling: hyphen canonical + underscore alias
	// together is ambiguous, so it is an error, not a silent merge.
	for hyphen, under := range firecrackerHyphenKeys {
		_, hasHyphen := fm[hyphen]
		_, hasUnder := fm[under]
		if hasHyphen && hasUnder {
			issues = append(issues, fmt.Sprintf(
				"%s: both %q and %q are set; use one spelling (%q is canonical)",
				section, hyphen, under, hyphen))
		}
	}
	// label names a nested section the way the user spelled it.
	label := func(under string) string {
		for hyphen, u := range firecrackerHyphenKeys {
			if u == under {
				if _, ok := fm[hyphen]; ok {
					return section + "." + hyphen
				}
			}
		}
		return section + "." + under
	}
	fm = normalizeFirecrackerBlock(fm)
	mc := yamlx.Map(fm["machine_config"])
	if _, ok := mc["gdb_socket_path"]; ok {
		// Commented out in the v1.19.0 swagger: it exists only in a
		// custom Firecracker build with --features gdb. Koto's
		// Firecracker has no gdb feature, so this can never work —
		// clear error instead of an unknown-key shrug or silent drop.
		issues = append(issues, fmt.Sprintf("%s.gdb_socket_path is not supported: it requires a custom Firecracker build with --features gdb, which koto's Firecracker does not have; remove gdb_socket_path", label("machine_config")))
	}
	issues = append(issues, checkKeys(label("machine_config"), mc,
		"vcpu_count", "mem_size_mib", "smt", "cpu_template", "huge_pages",
		"track_dirty_pages", "pcie_hotplug_ports", "mem_backend", "gdb_socket_path")...)
	issues = append(issues, checkKeys(label("machine_config")+".mem_backend",
		yamlx.Map(mc["mem_backend"]), "backend_type", "backend_path")...)
	issues = append(issues, checkKeys(label("boot_source"), yamlx.Map(fm["boot_source"]),
		"kernel_image_path", "boot_args", "initrd_path")...)
	if raw, ok := fm["cpu_config"]; ok {
		switch raw.(type) {
		case string:
			// cpu-config: "path.json" — resolved at load.
		case map[string]any:
			issues = append(issues, checkCpuConfig(label("cpu_config"), yamlx.Map(raw))...)
		default:
			issues = append(issues, fmt.Sprintf("%s must be a mapping (inline CpuConfig) or a string path to a cpu-config JSON file", label("cpu_config")))
		}
	}
	issues = append(issues, checkBalloonRaw(section+".balloon", fm)...)
	issues = append(issues, checkKeys(label("memory_hotplug"), yamlx.Map(fm["memory_hotplug"]),
		"total_size_mib", "slot_size_mib", "block_size_mib", "requested_size_mib")...)
	issues = append(issues, checkEntropyRaw(section+".entropy", fm)...)
	ser := yamlx.Map(fm["serial"])
	issues = append(issues, checkKeys(section+".serial", ser, "serial_out_path", "rate_limiter")...)
	if srl := yamlx.Map(ser["rate_limiter"]); hasAnyKey(srl, "size", "refill_time", "one_time_burst") {
		issues = append(issues, checkTokenBucket(section+".serial.rate_limiter", srl)...)
	} else {
		// Serial rate_limiter is a single TokenBucket on the wire;
		// an ops bucket would be silently dropped at boot.
		if _, hasOps := srl["ops"]; hasOps {
			issues = append(issues, fmt.Sprintf("%s.serial.rate_limiter.ops is not supported: serial rate_limiter is a single token bucket (use size/refill_time/one_time_burst, or bandwidth:)", section))
		}
		issues = append(issues, checkRateLimiter(section+".serial.rate_limiter", srl)...)
	}
	issues = append(issues, checkKeys(section+".logger", yamlx.Map(fm["logger"]),
		"log_path", "level", "show_level", "show_log_origin", "module")...)
	issues = append(issues, checkKeys(section+".metrics", yamlx.Map(fm["metrics"]),
		"metrics_path", "emit_id", "properties")...)
	if propsRaw, ok := yamlx.Map(fm["metrics"])["properties"]; ok {
		// Swagger Metrics.properties is map[string]string; a nested
		// map/list value would be silently stringified/dropped.
		props, isMap := propsRaw.(map[string]any)
		if !isMap {
			issues = append(issues, fmt.Sprintf("%s.metrics.properties must be a mapping of string values, got %q", section, yamlx.Str(propsRaw)))
		} else {
			var keys []string
			for k := range props {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if _, isStr := props[k].(string); !isStr {
					issues = append(issues, fmt.Sprintf("%s.metrics.properties.%s must be a string (swagger Metrics.properties is map[string]string)", section, k))
				}
			}
		}
	}
	issues = append(issues, checkKeys(label("mmds"), yamlx.Map(fm["mmds"]), mmdsKeys...)...)
	issues = append(issues, checkMMDSData(label("mmds"), yamlx.Map(fm["mmds"]))...)
	issues = append(issues, checkKeys(section+".vsock", yamlx.Map(fm["vsock"]),
		"guest_cid", "uds_path", "vsock_id", "dmb_size_mib", "disabled")...)
	issues = append(issues, checkEnclaveRaw(section+".enclave", yamlx.Map(fm["enclave"]))...)
	issues = append(issues, checkNetIface(section+".network_interface", yamlx.Map(fm["network_interface"]))...)
	for i, item := range yamlx.List(fm["network_interfaces"]) {
		issues = append(issues, checkNetIface(
			fmt.Sprintf("%s[%d]", label("network_interfaces"), i), yamlx.Map(item))...)
	}
	issues = append(issues, checkDriveList(section+".drives", yamlx.List(fm["drives"]))...)
	issues = append(issues, checkPmemList(section+".pmem", yamlx.List(fm["pmem"]))...)
	issues = append(issues, checkPassthroughList(label("device_passthrough"), yamlx.List(fm["device_passthrough"]))...)
	rd := yamlx.Map(fm["root_drive"])
	issues = append(issues, checkKeys(section+".root_drive", rd, "rate_limiter")...)
	issues = append(issues, checkRateLimiter(section+".root_drive.rate_limiter", yamlx.Map(rd["rate_limiter"]))...)
	issues = append(issues, checkJailer(section+".jailer", fm["jailer"])...)
	issues = append(issues, checkKeys(section+".seccomp", yamlx.Map(fm["seccomp"]),
		"mode", "filter_path")...)
	return issues
}

// validateUnknownKeys is the strict-schema pass over the raw document.
func validateUnknownKeys(m map[string]any) []string {
	var issues []string
	topKeys := append([]string{
		"koto", "version", "name", "tag", "include", "env",
		"cpu_templates", "source", "filter", "runtime", "network",
		"volumes", "networks", "kernels", "images", "services",
	}, serviceKeys...)
	topKeys = append(topKeys, imageKeys...)
	issues = append(issues, checkKeys("top-level", m, topKeys...)...)
	issues = append(issues, checkServiceNested("top-level", m)...)

	src := yamlx.Map(m["source"])
	issues = append(issues, checkKeys("source", src, "image", "kernel", "build")...)
	issues = append(issues, checkKeys("source.build", yamlx.Map(src["build"]), "context")...)
	issues = append(issues, checkKeys("filter", yamlx.Map(m["filter"]), "remove", "keep")...)
	issues = append(issues, checkKeys("runtime", yamlx.Map(m["runtime"]),
		"user", "command", "entrypoint", "working_dir", "expose", "stop_signal", "environment")...)
	if net := yamlx.Map(m["network"]); len(net) > 0 {
		issues = append(issues, checkKeys("network", net, "name", "ports")...)
	}
	for name, raw := range yamlx.Map(m["cpu_templates"]) {
		issues = append(issues, checkCpuConfig("cpu_templates."+name, yamlx.Map(raw))...)
	}

	// defaults: inheritable service keys only.
	defaults := yamlx.Map(m["defaults"])
	if len(defaults) > 0 {
		var defKeys []string
		for _, k := range serviceKeys {
			switch k {
			case "image", "ip", "depends_on", "replicas", "ports", "volumes", "drives", "pmem", "devices", "build":
				// per-service only; in defaults they would be silently ignored
			default:
				defKeys = append(defKeys, k)
			}
		}
		issues = append(issues, checkKeys("defaults", defaults, defKeys...)...)
		issues = append(issues, checkServiceNested("defaults", defaults)...)
	}

	for name, raw := range yamlx.Map(m["services"]) {
		sm := yamlx.Map(raw)
		issues = append(issues, checkKeys("services."+name, sm, serviceKeys...)...)
		issues = append(issues, checkServiceNested("services."+name, sm)...)
	}
	for name, raw := range yamlx.Map(m["images"]) {
		im := yamlx.Map(raw)
		issues = append(issues, checkKeys("images."+name, im, imageKeys...)...)
		issues = append(issues, checkNetworking("images."+name+".networking",
			yamlx.Map(im["networking"]))...)
		issues = append(issues, checkKeys("images."+name+".build",
			yamlx.Map(im["build"]), "context", "dockerfile")...)
		for i, item := range yamlx.List(im["copy"]) {
			if cm := yamlx.Map(item); len(cm) > 0 {
				issues = append(issues, checkKeys(
					fmt.Sprintf("images.%s.copy[%d]", name, i), cm,
					"src", "from", "dst", "to", "mode", "chmod", "chown")...)
			}
		}
	}
	// Simple top-level image copy: entries.
	for i, item := range yamlx.List(m["copy"]) {
		if cm := yamlx.Map(item); len(cm) > 0 {
			issues = append(issues, checkKeys(
				fmt.Sprintf("top-level.copy[%d]", i), cm, "src", "from", "dst", "to", "mode", "chmod", "chown")...)
		}
	}
	for name, raw := range yamlx.Map(m["networks"]) {
		nm := yamlx.Map(raw)
		issues = append(issues, checkKeys("networks."+name, nm, append([]string{
			"driver", "bridge", "subnet", "gateway", "ipv6_cidr", "mtu",
			"dns", "isolate_localhost", "networking", "labels",
		}, legacyNetworkingKeyList...)...)...)
		issues = append(issues, checkNetworking("networks."+name+".networking",
			yamlx.Map(nm["networking"]))...)
	}
	for name, raw := range yamlx.Map(m["kernels"]) {
		issues = append(issues, checkKeys("kernels."+name, yamlx.Map(raw),
			"path", "url", "version", "arch", "sha256", "default")...)
	}
	volumeKeys := []string{"name", "mount", "size", "seed", "format", "label", "mkfs_opts", "read_only"}
	switch vols := m["volumes"].(type) {
	case []any:
		for i, item := range vols {
			if vm := yamlx.Map(item); len(vm) > 0 {
				issues = append(issues, checkKeys(
					fmt.Sprintf("volumes[%d]", i), vm, volumeKeys...)...)
			}
		}
	case map[string]any:
		for name, raw := range vols {
			issues = append(issues, checkKeys("volumes."+name, yamlx.Map(raw), volumeKeys...)...)
		}
	}
	return issues
}

// validateFileSplit enforces the two-file split by basename:
// firecracker.yml is image-build only, firecracker.yml is
// run-VM only. Legacy koto.yml (and any other -f name) may mix.
// Shared keys (name, cmd, entrypoint, env, labels, user, workdir,
// stop_signal, profile, networking) are allowed in both: image
// config in the build file, VM override / mutable firewall in the
// run file.
func validateFileSplit(path string, m map[string]any) []string {
	return nil // one firecracker.yml build+run
}

// ValidateKotoYML validates firecracker.yml constraints (Simple mode & koto: 1 Firecracker v1.19.0).
func ValidateKotoYML(y *KotoYML) []string {
	var issues []string
	if y.UsesDockerfile {
		issues = append(issues, "Koto uses YAML recipes only (from/packages/copy/symlinks/run/steps); dockerfile is not supported")
	}
	if y.Koto != 0 && y.Koto != 1 {
		issues = append(issues, fmt.Sprintf("koto schema version must be 1, got %d", y.Koto))
	}
	for _, n := range y.Networks {
		if n.NetworkingErr != "" {
			issues = append(issues, fmt.Sprintf("network %s: %s", n.Name, n.NetworkingErr))
		}
		if err := util.ValidName("network", n.Name); err != nil {
			issues = append(issues, err.Error())
		}
		if n.Driver != "" && n.Driver != "nat" && n.Driver != "isolated" && n.Driver != "bridged" {
			issues = append(issues, fmt.Sprintf("network %s: invalid driver %q", n.Name, n.Driver))
		}
		if n.Outbound != "" && n.Outbound != "nat" && n.Outbound != "none" && n.Outbound != "restricted" {
			issues = append(issues, fmt.Sprintf("network %s: invalid outbound %q (nat|none|restricted)", n.Name, n.Outbound))
		}
		if n.Inbound != "" && n.Inbound != "deny" && n.Inbound != "allow" {
			issues = append(issues, fmt.Sprintf("network %s: invalid inbound %q (deny|allow)", n.Name, n.Inbound))
		}
	}
	for _, img := range y.Images {
		if IsDistrolessRef(img.From) || img.From == "scratch" {
			kind := "distroless"
			if img.From == "scratch" {
				kind = "scratch"
			}
			if len(img.Packages) > 0 || len(img.Run) > 0 {
				issues = append(issues, fmt.Sprintf("image %s: %s has no shell/apk; packages:/run: cannot run there — copy a prebuilt artifact, or build with alpine then copy the result", img.Name, kind))
			}
			for _, st := range img.Steps {
				if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(st)), "RUN ") {
					issues = append(issues, fmt.Sprintf("image %s: %s has no shell; RUN step cannot run there — copy a prebuilt artifact", img.Name, kind))
				}
			}
		}
		if img.UsesDockerfile {
			issues = append(issues, fmt.Sprintf("image %s: Koto uses YAML recipes only (from/packages/copy/symlinks/run/steps); dockerfile is not supported", img.Name))
		}
		if img.RootfsFormat != "" && img.RootfsFormat != "squashfs" && img.RootfsFormat != "ext4" {
			issues = append(issues, fmt.Sprintf("image %s: invalid rootfs format %q (squashfs|ext4)", img.Name, img.RootfsFormat))
		}
		if img.SquashfsComp != "" && img.SquashfsComp != "zstd" && img.SquashfsComp != "gzip" && img.SquashfsComp != "xz" && img.SquashfsComp != "lz4" {
			issues = append(issues, fmt.Sprintf("image %s: invalid squashfs_comp %q (zstd|gzip|xz|lz4)", img.Name, img.SquashfsComp))
		}
		for _, v := range img.Volumes {
			if !strings.HasPrefix(v, "/") {
				issues = append(issues, fmt.Sprintf("image %s: volumes entry %q must be an absolute guest path", img.Name, v))
			}
		}
		for _, cp := range img.Copy {
			if cp.Mode != "" {
				if _, err := strconv.ParseUint(cp.Mode, 8, 32); err != nil {
					issues = append(issues, fmt.Sprintf("image %s: copy mode %q is not octal (e.g. 0755)", img.Name, cp.Mode))
				}
			}
		}
	}
	for _, img := range y.Images {
		if img.NetworkingErr != "" {
			issues = append(issues, fmt.Sprintf("image %s: %s", img.Name, img.NetworkingErr))
		}
		if _, err := network.ValidateAllowEntries(append(append([]string{}, img.AllowOut...), img.AllowIn...)); err != nil {
			issues = append(issues, fmt.Sprintf("image %s: %v", img.Name, err))
		}
		if img.Profile != "" && img.Profile != "ai-agent" {
			issues = append(issues, fmt.Sprintf("image %s: unknown profile %q (ai-agent)", img.Name, img.Profile))
		}
	}
	if y.DefaultRun.PCIeHotplugPorts < 0 || y.DefaultRun.PCIeHotplugPorts > 31 {
		issues = append(issues, fmt.Sprintf("machine-config: pcie_hotplug_ports %d must be 0..31", y.DefaultRun.PCIeHotplugPorts))
	}
	for _, s := range y.Profiles {
		if s.NetworkingErr != "" {
			issues = append(issues, fmt.Sprintf("service %s: %s", s.Name, s.NetworkingErr))
		}
		if err := util.ValidName("service", s.Name); err != nil {
			issues = append(issues, err.Error())
		}
		if s.CPUTemplate != "" && !fc.IsValidCPUTemplate(s.CPUTemplate) {
			if _, ok := y.CustomCPUTemplates[s.CPUTemplate]; !ok {
				issues = append(issues, fmt.Sprintf("service %s: invalid cpu_template %q", s.Name, s.CPUTemplate))
			}
		}
		if s.HugePages != "" && !fc.IsValidHugePages(s.HugePages) {
			issues = append(issues, fmt.Sprintf("service %s: invalid huge_pages %q", s.Name, s.HugePages))
		}
		if s.PCIeHotplugPorts < 0 || s.PCIeHotplugPorts > 31 {
			issues = append(issues, fmt.Sprintf("service %s: pcie_hotplug_ports %d must be 0..31", s.Name, s.PCIeHotplugPorts))
		}
		if s.PCIeHotplugPorts > 0 && s.Firecracker != nil && s.Firecracker.Process != nil &&
			s.Firecracker.Process.EnablePCI != nil && !*s.Firecracker.Process.EnablePCI {
			issues = append(issues, fmt.Sprintf("service %s: pcie_hotplug_ports %d requires --enable-pci; remove firecracker.enable_pci: false (koto enables PCI automatically when ports > 0)", s.Name, s.PCIeHotplugPorts))
		}
		if s.MMDSVersion != "" && !fc.InEnum(fc.MmdsVersions, s.MMDSVersion) {
			issues = append(issues, fmt.Sprintf("service %s: invalid mmds version %q (V1|V2)", s.Name, s.MMDSVersion))
		}
		if s.Egress != "" && s.Egress != "nat" && s.Egress != "none" && s.Egress != "restricted" {
			issues = append(issues, fmt.Sprintf("service %s: invalid egress %q (nat|none|restricted)", s.Name, s.Egress))
		}
		if _, err := network.ValidateAllowEntries(append(append([]string{}, s.EgressAllow...), s.InboundAllow...)); err != nil {
			issues = append(issues, fmt.Sprintf("service %s: %v", s.Name, err))
		}
		if s.Profile != "" && s.Profile != "ai-agent" {
			issues = append(issues, fmt.Sprintf("service %s: unknown profile %q (ai-agent)", s.Name, s.Profile))
		}
		if s.Replicas < 0 || s.Replicas > 1000 {
			issues = append(issues, fmt.Sprintf("service %s: replicas %d must be 0..1000", s.Name, s.Replicas))
		}
		if s.Replicas > 1 && s.IP != "" {
			issues = append(issues, fmt.Sprintf("service %s: replicas > 1 cannot share a static ip:; remove ip: (IPAM assigns each replica)", s.Name))
		}
		if s.CPUs < 0 || s.CPUs > 64 {
			issues = append(issues, fmt.Sprintf("service %s: cpus %d must be 1..64", s.Name, s.CPUs))
		}
		issues = append(issues, validateJailer("service "+s.Name, s.Jailer)...)
		issues = append(issues, validateYMLDevices("service "+s.Name, s)...)
		issues = append(issues, validateCompat("service "+s.Name, s)...)
	}
	if y.DefaultRun.NetworkingErr != "" && len(y.Profiles) == 0 && len(y.Images) == 0 {
		issues = append(issues, y.DefaultRun.NetworkingErr)
	}
	if _, err := network.ValidateAllowEntries(append(append([]string{}, y.DefaultRun.EgressAllow...), y.DefaultRun.InboundAllow...)); err != nil {
		issues = append(issues, err.Error())
	}
	if y.DefaultRun.CPUTemplate != "" && !fc.IsValidCPUTemplate(y.DefaultRun.CPUTemplate) {
		if _, ok := y.CustomCPUTemplates[y.DefaultRun.CPUTemplate]; !ok {
			issues = append(issues, fmt.Sprintf("invalid cpu_template %q", y.DefaultRun.CPUTemplate))
		}
	}
	for name, cfg := range y.CustomCPUTemplates {
		issues = append(issues, validateCpuConfigRegisters("cpu_templates."+name, &cfg)...)
	}
	for _, s := range y.Profiles {
		issues = append(issues, validateFirecracker("service "+s.Name, s.Firecracker)...)
	}
	issues = append(issues, validateFirecracker("top-level", y.DefaultRun.Firecracker)...)
	if y.DefaultRun.CPUs < 0 || y.DefaultRun.CPUs > 64 {
		issues = append(issues, fmt.Sprintf("cpus %d must be 1..64", y.DefaultRun.CPUs))
	}
	issues = append(issues, validateJailer("top-level", y.DefaultRun.Jailer)...)
	issues = append(issues, validateYMLDevices("top-level", y.DefaultRun)...)
	issues = append(issues, validateCompat("top-level", y.DefaultRun)...)
	return issues
}

// validateYMLDevices checks drives/pmem/passthrough of one service
// (or the top-level defaults) with the same rules the record
// validator applies at boot, so a bad device fails at YAML load
// naming the service instead of at InstanceStart.
func validateYMLDevices(where string, s YMLRunProfile) []string {
	var issues []string
	driveIDs := map[string]bool{}
	for i, d := range s.Drives {
		sec := fmt.Sprintf("%s drive %s", where, d.ID)
		if d.ID == "" {
			sec = fmt.Sprintf("%s drives[%d]", where, i)
		}
		// Device ids are sanitized (api-data -> api_data), never
		// rejected for hyphens; reserved/duplicate checks run on
		// the sanitized Firecracker id.
		if sid := fc.SanitizeID(d.ID); d.ID != "" && ((sid == "rootfs" && !d.IsRoot) || sid == "config" || sid == "overlay") {
			issues = append(issues, fmt.Sprintf("%s: drive_id %q is reserved for koto's own %s drive; pick another id", sec, d.ID, sid))
		}
		effID := d.ID
		if effID == "" {
			effID = d.Volume
		}
		if effID != "" {
			if driveIDs[fc.SanitizeID(effID)] {
				issues = append(issues, fmt.Sprintf("%s: drive_id %q is duplicated after sanitizing to a Firecracker id", sec, effID))
			}
			driveIDs[fc.SanitizeID(effID)] = true
		}
		// Official drives may name the rootfs drive explicitly.
		sources := 0
		for _, src := range []string{d.Volume, d.Path, d.Socket} {
			if src != "" {
				sources++
			}
		}
		if sources != 1 {
			issues = append(issues, fmt.Sprintf("%s: exactly one drive source is required (volume, path_on_host or socket), got %d", sec, sources))
		}
		if d.Socket != "" {
			// vhost-user allowed subset (upstream VhostUserBlockConfig:
			// drive_id, partuuid, is_root_device, cache_type, socket).
			for _, bad := range []struct {
				field string
				set   bool
			}{
				{"io_engine", d.IOEngine != ""},
				{"num_queues", d.NumQueues != 0},
				{"blk_size", d.BlkSize != 0},
				{"image_format", d.ImageFormat != ""},
				{"rate_limiter", d.RateLimiter != nil},
				{"dmb_size_mib", d.DmbSizeMiB != 0},
				{"is_read_only", d.ReadOnly},
				{"topology", d.Topology != nil},
			} {
				if bad.set {
					issues = append(issues, fmt.Sprintf("%s: %s is not supported on a vhost-user (socket) drive (allowed: drive_id, partuuid, is_root_device, cache_type, socket); remove %s", sec, bad.field, bad.field))
				}
			}
		}
		if d.NumQueues < 0 {
			issues = append(issues, fmt.Sprintf("%s: num_queues %d must be >= 1", sec, d.NumQueues))
		}
		if d.NumQueues > 0 && s.CPUs > 0 && d.NumQueues > s.CPUs {
			issues = append(issues, fmt.Sprintf("%s: num_queues %d exceeds vcpu_count %d (Firecracker: num_queues cannot exceed vCPUs)", sec, d.NumQueues, s.CPUs))
		}
		if d.BlkSize != 0 && (d.BlkSize < 512 || d.BlkSize > 4096 || d.BlkSize&(d.BlkSize-1) != 0) {
			issues = append(issues, fmt.Sprintf("%s: blk_size %d must be a power of two in 512..4096 (or 0 for the 512 default)", sec, d.BlkSize))
		}
		if d.Discard {
			if d.Socket != "" {
				issues = append(issues, fmt.Sprintf("%s: discard is not supported on a vhost-user (socket) drive", sec))
			}
			if d.ReadOnly {
				issues = append(issues, fmt.Sprintf("%s: discard requires a writable drive (it is read-only)", sec))
			}
			if d.IOEngine == "Async" {
				issues = append(issues, fmt.Sprintf("%s: discard requires the Sync io_engine", sec))
			}
		}
		if d.IOEngine != "" && !fc.InEnum(fc.DriveIOEngines, d.IOEngine) {
			issues = append(issues, fmt.Sprintf("%s: invalid io_engine %q (Sync|Async)", sec, d.IOEngine))
		}
		if d.CacheType != "" && !fc.InEnum(fc.DriveCacheTypes, d.CacheType) {
			issues = append(issues, fmt.Sprintf("%s: invalid cache_type %q (Unsafe|Writeback)", sec, d.CacheType))
		}
		if d.ImageFormat != "" && !fc.InEnum(fc.DriveImageFormats, d.ImageFormat) {
			issues = append(issues, fmt.Sprintf("%s: invalid image_format %q (Raw|Vmdk)", sec, d.ImageFormat))
		}
		if d.ImageFormat == "Vmdk" && (!d.ReadOnly || d.IOEngine == "Async") {
			issues = append(issues, fmt.Sprintf("%s: image_format Vmdk must be read-only with the Sync io_engine", sec))
		}
		if !validDmbSizeMiB(d.DmbSizeMiB) {
			issues = append(issues, fmt.Sprintf("%s: dmb_size_mib %d must be 0 or an even number 2..256", sec, d.DmbSizeMiB))
		}
		if err := fc.ValidateRateLimiter(sec+" rate_limiter", d.RateLimiter); err != nil {
			issues = append(issues, err.Error())
		}
	}
	pmemIDs := map[string]bool{}
	for i, pm := range s.Pmem {
		sec := fmt.Sprintf("%s pmem %s", where, pm.ID)
		if pm.ID == "" {
			issues = append(issues, fmt.Sprintf("%s pmem[%d]: id is required", where, i))
			continue
		}
		if pmemIDs[fc.SanitizeID(pm.ID)] {
			issues = append(issues, fmt.Sprintf("%s: id %q is duplicated", sec, pm.ID))
		}
		pmemIDs[fc.SanitizeID(pm.ID)] = true
		if pm.RootDev {
			issues = append(issues, fmt.Sprintf("%s: root_device would be a second root device (koto's rootfs drive is always the root); remove root_device", sec))
		}
		if (pm.Path == "") == (pm.Volume == "") {
			issues = append(issues, fmt.Sprintf("%s: exactly one pmem source is required (volume or path_on_host)", sec))
		}
		if err := fc.ValidateRateLimiter(sec+" rate_limiter", pm.RateLimiter); err != nil {
			issues = append(issues, err.Error())
		}
	}
	ptIDs := map[string]bool{}
	for i, pt := range s.Passthrough {
		sec := fmt.Sprintf("%s device-passthrough %s", where, pt.ID)
		if pt.ID == "" {
			issues = append(issues, fmt.Sprintf("%s device-passthrough[%d]: id is required", where, i))
			continue
		}
		if ptIDs[fc.SanitizeID(pt.ID)] {
			issues = append(issues, fmt.Sprintf("%s: id %q is duplicated", sec, pt.ID))
		}
		ptIDs[fc.SanitizeID(pt.ID)] = true
		if pt.PCIAddress == "" {
			issues = append(issues, fmt.Sprintf("%s: sbdf is required (PCI address like 0000:01:00.0)", sec))
		}
		for _, bad := range []struct {
			field string
			set   bool
		}{
			{"type", pt.Type != ""},
			{"host_device", pt.HostDevice != ""},
			{"iommu_group", pt.IOMMUGroup != ""},
			{"msi_vectors", pt.MSIVectors != 0},
			{"bar_size_mib", pt.BarSizeMiB != 0},
		} {
			if bad.set {
				issues = append(issues, fmt.Sprintf("%s: %s is not a Firecracker device-passthrough field (swagger is id+sbdf only); remove %s", sec, bad.field, bad.field))
			}
		}
	}
	return issues
}

// validateCompat is the YAML-side incompatibility matrix, mirroring
// vm.ValidateRecordForBoot (Firecracker v1.19.0 upstream resources.rs
// + nitro_enclave/enclave_builder.rs): enclave vs balloon/pmem/
// memory-hotplug/device-passthrough/huge_pages/track_dirty_pages/
// cpu_template/cpu-config/smt/pcie_hotplug_ports/mem_backend/
// vhost-user socket drive, confidential enclave vs entropy,
// passthrough vs balloon/pmem/virtio-mem, dmb_size_mib only for a
// confidential enclave, cpu_template + cpu-config both set, and
// enclave cpu_ids/numa placement against vcpu_count/mem_size_mib.
func validateCompat(where string, s YMLRunProfile) []string {
	var issues []string
	f := s.Firecracker
	enclaveOn := f != nil && f.Enclave != nil && f.Enclave.Enabled != nil && *f.Enclave.Enabled
	var encCfg fc.EnclaveConfig
	if f != nil && f.Enclave != nil && len(f.Enclave.Config) > 0 {
		raw, err := json.Marshal(f.Enclave.Config)
		if err == nil {
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&encCfg); err != nil {
				issues = append(issues, fmt.Sprintf("%s: enclave.config: %v (swagger EnclaveConfig fields: %s)",
					where, err, strings.Join(enclaveSwaggerKeys, ", ")))
			}
		}
	}
	direct := encCfg.DirectMode
	hasBalloon := f != nil && f.Balloon != nil
	hasHotplug := f != nil && f.MemoryHotplug != nil &&
		(f.MemoryHotplug.TotalSizeMiB != 0 || f.MemoryHotplug.SlotSizeMiB != 0 ||
			f.MemoryHotplug.BlockSizeMiB != 0 || f.MemoryHotplug.RequestedSizeMiB != 0 ||
			(f.MemoryHotplug.Enabled != nil && *f.MemoryHotplug.Enabled))
	hasPmem := len(s.Pmem) > 0
	hasPassthrough := len(s.Passthrough) > 0
	cpuConfigSet := s.CPUConfig != "" || (f != nil && (f.CPUConfig != nil || f.CPUConfigPath != ""))
	template := s.CPUTemplate
	if template != "" && template != "None" && cpuConfigSet {
		issues = append(issues, fmt.Sprintf("%s: cpu_template %q and cpu-config (custom CPU template) are both set; Firecracker applies one — remove cpu_template or cpu-config", where, template))
	}
	if hasPassthrough {
		switch {
		case strings.Contains(s.BootArgs, "pci=off"):
			issues = append(issues, fmt.Sprintf("%s: device-passthrough requires PCI, but boot_args contains pci=off (Firecracker: passthrough devices attached, but PCI disabled); remove pci=off or device-passthrough", where))
		case hasBalloon:
			issues = append(issues, fmt.Sprintf("%s: device-passthrough is not compatible with balloon (Firecracker: passthrough devices are not compatible with memory balloon device); remove one", where))
		case hasPmem:
			issues = append(issues, fmt.Sprintf("%s: device-passthrough is not compatible with pmem (Firecracker: passthrough devices are not compatible with pmem device); remove one", where))
		case hasHotplug:
			issues = append(issues, fmt.Sprintf("%s: device-passthrough is not compatible with memory-hotplug (virtio-mem) (Firecracker: passthrough devices are not compatible with memory hot-plugging device); remove one", where))
		}
	}
	cpus := s.CPUs
	if cpus == 0 {
		cpus = 1
	}
	memMiB := 0
	if s.Memory != "" {
		if n, err := util.ParseMemory(s.Memory); err == nil {
			memMiB = n
		} else if n, aerr := strconv.Atoi(strings.TrimSpace(s.Memory)); aerr == nil {
			memMiB = n // plain number means MiB
		} else if raw, perr := util.ParseSize(s.Memory); perr == nil {
			memMiB = int(raw >> 20)
		}
		// Legacy memory: spelling gets the same arch cap + huge-pages
		// parity as machine-config (which validateFirecracker checks
		// when the official block set the size).
		if f == nil || f.Machine == nil || f.Machine.MemSizeMiB == 0 {
			if cap := util.MaxMemoryMiBForArch(runtime.GOARCH); memMiB > cap {
				issues = append(issues, fmt.Sprintf("%s: mem_size_mib %d must be 16..%d on %s", where, memMiB, cap, runtime.GOARCH))
			}
			if (s.HugePages == "2M" || s.HugePages == "Transparent") && memMiB > 0 && memMiB%2 != 0 {
				issues = append(issues, fmt.Sprintf("%s: huge_pages %s requires even mem_size_mib, got %d", where, s.HugePages, memMiB))
			}
		}
	}
	if enclaveOn {
		switch {
		case hasBalloon:
			issues = append(issues, fmt.Sprintf("%s: enclave is not compatible with balloon (no Nitro Enclave transport for balloon); remove balloon or enclave", where))
		case hasPmem:
			issues = append(issues, fmt.Sprintf("%s: enclave is not compatible with pmem (no Nitro Enclave transport for pmem); remove pmem or enclave", where))
		case hasHotplug:
			issues = append(issues, fmt.Sprintf("%s: enclave is not compatible with memory-hotplug (virtio-mem) (no Nitro Enclave transport for memory hotplug); remove memory-hotplug or enclave", where))
		case hasPassthrough:
			issues = append(issues, fmt.Sprintf("%s: enclave is not compatible with device-passthrough (Firecracker: passthrough devices are not compatible with Enclave mode); remove device-passthrough or enclave", where))
		case s.HugePages != "" && s.HugePages != "None":
			issues = append(issues, fmt.Sprintf("%s: enclave is not compatible with huge_pages %q (A Nitro Enclave does not support huge_pages); set huge_pages: None or remove enclave", where, s.HugePages))
		case s.TrackDirtyPages:
			issues = append(issues, fmt.Sprintf("%s: enclave is not compatible with track_dirty_pages (A Nitro Enclave does not support track_dirty_pages); remove track_dirty_pages or enclave", where))
		case template != "" && template != "None":
			issues = append(issues, fmt.Sprintf("%s: enclave is not compatible with cpu_template %q (A Nitro Enclave does not support cpu_template); remove cpu_template or enclave", where, template))
		case cpuConfigSet:
			issues = append(issues, fmt.Sprintf("%s: enclave is not compatible with cpu-config (custom CPU template; A Nitro Enclave does not support cpu_template via PUT /cpu-config); remove cpu-config or enclave", where))
		case s.SMT:
			issues = append(issues, fmt.Sprintf("%s: enclave is not compatible with smt (A Nitro Enclave does not support smt); remove smt or enclave", where))
		case s.PCIeHotplugPorts != 0:
			issues = append(issues, fmt.Sprintf("%s: enclave is not compatible with pcie_hotplug_ports %d (A Nitro Enclave does not support pcie_hotplug_ports); set pcie_hotplug_ports: 0 or remove enclave", where, s.PCIeHotplugPorts))
		case f.Machine != nil && f.Machine.MemBackendType != "":
			issues = append(issues, fmt.Sprintf("%s: enclave is not compatible with mem_backend %q (A Nitro Enclave does not support mem_backend); remove mem_backend or enclave", where, f.Machine.MemBackendType))
		case memMiB > 0 && memMiB%2 != 0:
			issues = append(issues, fmt.Sprintf("%s: enclave requires even mem_size_mib (enclave RAM is donated in 2MiB regions), got %d", where, memMiB))
		}
		for _, d := range s.Drives {
			if d.Socket != "" {
				issues = append(issues, fmt.Sprintf("%s: enclave is not compatible with vhost-user (socket) drive %q (no Nitro Enclave transport for vhost-user block); remove the socket drive or enclave", where, d.ID))
			}
		}
		entropyOn := f.Entropy != nil && (f.Entropy.Enabled == nil || *f.Entropy.Enabled)
		if !direct && entropyOn {
			issues = append(issues, fmt.Sprintf("%s: enclave confidential mode is not compatible with entropy (virtio-rng is disallowed in a confidential sandbox); remove entropy or use enclave direct_mode: true", where))
		}
		issues = append(issues, validateEnclavePlacementYAML(where, encCfg, cpus, memMiB)...)
	}
	// dmb_size_mib only for a confidential enclave (not KVM, not direct).
	if !(enclaveOn && !direct) {
		mode := "without enclave (KVM)"
		if enclaveOn {
			mode = "in enclave direct_mode (no DMB is used)"
		}
		type dmbField struct {
			what string
			n    int
		}
		var fields []dmbField
		for _, d := range s.Drives {
			fields = append(fields, dmbField{"drive " + d.ID, d.DmbSizeMiB})
		}
		if f != nil {
			if f.NetworkInterface != nil {
				fields = append(fields, dmbField{"network-interface eth0", f.NetworkInterface.DmbSizeMiB})
			}
			for _, ni := range f.NetworkInterfaces {
				fields = append(fields, dmbField{"network-interface " + ni.IfaceID, ni.DmbSizeMiB})
			}
			if f.Vsock != nil && (f.Vsock.Disabled == nil || !*f.Vsock.Disabled) {
				fields = append(fields, dmbField{"vsock", f.Vsock.DmbSizeMiB})
			}
		}
		seen := map[string]bool{}
		for _, fld := range fields {
			if fld.n != 0 && !seen[fld.what] {
				seen[fld.what] = true
				issues = append(issues, fmt.Sprintf("%s: %s dmb_size_mib %d cannot be set %s; dmb_size_mib is only for confidential enclaves (remove it, or enable enclave without direct_mode)", where, fld.what, fld.n, mode))
			}
		}
	}
	return issues
}

// validateEnclavePlacementYAML mirrors vm.validateEnclavePlacement
// for the YAML validator (cpu_ids count, numa sums/uniqueness).
func validateEnclavePlacementYAML(where string, cfg fc.EnclaveConfig, cpus, memMiB int) []string {
	var issues []string
	if len(cfg.CPUIDs) > 0 {
		if len(cfg.CPUIDs) > 1024 {
			issues = append(issues, fmt.Sprintf("%s: enclave cpu_ids has %d entries, must be 1..1024", where, len(cfg.CPUIDs)))
		}
		if len(cfg.CPUIDs) != cpus {
			issues = append(issues, fmt.Sprintf("%s: enclave cpu_ids count %d must equal vcpu_count %d", where, len(cfg.CPUIDs), cpus))
		}
		seen := map[int]bool{}
		for _, id := range cfg.CPUIDs {
			if id < 0 {
				issues = append(issues, fmt.Sprintf("%s: enclave cpu_ids entry %d must be >= 0", where, id))
			}
			if seen[id] {
				issues = append(issues, fmt.Sprintf("%s: enclave cpu_ids lists %d twice", where, id))
			}
			seen[id] = true
		}
	}
	if len(cfg.NumaNodes) > 0 {
		if len(cfg.NumaNodes) > 1024 {
			issues = append(issues, fmt.Sprintf("%s: enclave numa_nodes has %d entries, must be 1..1024", where, len(cfg.NumaNodes)))
		}
		nodes := append([]fc.EnclaveNumaNode(nil), cfg.NumaNodes...)
		sort.Slice(nodes, func(i, j int) bool { return nodes[i].ParentNuma < nodes[j].ParentNuma })
		seen := map[int]bool{}
		vcpuSum, memSum := 0, 0
		for i, n := range nodes {
			if n.ParentNuma < 0 || n.ParentNuma > 4096 {
				issues = append(issues, fmt.Sprintf("%s: enclave numa_nodes[%d] parent_numa %d must be 0..4096", where, i, n.ParentNuma))
			}
			if seen[n.ParentNuma] {
				issues = append(issues, fmt.Sprintf("%s: enclave numa_nodes parent_numa %d is duplicated", where, n.ParentNuma))
			}
			seen[n.ParentNuma] = true
			if n.VcpuCount < 1 || n.VcpuCount > 1024 {
				issues = append(issues, fmt.Sprintf("%s: enclave numa_nodes[%d] vcpu_count %d must be 1..1024", where, i, n.VcpuCount))
			}
			if n.MemSizeMiB < 1 {
				issues = append(issues, fmt.Sprintf("%s: enclave numa_nodes[%d] mem_size_mib %d must be >= 1", where, i, n.MemSizeMiB))
			}
			if i < len(nodes)-1 && n.MemSizeMiB%128 != 0 {
				issues = append(issues, fmt.Sprintf("%s: enclave numa_nodes[%d] mem_size_mib %d must be a multiple of 128 (every node except the last, sorted by parent_numa)", where, i, n.MemSizeMiB))
			}
			vcpuSum += n.VcpuCount
			memSum += n.MemSizeMiB
		}
		if vcpuSum != cpus {
			issues = append(issues, fmt.Sprintf("%s: enclave numa_nodes vcpu_count total %d must equal vcpu_count %d", where, vcpuSum, cpus))
		}
		if memMiB > 0 && memSum != memMiB {
			issues = append(issues, fmt.Sprintf("%s: enclave numa_nodes mem_size_mib total %d must equal mem_size_mib %d", where, memSum, memMiB))
		}
	}
	return issues
}

// validateJailer checks a parsed jailer block (top-level jailer:,
// services.<name>.jailer, firecracker.jailer after folding):
// uid/gid never root, paths absolute, extra_args allowlisted.
func validateJailer(where string, j *YMLJailer) []string {
	if j == nil {
		return nil
	}
	var issues []string
	if j.UIDSet && !j.UIDAuto && j.UID <= 0 {
		issues = append(issues, fmt.Sprintf("%s: jailer.uid %d must be a nonzero uid or auto (jailer never runs Firecracker as root)", where, j.UID))
	}
	if j.GIDSet && j.GID <= 0 {
		issues = append(issues, fmt.Sprintf("%s: jailer.gid %d must be nonzero (jailer never runs Firecracker as root)", where, j.GID))
	}
	for _, pf := range []struct{ name, path string }{
		{"exec_file", j.ExecFile}, {"chroot_base_dir", j.ChrootDir},
	} {
		if pf.path != "" && !filepath.IsAbs(pf.path) {
			issues = append(issues, fmt.Sprintf("%s: jailer.%s %q must be an absolute path", where, pf.name, pf.path))
		}
	}
	if j.NetNS != "" && strings.Contains(j.NetNS, "/") && !filepath.IsAbs(j.NetNS) {
		issues = append(issues, fmt.Sprintf("%s: jailer.netns %q must be an absolute path (e.g. /var/run/netns/<name>) or a bare netns name", where, j.NetNS))
	}
	if j.CgroupVersion != "" && j.CgroupVersion != "1" && j.CgroupVersion != "2" {
		issues = append(issues, fmt.Sprintf("%s: jailer.cgroup_version %q must be 1|2", where, j.CgroupVersion))
	}
	if j.NoFile < 0 {
		issues = append(issues, fmt.Sprintf("%s: jailer.resource_limits.nofile %d must be >= 0", where, j.NoFile))
	}
	if err := jailer.ValidateExtraArgs(j.ExtraArgs); err != nil {
		issues = append(issues, fmt.Sprintf("%s: %v", where, err))
	}
	return issues
}

// validateFirecracker checks folded firecracker:/legacy-block values
// that have a closed value set. Sizes/ranges Firecracker itself
// enforces at boot are left to it; typos in enums are caught here.
func validateFirecracker(where string, f *YMLFirecracker) []string {
	if f == nil {
		return nil
	}
	var issues []string
	memMiB := 0
	if f.Machine != nil {
		memMiB = f.Machine.MemSizeMiB
		if f.Machine.VcpuCount < 0 || f.Machine.VcpuCount > 64 {
			issues = append(issues, fmt.Sprintf("%s: firecracker.machine_config.vcpu_count %d must be 1..64", where, f.Machine.VcpuCount))
		}
		if memCap := util.MaxMemoryMiBForArch(runtime.GOARCH); f.Machine.MemSizeMiB != 0 &&
			(f.Machine.MemSizeMiB < 16 || f.Machine.MemSizeMiB > memCap) {
			issues = append(issues, fmt.Sprintf("%s: firecracker.machine_config.mem_size_mib %d must be 16..%d on %s", where, f.Machine.MemSizeMiB, memCap, runtime.GOARCH))
		}
		if f.Machine.SMT != nil && *f.Machine.SMT && f.Machine.VcpuCount > 1 && f.Machine.VcpuCount%2 != 0 {
			issues = append(issues, fmt.Sprintf("%s: firecracker.machine_config.smt requires vcpu_count 1 or even, got %d", where, f.Machine.VcpuCount))
		}
		if (f.Machine.HugePages == "2M" || f.Machine.HugePages == "Transparent") && memMiB > 0 && memMiB%2 != 0 {
			issues = append(issues, fmt.Sprintf("%s: firecracker.machine_config.huge_pages %s requires even mem_size_mib, got %d", where, f.Machine.HugePages, memMiB))
		}
		if f.Machine.CPUTemplate != "" && !fc.IsValidCPUTemplate(f.Machine.CPUTemplate) {
			issues = append(issues, fmt.Sprintf("%s: firecracker.machine_config.cpu_template %q must be None|C3|T2|T2S|T2CL|T2A (x86_64) or None|V1N1 (aarch64)", where, f.Machine.CPUTemplate))
		}
		if f.Machine.PCIeHotplugPorts != nil && (*f.Machine.PCIeHotplugPorts < 0 || *f.Machine.PCIeHotplugPorts > 31) {
			issues = append(issues, fmt.Sprintf("%s: firecracker.machine_config.pcie_hotplug_ports %d must be 0..31", where, *f.Machine.PCIeHotplugPorts))
		}
		if f.Machine.HugePages != "" && !fc.IsValidHugePages(f.Machine.HugePages) {
			issues = append(issues, fmt.Sprintf("%s: firecracker.machine_config.huge_pages %q must be None|Transparent|2M", where, f.Machine.HugePages))
		}
		if f.Machine.MemBackendType != "" && f.Machine.MemBackendType != "SharedMemfd" {
			issues = append(issues, fmt.Sprintf("%s: firecracker.machine_config.mem_backend.backend_type %q must be SharedMemfd (File/Uffd are snapshot-load only)", where, f.Machine.MemBackendType))
		}
	}
	if f.Balloon != nil {
		if f.Balloon.AmountMiB == nil {
			issues = append(issues, fmt.Sprintf("%s: firecracker.balloon.amount_mib is required when balloon is present (swagger Balloon.amount_mib); give amount_mib or remove balloon", where))
		}
		if f.Balloon.AmountMiB != nil && *f.Balloon.AmountMiB < 0 {
			issues = append(issues, fmt.Sprintf("%s: firecracker.balloon.amount_mib %d must be >= 0", where, *f.Balloon.AmountMiB))
		}
		if f.Balloon.AmountMiB != nil && memMiB > 0 && *f.Balloon.AmountMiB > memMiB {
			issues = append(issues, fmt.Sprintf("%s: firecracker.balloon.amount_mib %d exceeds mem_size_mib %d", where, *f.Balloon.AmountMiB, memMiB))
		}
		if f.Balloon.StatsPollingIntervalS != nil &&
			(*f.Balloon.StatsPollingIntervalS < 0 || *f.Balloon.StatsPollingIntervalS > 65535) {
			issues = append(issues, fmt.Sprintf("%s: firecracker.balloon.stats_polling_interval_s %d must be 0..65535", where, *f.Balloon.StatsPollingIntervalS))
		}
	}
	if f.Entropy != nil && f.Entropy.Enabled != nil && !*f.Entropy.Enabled && f.Entropy.RateLimiter != nil {
		issues = append(issues, fmt.Sprintf("%s: firecracker.entropy.rate_limiter is set but entropy.enabled is false; the limiter would never apply — remove rate_limiter or enable entropy", where))
	}
	if h := f.MemoryHotplug; h != nil && (h.TotalSizeMiB != 0 || h.SlotSizeMiB != 0 || h.BlockSizeMiB != 0 || h.RequestedSizeMiB != 0 || (h.Enabled != nil && *h.Enabled)) {
		// Same bounds as vm.ValidateRecordForBoot; zero slot/block
		// mean the Firecracker defaults (128 / 2).
		slot, block := h.SlotSizeMiB, h.BlockSizeMiB
		if slot == 0 {
			slot = 128
		}
		if block == 0 {
			block = 2
		}
		switch {
		case h.TotalSizeMiB <= 0:
			issues = append(issues, fmt.Sprintf("%s: firecracker.memory_hotplug.total_size_mib %d must be > 0", where, h.TotalSizeMiB))
		case h.SlotSizeMiB < 0 || (h.SlotSizeMiB != 0 && h.SlotSizeMiB < 128):
			issues = append(issues, fmt.Sprintf("%s: firecracker.memory_hotplug.slot_size_mib %d must be >= 128 (or 0 for the 128 default)", where, h.SlotSizeMiB))
		case h.BlockSizeMiB < 0 || h.BlockSizeMiB == 1:
			issues = append(issues, fmt.Sprintf("%s: firecracker.memory_hotplug.block_size_mib %d must be >= 2 (or 0 for the 2 default)", where, h.BlockSizeMiB))
		case h.BlockSizeMiB > 0 && h.BlockSizeMiB&(h.BlockSizeMiB-1) != 0:
			issues = append(issues, fmt.Sprintf("%s: firecracker.memory_hotplug.block_size_mib %d must be a power of 2 (Firecracker virtio-mem)", where, h.BlockSizeMiB))
		case slot%block != 0:
			issues = append(issues, fmt.Sprintf("%s: firecracker.memory_hotplug.slot_size_mib %d must be a multiple of block_size_mib %d", where, slot, block))
		case h.TotalSizeMiB%slot != 0:
			issues = append(issues, fmt.Sprintf("%s: firecracker.memory_hotplug.total_size_mib %d must be a multiple of slot_size_mib %d", where, h.TotalSizeMiB, slot))
		case h.RequestedSizeMiB < 0 || h.RequestedSizeMiB > h.TotalSizeMiB:
			issues = append(issues, fmt.Sprintf("%s: firecracker.memory_hotplug.requested_size_mib %d must be 0..total_size_mib (%d)", where, h.RequestedSizeMiB, h.TotalSizeMiB))
		case h.RequestedSizeMiB%block != 0:
			issues = append(issues, fmt.Sprintf("%s: firecracker.memory_hotplug.requested_size_mib %d must be a multiple of block_size_mib %d", where, h.RequestedSizeMiB, block))
		}
	}
	if f.MMDS != nil {
		if f.MMDS.Version != "" && !fc.InEnum(fc.MmdsVersions, f.MMDS.Version) {
			issues = append(issues, fmt.Sprintf("%s: firecracker.mmds.version %q must be V1|V2", where, f.MMDS.Version))
		}
		if f.MMDS.IPv4Address != "" {
			ip4 := net.ParseIP(f.MMDS.IPv4Address).To4()
			if ip4 == nil || ip4[0] != 169 || ip4[1] != 254 ||
				(ip4[2] == 0 && ip4[3] == 0) || (ip4[2] == 255 && ip4[3] == 255) {
				issues = append(issues, fmt.Sprintf("%s: firecracker.mmds.ipv4_address %q must be a link-local 169.254.0.0/16 address (default 169.254.169.254)", where, f.MMDS.IPv4Address))
			}
		}
		declared := map[string]bool{"eth0": true}
		for _, ni := range f.NetworkInterfaces {
			declared[fc.SanitizeID(ni.IfaceID)] = true
		}
		seenRef := map[string]bool{}
		for _, rawID := range f.MMDS.NetworkInterfaces {
			id := fc.SanitizeID(rawID)
			if seenRef[id] {
				issues = append(issues, fmt.Sprintf("%s: firecracker.mmds.network_interfaces lists %q twice", where, rawID))
			}
			seenRef[id] = true
			if !declared[id] {
				issues = append(issues, fmt.Sprintf("%s: firecracker.mmds.network_interfaces %q is not a declared interface (eth0 or a firecracker.network-interfaces[] iface_id)", where, rawID))
			}
		}
	}
	if f.Vsock != nil {
		if f.Vsock.GuestCID != 0 && (f.Vsock.GuestCID < 3 || int64(f.Vsock.GuestCID) > 4294967295) {
			issues = append(issues, fmt.Sprintf("%s: firecracker.vsock.guest_cid %d must be 3..4294967295", where, f.Vsock.GuestCID))
		}
		// vsock_id sanitized like every device id (api-vsock ->
		// api_vsock) when the record is saved.
		if !validDmbSizeMiB(f.Vsock.DmbSizeMiB) {
			issues = append(issues, fmt.Sprintf("%s: firecracker.vsock.dmb_size_mib %d must be 0 or an even number 2..256", where, f.Vsock.DmbSizeMiB))
		}
	}
	if f.CPUConfig != nil {
		issues = append(issues, validateCpuConfigRegisters(where+": firecracker.cpu_config", f.CPUConfig)...)
	}
	validateNetIface := func(sec string, ni YMLFCNetIface) {
		if ni.MTU != 0 && (ni.MTU < 68 || ni.MTU > 65535) {
			issues = append(issues, fmt.Sprintf("%s: %s.mtu %d must be 0 or 68..65535", where, sec, ni.MTU))
		}
		if !validDmbSizeMiB(ni.DmbSizeMiB) {
			issues = append(issues, fmt.Sprintf("%s: %s.dmb_size_mib %d must be 0 or an even number 2..256", where, sec, ni.DmbSizeMiB))
		}
		if ni.GuestMAC != "" && !validMAC(ni.GuestMAC) {
			issues = append(issues, fmt.Sprintf("%s: %s.guest_mac %q is not a MAC address", where, sec, ni.GuestMAC))
		} else if ni.GuestMAC != "" && !unicastMAC(ni.GuestMAC) {
			issues = append(issues, fmt.Sprintf("%s: %s.guest_mac %q is a multicast/broadcast/zero MAC; guest_mac must be unicast", where, sec, ni.GuestMAC))
		}
		// iface_id sanitized like every device id (net-1 -> net_1).
		if ni.HostDevName != "" && !validHostDevName(ni.HostDevName) {
			issues = append(issues, fmt.Sprintf("%s: %s.host_dev_name %q must be a host interface name (1..15 chars, no / or whitespace)", where, sec, ni.HostDevName))
		}
	}
	if f.NetworkInterface != nil {
		ni := *f.NetworkInterface
		if ni.IfaceID != "" && ni.IfaceID != "eth0" {
			issues = append(issues, fmt.Sprintf("%s: firecracker.network_interface.iface_id %q must be eth0 (the singular block is the primary interface; use firecracker.network-interfaces[] for extra interfaces)", where, ni.IfaceID))
		}
		validateNetIface("firecracker.network_interface", ni)
	}
	seenIface := map[string]bool{}
	for i, ni := range f.NetworkInterfaces {
		sec := fmt.Sprintf("firecracker.network-interfaces[%d]", i)
		validateNetIface(sec, ni)
		if ni.IfaceID == "" {
			issues = append(issues, fmt.Sprintf("%s: %s.iface_id is required (swagger NetworkInterface.iface_id)", where, sec))
			continue
		}
		if seenIface[fc.SanitizeID(ni.IfaceID)] {
			issues = append(issues, fmt.Sprintf("%s: %s.iface_id %q is duplicated", where, sec, ni.IfaceID))
		}
		seenIface[fc.SanitizeID(ni.IfaceID)] = true
		if fc.SanitizeID(ni.IfaceID) != "eth0" && ni.HostDevName == "" {
			issues = append(issues, fmt.Sprintf("%s: %s.host_dev_name is required for extra interface %q (koto owns only the eth0 TAP; extra interfaces attach to a user-managed host TAP)", where, sec, ni.IfaceID))
		}
	}
	if f.Logger != nil && f.Logger.Level != "" {
		if _, err := fc.NormalizeLogLevel(f.Logger.Level); err != nil {
			issues = append(issues, fmt.Sprintf("%s: firecracker.logger.level %q must be Error|Warning|Info|Debug|Trace|Off (case-insensitive)", where, f.Logger.Level))
		}
	}
	if f.Seccomp != nil && f.Seccomp.Mode != "" {
		switch strings.ToLower(f.Seccomp.Mode) {
		case "advanced", "basic", "off":
		default:
			issues = append(issues, fmt.Sprintf("%s: firecracker.seccomp.mode %q must be advanced|basic|off (use filter_path for a custom filter)", where, f.Seccomp.Mode))
		}
	}
	if f.Process != nil {
		pr := f.Process
		if pr.APISock != "" && !filepath.IsAbs(pr.APISock) {
			issues = append(issues, fmt.Sprintf("%s: firecracker.api_sock %q must be an absolute path", where, pr.APISock))
		}
		if pr.Level != "" {
			if _, err := fc.NormalizeLogLevel(pr.Level); err != nil {
				issues = append(issues, fmt.Sprintf("%s: firecracker.level %q must be Error|Warning|Info|Debug|Trace|Off", where, pr.Level))
			}
			if pr.LogPath == "" {
				issues = append(issues, fmt.Sprintf("%s: firecracker.level requires firecracker.log_path (--level only configures the logger with --log-path)", where))
			}
		}
		if pr.NoAPI != nil && *pr.NoAPI {
			if pr.ConfigFile == "" {
				issues = append(issues, fmt.Sprintf("%s: firecracker.no_api requires firecracker.config_file", where))
			}
			if pr.APISock != "" {
				issues = append(issues, fmt.Sprintf("%s: firecracker.api_sock cannot be combined with firecracker.no_api", where))
			}
		}
		if pr.LogPath != "" && pr.LogPath == pr.MetricsPath {
			issues = append(issues, fmt.Sprintf("%s: firecracker.log_path and firecracker.metrics_path must be different files", where))
		}
	}
	return issues
}

// validDmbSizeMiB checks swagger DmbSizeMib: unset (0) or an even
// number in 2..256.
func validDmbSizeMiB(n int) bool {
	return n == 0 || (n >= 2 && n <= 256 && n%2 == 0)
}

// validHostDevName checks a host interface (TAP) name: Linux
// IFNAMSIZ is 16 including the NUL, so at most 15 chars, and no
// slash or whitespace.
func validHostDevName(s string) bool {
	if s == "" || len(s) > 15 {
		return false
	}
	for _, c := range s {
		if c == '/' || c == ' ' || c == '\t' {
			return false
		}
	}
	return true
}

// validateCpuConfigRegisters checks the swagger register enum on a
// parsed cpu_config (the raw-map check in checkCpuConfig covers
// YAML; this covers cpu_templates: after the JSON round-trip).
func validateCpuConfigRegisters(where string, cfg *fc.CpuConfig) []string {
	if cfg == nil {
		return nil
	}
	var issues []string
	for i, leaf := range cfg.CpuidModifiers {
		for j, mod := range leaf.Modifiers {
			if mod.Register != "" && !fc.IsValidCpuidRegister(mod.Register) {
				issues = append(issues, fmt.Sprintf(
					"%s.cpuid_modifiers[%d].modifiers[%d].register %q must be eax|ebx|ecx|edx",
					where, i, j, mod.Register))
			}
		}
	}
	return issues
}

// unicastMAC reports whether a valid colon-hex MAC is unicast
// (multicast bit clear) and non-zero.
func unicastMAC(s string) bool {
	if strings.EqualFold(s, "00:00:00:00:00:00") {
		return false
	}
	n, err := strconv.ParseUint(s[:2], 16, 8)
	return err == nil && n&1 == 0
}

func validMAC(s string) bool {
	parts := strings.Split(s, ":")
	if len(parts) != 6 {
		return false
	}
	for _, p := range parts {
		if len(p) != 2 {
			return false
		}
		for _, c := range p {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return false
			}
		}
	}
	return true
}

func strMap(m map[string]any) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = yamlx.Str(v)
	}
	return out
}

func parseCmdOrString(v any) []string {
	switch t := v.(type) {
	case string:
		if strings.TrimSpace(t) == "" {
			return nil
		}
		return strings.Fields(t)
	default:
		return yamlx.StrList(v)
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func firstNonEmptySlice(vals ...[]string) []string {
	for _, v := range vals {
		if len(v) > 0 {
			return v
		}
	}
	return nil
}

// firstSetInt returns the first explicitly-set integer, preserving
// negative and zero values so validation can reject them instead of
// the parser silently dropping e.g. pcie_hotplug_ports: -1.
func firstSetInt(vals ...any) int {
	for _, v := range vals {
		if n, ok := yamlx.IntOk(v); ok {
			return n
		}
	}
	return 0
}

func firstPositive(vals ...int) int {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}

// ApplyYMLRuntime copies the runtime settings from firecracker.yml onto an image config.
func ApplyYMLRuntime(ic *ImageConfig, y *KotoYML) {
	if y == nil {
		return
	}
	if len(y.Command) > 0 {
		ic.Cmd = y.Command
	}
	if len(y.Entrypoint) > 0 {
		ic.Entrypoint = y.Entrypoint
	}
	if y.User != "" {
		ic.User = y.User
	}
	if y.WorkingDir != "" {
		ic.WorkingDir = y.WorkingDir
	}
	if y.StopSignal != "" {
		ic.StopSignal = y.StopSignal
	}
	if len(y.Expose) > 0 {
		ic.Exposed = y.Expose
	}
	keys := make([]string, 0, len(y.Environment))
	for k := range y.Environment {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ic.Env = append(ic.Env, k+"="+y.Environment[k])
	}
}

// parseHealthcheck accepts a string command or a map
// {test, interval, timeout, retries, start_period} and returns the
// canonical stored form.
func parseHealthcheck(v any) string {
	if s := yamlx.Str(v); s != "" {
		return s
	}
	hm := yamlx.Map(v)
	if len(hm) == 0 {
		return ""
	}
	var parts []string
	for _, k := range []string{"interval", "timeout", "start_period"} {
		if val := yamlx.Str(hm[k]); val != "" {
			parts = append(parts, "--"+strings.ReplaceAll(k, "_", "-")+"="+val)
		}
	}
	if r := yamlx.Str(hm["retries"]); r != "" {
		parts = append(parts, "--retries="+r)
	}
	test := parseCmdOrString(hm["test"])
	if len(test) > 0 {
		parts = append(parts, "CMD "+strings.Join(test, " "))
	}
	return strings.Join(parts, " ")
}

// SubstituteBuildArgs replaces ${VAR} and $VAR for declared args
// only; undeclared $VAR (shell vars in run:) is left untouched.
func SubstituteBuildArgs(s string, args map[string]string) string {
	for k, v := range args {
		s = strings.ReplaceAll(s, "${"+k+"}", v)
		s = strings.ReplaceAll(s, "$"+k, v)
	}
	return s
}

// absPathsOnly keeps absolute guest-path volume declarations;
// "name:/path" mount strings are run config, not declarations.
func absPathsOnly(in []string) []string {
	var out []string
	for _, v := range in {
		if strings.HasPrefix(v, "/") {
			out = append(out, v)
		}
	}
	return out
}
