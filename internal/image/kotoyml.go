package image

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/yamlx"
)

// YMLVolume is one entry under volumes: in koto.yml.
type YMLVolume struct {
	Name, Mount, Size, Seed, Format string
	Label, MkfsOpts                 string
	ReadOnly                        bool
}

// YMLNetwork describes a network under networks: in koto.yml (koto: 1).
type YMLNetwork struct {
	Name             string
	Driver           string // nat|isolated|bridged
	Bridge           string
	Subnet           string
	Gateway          string
	IPv6CIDR         string
	MTU              int
	DNS              []string
	IsolateLocalhost *bool
	Outbound         string // nat|none|restricted
	OutboundAllow    []string
	OutboundDeny     []string
	Inbound          string // deny|allow
	InboundAllow     []string
	NetworkingMode   string
	NetworkingErr    string
	Labels           map[string]string
}

// YMLCopy describes a host-to-guest file copy step inside koto.yml images.
type YMLCopy struct {
	Src string
	Dst string
}

// YMLJailer describes Firecracker jailer & sandbox parameters inside koto.yml.
type YMLJailer struct {
	Enabled   bool
	UID       int
	GID       int
	ChrootDir string
	NetNS     string
	PIDNS     bool
	CgroupCPU string
	CgroupMem string
}

// YMLImage describes a YAML-native microVM image recipe under images: or top-level in koto.yml.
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
	Cmd            []string
	Entrypoint     []string
	User           string
	Workdir        string
	StopSignal     string
	Strip          []string
	Keep           []string
	UsesDockerfile bool
	// Per-image baked firewall (images.<name>.firewall): each agent
	// type carries its own allowlist, even in a multi-image file.
	Profile        string
	Egress         string
	AllowOut       []string
	AllowIn        []string
	HasFirewall    bool
	NetworkingMode string
	NetworkingErr  string
}

// YMLKernel describes a kernel under kernels: in koto.yml (koto: 1).
type YMLKernel struct {
	Name, Path, URL, Version, Arch, SHA256 string
	Default                                bool
}

// YMLDrive describes an extra block drive on a service.
type YMLDrive struct {
	ID, Volume, Path, Mount, IOEngine, CacheType, ImageFormat, PartUUID string
	ReadOnly, Discard                                                   bool
	NumQueues, BlkSize, DmbSizeMiB                                      int
}

// YMLService describes a service/VM under services: or top-level runtime defaults in koto.yml.
type YMLService struct {
	Name             string
	Image            string
	Kernel           string
	BuildContext     string
	Command          []string
	Entrypoint       []string
	User             string
	WorkingDir       string
	StopSignal       string
	StopTimeout      int
	Hostname         string
	Env              map[string]string
	EnvFile          []string
	Ports            []string
	Volumes          []string
	Tmpfs            []string
	Networks         []string
	DNS              []string
	IP               string
	DependsOn        []string
	Restart          string
	AutoRemove       bool
	Protected        bool
	Locked           bool
	Labels           map[string]string
	Annotations      map[string]string
	CPUs             int
	Memory           string
	SMT              bool
	CPUTemplate      string
	CPUConfig        string // path to cpu-config.json OR key in CustomCPUTemplates
	HugePages        string
	TrackDirtyPages  bool
	PCIeHotplugPorts int
	BootArgs         string
	InitPath         string
	Initrd           string
	BalloonTarget    string
	MemHotplugTotal  string
	EntropyEnabled   bool
	MMDSVersion      string
	MMDSDisableHost  bool
	EnclaveEnabled   bool
	Jailer           *YMLJailer
	Seccomp          string // advanced|basic|off|FILE
	Egress           string // nat|none|restricted (empty = deny-default)
	EgressAllow      []string
	EgressDeny       []string
	InboundAllow     []string
	NetworkingMode   string
	NetworkingErr    string
	Profile          string // e.g. ai-agent
	Replicas         int    // replicas: N -> name-001..name-NNN (0/1 = single VM)
	TTL              string // e.g. 30m, 2h (supervisor kills VM after)
	IsolateLocalhost *bool
	Drives           []YMLDrive
	Pmem             []struct {
		ID, Path          string
		ReadOnly, RootDev bool
	}
	Passthrough []struct {
		ID, Type, HostDevice, PCIAddress, IOMMUGroup string
		MSIVectors, BarSizeMiB                       int
	}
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
	Volumes            []YMLVolume
	VolumeMounts       []string // simple top-level mounts ("workspace:/workspace")
	Networks           []YMLNetwork
	Kernels            []YMLKernel
	Images             []YMLImage
	Services           []YMLService
	CustomCPUTemplates map[string]fc.CpuConfig
	Defaults           map[string]any
	DefaultRun         YMLService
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
	Tmpfs              []string
	Restart            string
	NetworkName        string
	Ports              []string
	UsesDockerfile     bool
	Unused             []string
}

// LoadKotoYML reads, parses, and validates a koto.yml file (Simple Docker-like YAML or Full koto: 1).
func LoadKotoYML(path string) (*KotoYML, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errs.Fail(errs.ExitUsage, "cannot read %s: %v", path, err)
	}
	m, err := yamlx.Parse(data)
	if err != nil {
		return nil, err
	}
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
			b, err := json.Marshal(cfgMap)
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
	y.Ports = yamlx.StrList(netCfg["ports"])
	if len(y.Ports) == 0 {
		y.Ports = yamlx.StrList(m["ports"])
	}
	y.Tmpfs = yamlx.StrList(m["tmpfs"])

	// Volumes: either string mounts / legacy list OR koto: 1 named volume map
	switch vols := m["volumes"].(type) {
	case []any:
		for _, item := range vols {
			if s, ok := item.(string); ok {
				y.VolumeMounts = append(y.VolumeMounts, s)
				continue
			}
			vm := yamlx.Map(item)
			y.Volumes = append(y.Volumes, YMLVolume{
				Name: yamlx.Str(vm["name"]), Mount: yamlx.Str(vm["mount"]),
				Size: yamlx.Str(vm["size"]), Seed: yamlx.Str(vm["seed"]),
				Format: yamlx.Str(vm["format"]), Label: yamlx.Str(vm["label"]),
				MkfsOpts: yamlx.Str(vm["mkfs_opts"]), ReadOnly: yamlx.Bool(vm["read_only"]),
			})
			if yv := yamlx.Str(vm["name"]); yv != "" && yamlx.Str(vm["mount"]) != "" {
				mountSpec := yv + ":" + yamlx.Str(vm["mount"])
				if yamlx.Bool(vm["read_only"]) {
					mountSpec += ":ro"
				}
				y.VolumeMounts = append(y.VolumeMounts, mountSpec)
			}
		}
	case map[string]any:
		for name, raw := range vols {
			vm := yamlx.Map(raw)
			y.Volumes = append(y.Volumes, YMLVolume{
				Name:     name,
				Size:     yamlx.Str(vm["size"]),
				Format:   yamlx.Str(vm["format"]),
				Label:    yamlx.Str(vm["label"]),
				MkfsOpts: yamlx.Str(vm["mkfs_opts"]),
				Seed:     yamlx.Str(vm["seed"]),
				ReadOnly: yamlx.Bool(vm["read_only"]),
			})
		}
		sort.Slice(y.Volumes, func(i, j int) bool { return y.Volumes[i].Name < y.Volumes[j].Name })
	}

	// koto: 1 networks map
	for name, raw := range yamlx.Map(m["networks"]) {
		nm := yamlx.Map(raw)
		netRec := YMLNetwork{
			Name:          name,
			Driver:        yamlx.Str(nm["driver"]),
			Bridge:        yamlx.Str(nm["bridge"]),
			Subnet:        yamlx.Str(nm["subnet"]),
			Gateway:       yamlx.Str(nm["gateway"]),
			IPv6CIDR:      yamlx.Str(nm["ipv6_cidr"]),
			MTU:           yamlx.Int(nm["mtu"]),
			DNS:           yamlx.StrList(nm["dns"]),
			Outbound:      firstNonEmpty(yamlx.Str(nm["outbound"]), yamlx.Str(nm["egress"])),
			OutboundAllow: firstNonEmptySlice(yamlx.StrList(nm["outbound_allow"]), yamlx.StrList(nm["egress_allow"])),
			OutboundDeny:  firstNonEmptySlice(yamlx.StrList(nm["outbound_deny"]), yamlx.StrList(nm["egress_deny"])),
			Inbound:       yamlx.Str(nm["inbound"]),
			InboundAllow:  yamlx.StrList(nm["inbound_allow"]),
			Labels:        strMap(yamlx.Map(nm["labels"])),
		}
		applyFirewallBlock(yamlx.Map(nm["firewall"]), &netRec.Outbound, &netRec.OutboundAllow, &netRec.InboundAllow)
		if nw := yamlx.Map(nm["networking"]); len(nw) > 0 {
			parsed, perr := network.ParseNetworkingBlock(nw, network.LegacyNetworkingKeys(nm))
			if perr != nil {
				netRec.NetworkingErr = perr.Error()
			} else {
				netRec.NetworkingMode = parsed.Mode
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
	if len(y.VolumeMounts) > 0 && len(y.DefaultRun.Volumes) == 0 {
		y.DefaultRun.Volumes = y.VolumeMounts
	}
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
	if len(y.DefaultRun.Tmpfs) == 0 && len(y.Tmpfs) > 0 {
		y.DefaultRun.Tmpfs = y.Tmpfs
	}
	if len(y.DefaultRun.Ports) == 0 && len(y.Ports) > 0 {
		y.DefaultRun.Ports = y.Ports
	}
	if y.DefaultRun.Restart == "" && y.Restart != "" {
		y.DefaultRun.Restart = y.Restart
	}
	if y.DefaultRun.CPUs > 0 || y.DefaultRun.Memory != "" || y.DefaultRun.CPUTemplate != "" ||
		y.DefaultRun.CPUConfig != "" || len(y.DefaultRun.Tmpfs) > 0 || len(y.DefaultRun.Ports) > 0 ||
		len(y.DefaultRun.Volumes) > 0 || len(y.DefaultRun.Networks) > 0 || y.DefaultRun.Jailer != nil ||
		y.DefaultRun.Seccomp != "" || y.DefaultRun.Egress != "" || y.DefaultRun.IsolateLocalhost != nil {
		y.HasSimpleRunConfig = true
	}

	// koto: 1 services map (inheriting `defaults:` if present)
	for name, raw := range yamlx.Map(m["services"]) {
		sm := yamlx.Map(raw)
		s := parseServiceMap(name, sm, y.Defaults)
		y.Services = append(y.Services, s)
	}
	sort.Slice(y.Services, func(i, j int) bool { return y.Services[i].Name < y.Services[j].Name })

	for _, section := range []string{"jobs", "databases", "configs", "secrets"} {
		if _, ok := m[section]; ok {
			y.Unused = append(y.Unused, section)
		}
	}
	if errsList := ValidateKotoYML(y); len(errsList) > 0 {
		return nil, errs.Fail(errs.ExitUsage, "invalid %s: %s", path, strings.Join(errsList, "; "))
	}
	return y, nil
}

func (s YMLService) NetworkNameOrFirst() string {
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
		Steps:          yamlx.StrList(im["steps"]),
		Labels:         strMap(yamlx.Map(im["labels"])),
		Env:            strMap(yamlx.Map(im["env"])),
		Cmd:            parseCmdOrString(im["cmd"]),
		Entrypoint:     parseCmdOrString(im["entrypoint"]),
		User:           yamlx.Str(im["user"]),
		Workdir:        yamlx.Str(im["workdir"]),
		StopSignal:     yamlx.Str(im["stop_signal"]),
		Strip:          yamlx.StrList(im["strip"]),
		Keep:           yamlx.StrList(im["keep"]),
		UsesDockerfile: yamlx.Str(im["dockerfile"]) != "",
	}
	for _, cpRaw := range yamlx.List(im["copy"]) {
		if cm := yamlx.Map(cpRaw); len(cm) > 0 {
			srcP := firstNonEmpty(yamlx.Str(cm["src"]), yamlx.Str(cm["from"]))
			dstP := firstNonEmpty(yamlx.Str(cm["dst"]), yamlx.Str(cm["to"]))
			if srcP != "" && dstP != "" {
				img.Copy = append(img.Copy, YMLCopy{Src: srcP, Dst: dstP})
			}
		} else if s := yamlx.Str(cpRaw); s != "" {
			if left, right, ok := strings.Cut(s, ":"); ok {
				img.Copy = append(img.Copy, YMLCopy{Src: strings.TrimSpace(left), Dst: strings.TrimSpace(right)})
			}
		}
	}
	img.Profile = yamlx.Str(im["profile"])
	img.Egress = firstNonEmpty(yamlx.Str(im["egress"]), yamlx.Str(im["outbound"]))
	img.AllowOut = firstNonEmptySlice(yamlx.StrList(im["egress_allow"]), yamlx.StrList(im["outbound_allow"]))
	img.AllowIn = yamlx.StrList(im["inbound_allow"])
	if fw := yamlx.Map(im["firewall"]); len(fw) > 0 {
		img.HasFirewall = true
		applyFirewallBlock(fw, &img.Egress, &img.AllowOut, &img.AllowIn)
	}
	if nw := yamlx.Map(im["networking"]); len(nw) > 0 {
		parsed, perr := network.ParseNetworkingBlock(nw, network.LegacyNetworkingKeys(im))
		if perr != nil {
			img.NetworkingErr = perr.Error()
		} else {
			img.HasFirewall = true
			img.NetworkingMode = parsed.Mode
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

func parseServiceMap(name string, sm, defaults map[string]any) YMLService {
	s := YMLService{
		Name:        name,
		Image:       yamlx.Str(sm["image"]),
		Kernel:      firstNonEmpty(yamlx.Str(sm["kernel"]), yamlx.Str(defaults["kernel"])),
		Command:     firstNonEmptySlice(parseCmdOrString(sm["command"]), parseCmdOrString(sm["cmd"])),
		Entrypoint:  parseCmdOrString(sm["entrypoint"]),
		User:        yamlx.Str(sm["user"]),
		WorkingDir:  firstNonEmpty(yamlx.Str(sm["working_dir"]), yamlx.Str(sm["workdir"])),
		StopSignal:  yamlx.Str(sm["stop_signal"]),
		StopTimeout: yamlx.Int(sm["stop_timeout"]),
		Hostname:    yamlx.Str(sm["hostname"]),
		Env:         strMap(yamlx.Map(sm["env"])),
		EnvFile:     yamlx.StrList(sm["env_file"]),
		Ports:       yamlx.StrList(sm["ports"]),
		Tmpfs:       firstNonEmptySlice(yamlx.StrList(sm["tmpfs"]), yamlx.StrList(defaults["tmpfs"])),
		Networks:    yamlx.StrList(sm["networks"]),
		DNS:         firstNonEmptySlice(yamlx.StrList(sm["dns"]), yamlx.StrList(defaults["dns"])),
		IP:          yamlx.Str(sm["ip"]),
		DependsOn:   yamlx.StrList(sm["depends_on"]),
		Restart:     firstNonEmpty(yamlx.Str(sm["restart"]), yamlx.Str(defaults["restart"])),
		AutoRemove:  yamlx.Bool(sm["auto_remove"]),
		Protected:   yamlx.Bool(sm["protected"]),
		Locked:      yamlx.Bool(sm["locked"]),
		Labels:      strMap(yamlx.Map(sm["labels"])),
		Annotations: strMap(yamlx.Map(sm["annotations"])),
	}
	if vols, ok := sm["volumes"].([]any); ok {
		for _, item := range vols {
			if str, ok := item.(string); ok {
				s.Volumes = append(s.Volumes, str)
			}
		}
	}
	if len(s.Networks) == 0 {
		if netSingle := firstNonEmpty(yamlx.Str(sm["network"]), yamlx.Str(defaults["network"])); netSingle != "" {
			s.Networks = []string{netSingle}
		}
	}
	if len(s.Env) == 0 {
		s.Env = strMap(yamlx.Map(sm["environment"]))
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
	s.CPUs = firstPositive(yamlx.Int(vm["cpus"]), yamlx.Int(sm["cpus"]), yamlx.Int(defVM["cpus"]), yamlx.Int(defaults["cpus"]))
	s.Memory = firstNonEmpty(yamlx.Str(vm["memory"]), yamlx.Str(sm["memory"]), yamlx.Str(defVM["memory"]), yamlx.Str(defaults["memory"]))
	s.SMT = yamlx.Bool(vm["smt"]) || yamlx.Bool(sm["smt"])
	s.CPUTemplate = firstNonEmpty(yamlx.Str(vm["cpu_template"]), yamlx.Str(sm["cpu_template"]), yamlx.Str(defVM["cpu_template"]), yamlx.Str(defaults["cpu_template"]))
	s.CPUConfig = firstNonEmpty(yamlx.Str(vm["cpu_config"]), yamlx.Str(sm["cpu_config"]), yamlx.Str(defVM["cpu_config"]), yamlx.Str(defaults["cpu_config"]))
	s.HugePages = firstNonEmpty(yamlx.Str(vm["huge_pages"]), yamlx.Str(defaults["huge_pages"]))
	s.TrackDirtyPages = yamlx.Bool(vm["track_dirty_pages"])
	s.PCIeHotplugPorts = yamlx.Int(vm["pcie_hotplug_ports"])

	// Security block (jailer + seccomp)
	secMap := yamlx.Map(sm["security"])
	if len(secMap) == 0 {
		secMap = yamlx.Map(defaults["security"])
	}
	s.Seccomp = firstNonEmpty(yamlx.Str(secMap["seccomp"]), yamlx.Str(sm["seccomp"]), yamlx.Str(defaults["seccomp"]))
	s.Jailer = parseJailer(sm, secMap, defaults)

	// Egress & inbound isolation controls
	s.Egress = firstNonEmpty(yamlx.Str(sm["egress"]), yamlx.Str(sm["outbound"]), yamlx.Str(defaults["egress"]), yamlx.Str(defaults["outbound"]))
	s.EgressAllow = firstNonEmptySlice(yamlx.StrList(sm["egress_allow"]), yamlx.StrList(sm["outbound_allow"]), yamlx.StrList(defaults["egress_allow"]))
	s.EgressDeny = firstNonEmptySlice(yamlx.StrList(sm["egress_deny"]), yamlx.StrList(sm["outbound_deny"]), yamlx.StrList(defaults["egress_deny"]))
	s.InboundAllow = firstNonEmptySlice(yamlx.StrList(sm["inbound_allow"]), yamlx.StrList(defaults["inbound_allow"]))
	// firewall: {default: deny, allow_out: [...], allow_in: [...]}
	// Service block wins over defaults block; old egress_* fields keep working.
	fw := yamlx.Map(sm["firewall"])
	if len(fw) == 0 {
		fw = yamlx.Map(defaults["firewall"])
	}
	applyFirewallBlock(fw, &s.Egress, &s.EgressAllow, &s.InboundAllow)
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
			s.Egress = parsed.Egress()
			s.EgressAllow = parsed.AllowOut
			s.InboundAllow = parsed.AllowIn
		}
	}
	s.Profile = firstNonEmpty(yamlx.Str(sm["profile"]), yamlx.Str(defaults["profile"]))
	s.Replicas = yamlx.Int(sm["replicas"])
	s.TTL = firstNonEmpty(yamlx.Str(sm["ttl"]), yamlx.Str(sm["timeout"]), yamlx.Str(defaults["ttl"]))
	if s.Profile == "ai-agent" {
		// AI-agent preset: deny-default firewall, jailer+seccomp,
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

	if boot := yamlx.Map(sm["boot"]); len(boot) > 0 {
		s.BootArgs = yamlx.Str(boot["args"])
		s.InitPath = yamlx.Str(boot["init"])
		s.Initrd = yamlx.Str(boot["initrd"])
		if s.Kernel == "" {
			s.Kernel = yamlx.Str(boot["kernel"])
		}
	}
	if bal := yamlx.Map(sm["balloon"]); len(bal) > 0 {
		s.BalloonTarget = yamlx.Str(bal["amount_mib"])
	}
	if hp := yamlx.Map(sm["memory_hotplug"]); len(hp) > 0 {
		s.MemHotplugTotal = yamlx.Str(hp["total_size_mib"])
	}
	if ent := yamlx.Map(sm["entropy"]); len(ent) > 0 {
		s.EntropyEnabled = yamlx.Bool(ent["enabled"])
	}
	if enc := yamlx.Map(sm["enclave"]); len(enc) > 0 {
		s.EnclaveEnabled = yamlx.Bool(enc["enabled"])
	}
	if md := yamlx.Map(sm["metadata"]); len(md) > 0 {
		if mmds := yamlx.Map(md["mmds"]); len(mmds) > 0 {
			s.MMDSVersion = yamlx.Str(mmds["version"])
			// Host-side GET of MMDS data is off by default: the host
			// already knows what it seeded, and an open host GET
			// endpoint is one more surface. Explicit false opts in.
			s.MMDSDisableHost = true
			if v, ok := yamlx.BoolOk(mmds["disable_host_get"]); ok {
				s.MMDSDisableHost = v
			}
		}
	}
	for _, item := range yamlx.List(sm["drives"]) {
		dm := yamlx.Map(item)
		s.Drives = append(s.Drives, YMLDrive{
			ID:          yamlx.Str(dm["id"]),
			Volume:      yamlx.Str(dm["volume"]),
			Path:        yamlx.Str(dm["path"]),
			Mount:       yamlx.Str(dm["mount"]),
			IOEngine:    yamlx.Str(dm["io_engine"]),
			CacheType:   yamlx.Str(dm["cache_type"]),
			ImageFormat: yamlx.Str(dm["image_format"]),
			PartUUID:    yamlx.Str(dm["partuuid"]),
			ReadOnly:    yamlx.Bool(dm["read_only"]),
			Discard:     yamlx.Bool(dm["discard"]),
			NumQueues:   yamlx.Int(dm["num_queues"]),
			BlkSize:     yamlx.Int(dm["blk_size"]),
			DmbSizeMiB:  yamlx.Int(dm["dmb_size_mib"]),
		})
	}
	for _, item := range yamlx.List(sm["pmem"]) {
		pm := yamlx.Map(item)
		s.Pmem = append(s.Pmem, struct {
			ID, Path          string
			ReadOnly, RootDev bool
		}{
			ID:       yamlx.Str(pm["id"]),
			Path:     yamlx.Str(pm["path"]),
			ReadOnly: yamlx.Bool(pm["read_only"]),
			RootDev:  yamlx.Bool(pm["root_device"]),
		})
	}
	if devs := yamlx.Map(sm["devices"]); len(devs) > 0 {
		for _, item := range yamlx.List(devs["passthrough"]) {
			pt := yamlx.Map(item)
			s.Passthrough = append(s.Passthrough, struct {
				ID, Type, HostDevice, PCIAddress, IOMMUGroup string
				MSIVectors, BarSizeMiB                       int
			}{
				ID:         yamlx.Str(pt["id"]),
				Type:       yamlx.Str(pt["type"]),
				HostDevice: yamlx.Str(pt["host_device"]),
				PCIAddress: yamlx.Str(pt["pci_address"]),
				IOMMUGroup: yamlx.Str(pt["iommu_group"]),
				MSIVectors: yamlx.Int(pt["msi_vectors"]),
				BarSizeMiB: yamlx.Int(pt["bar_size_mib"]),
			})
		}
	}
	return s
}

func parseJailer(sm, secMap, defaults map[string]any) *YMLJailer {
	if bVal, ok := yamlx.BoolOk(sm["jailer"]); ok {
		return &YMLJailer{Enabled: bVal}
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
		}
		return j
	}
	if jm := yamlx.Map(sm["jailer"]); len(jm) > 0 {
		return &YMLJailer{
			Enabled:   true,
			UID:       yamlx.Int(jm["uid"]),
			GID:       yamlx.Int(jm["gid"]),
			ChrootDir: yamlx.Str(jm["chroot_dir"]),
			NetNS:     yamlx.Str(jm["netns"]),
			PIDNS:     yamlx.Bool(jm["pid_ns"]),
			CgroupCPU: yamlx.Str(jm["cgroup_cpu"]),
			CgroupMem: yamlx.Str(jm["cgroup_mem"]),
		}
	}
	if bVal, ok := yamlx.BoolOk(defaults["jailer"]); ok {
		// defaults: jailer: false is an explicit opt-out of the
		// new-VM jailer default, not an absence of configuration.
		return &YMLJailer{Enabled: bVal}
	}
	return nil
}

// ResolveRunProfile selects service/VM defaults matching imageOrService (or top-level Simple defaults).
func (y *KotoYML) ResolveRunProfile(imageOrService string) (YMLService, bool) {
	if y == nil {
		return YMLService{}, false
	}
	for _, s := range y.Services {
		if s.Name == imageOrService || s.Image == imageOrService {
			return s, true
		}
	}
	if len(y.Services) == 1 && imageOrService == "" {
		return y.Services[0], true
	}
	if y.HasSimpleRunConfig || len(y.Defaults) > 0 {
		return y.DefaultRun, true
	}
	return YMLService{}, false
}

// ValidateKotoYML validates koto.yml constraints (Simple mode & koto: 1 Firecracker v1.19.0).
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
	for _, v := range y.Volumes {
		if v.Name != "" {
			if err := util.ValidName("volume", v.Name); err != nil {
				issues = append(issues, err.Error())
			}
		}
		if v.Format != "" && v.Format != "ext4" && v.Format != "squashfs" && v.Format != "raw" {
			issues = append(issues, fmt.Sprintf("volume %s: invalid format %q (ext4|squashfs|raw)", v.Name, v.Format))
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
	for _, s := range y.Services {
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
		if s.MMDSVersion != "" && s.MMDSVersion != "V1" && s.MMDSVersion != "V2" {
			issues = append(issues, fmt.Sprintf("service %s: invalid mmds version %q (V1|V2)", s.Name, s.MMDSVersion))
		}
		if s.Egress != "" && s.Egress != "nat" && s.Egress != "none" && s.Egress != "restricted" {
			issues = append(issues, fmt.Sprintf("service %s: invalid egress %q (nat|none|restricted)", s.Name, s.Egress))
		}
		if _, err := network.ValidateAllowEntries(append(append([]string{}, s.EgressAllow...), s.InboundAllow...)); err != nil {
			issues = append(issues, fmt.Sprintf("service %s: %v", s.Name, err))
		}
		if s.Profile == "ai-agent" && len(s.Ports) > 0 {
			issues = append(issues, fmt.Sprintf("service %s: profile ai-agent forbids published ports (remove ports: or drop the profile)", s.Name))
		}
		if s.Profile != "" && s.Profile != "ai-agent" {
			issues = append(issues, fmt.Sprintf("service %s: unknown profile %q (ai-agent)", s.Name, s.Profile))
		}
		if s.Replicas < 0 || s.Replicas > 1000 {
			issues = append(issues, fmt.Sprintf("service %s: replicas %d must be 0..1000", s.Name, s.Replicas))
		}
		if s.Replicas > 1 && len(s.Ports) > 0 {
			issues = append(issues, fmt.Sprintf("service %s: replicas > 1 cannot publish host ports (every replica would bind the same port); remove ports: or set replicas: 1", s.Name))
		}
		if s.Replicas > 1 && s.IP != "" {
			issues = append(issues, fmt.Sprintf("service %s: replicas > 1 cannot share a static ip:; remove ip: (IPAM assigns each replica)", s.Name))
		}
		for _, d := range s.Drives {
			if d.IOEngine != "" && d.IOEngine != "Sync" && d.IOEngine != "Async" {
				issues = append(issues, fmt.Sprintf("service %s drive %s: invalid io_engine %q", s.Name, d.ID, d.IOEngine))
			}
			if d.CacheType != "" && d.CacheType != "Unsafe" && d.CacheType != "Writeback" {
				issues = append(issues, fmt.Sprintf("service %s drive %s: invalid cache_type %q", s.Name, d.ID, d.CacheType))
			}
			if d.ImageFormat != "" && d.ImageFormat != "Raw" && d.ImageFormat != "Vmdk" {
				issues = append(issues, fmt.Sprintf("service %s drive %s: invalid image_format %q", s.Name, d.ID, d.ImageFormat))
			}
		}
	}
	if y.DefaultRun.NetworkingErr != "" && len(y.Services) == 0 && len(y.Images) == 0 {
		issues = append(issues, y.DefaultRun.NetworkingErr)
	}
	if _, err := network.ValidateAllowEntries(append(append([]string{}, y.DefaultRun.EgressAllow...), y.DefaultRun.InboundAllow...)); err != nil {
		issues = append(issues, err.Error())
	}
	if y.DefaultRun.Profile == "ai-agent" && len(y.DefaultRun.Ports) > 0 {
		issues = append(issues, "profile ai-agent forbids published ports (remove ports: or drop the profile)")
	}
	if y.DefaultRun.CPUTemplate != "" && !fc.IsValidCPUTemplate(y.DefaultRun.CPUTemplate) {
		if _, ok := y.CustomCPUTemplates[y.DefaultRun.CPUTemplate]; !ok {
			issues = append(issues, fmt.Sprintf("invalid cpu_template %q", y.DefaultRun.CPUTemplate))
		}
	}
	return issues
}

// applyFirewallBlock maps firewall: {default, allow_out, allow_in}
// onto the existing egress fields. default: deny (the default) means
// nothing goes out except allow_out; default: allow/open is the
// explicit opt-out equivalent to egress: nat.
func applyFirewallBlock(fw map[string]any, egress *string, allowOut, allowIn *[]string) {
	if len(fw) == 0 {
		return
	}
	if v := yamlx.StrList(fw["allow_out"]); len(v) > 0 {
		*allowOut = v
	}
	if v := yamlx.StrList(fw["allow_in"]); len(v) > 0 {
		*allowIn = v
	}
	switch strings.ToLower(yamlx.Str(fw["default"])) {
	case "allow", "open", "nat":
		*egress = "nat"
	case "deny", "":
		if len(*allowOut) > 0 {
			*egress = "restricted"
		} else if *egress == "" {
			*egress = "none"
		}
	}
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

func firstPositive(vals ...int) int {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}

// ApplyYMLRuntime copies the runtime settings from koto.yml onto an image config.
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
