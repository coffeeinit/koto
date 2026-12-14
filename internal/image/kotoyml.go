package image

import (
	"os"
	"sort"
	"strings"

	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/yamlx"
)

// YMLVolume is one entry under volumes: in koto.yml.
type YMLVolume struct{ Name, Mount, Size, Seed string }

// KotoYML is the parsed koto.yml build file.
type KotoYML struct {
	Version         int
	Name, Tag       string
	SourceImage     string
	BuildContext    string
	BuildDockerfile string
	BuildTarget     string
	FilterRemove    []string
	FilterKeep      []string
	Volumes         []YMLVolume
	User            string
	Command         []string
	Entrypoint      []string
	WorkingDir      string
	Environment     map[string]string
	Expose          []string
	StopSignal      string
	CPUs            int
	Memory          string
	Restart         string
	NetworkName     string
	Ports           []string
	Unused          []string // sections only used by not-built features
}

// LoadKotoYML reads and parses a koto.yml file.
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
		Version: yamlx.Int(m["version"]),
		Name:    yamlx.Str(m["name"]),
		Tag:     yamlx.Str(m["tag"]),
	}
	src := yamlx.Map(m["source"])
	y.SourceImage = yamlx.Str(src["image"])
	b := yamlx.Map(src["build"])
	y.BuildContext = yamlx.Str(b["context"])
	y.BuildDockerfile = yamlx.Str(b["dockerfile"])
	y.BuildTarget = yamlx.Str(b["target"])
	filter := yamlx.Map(m["filter"])
	y.FilterRemove = yamlx.StrList(filter["remove"])
	y.FilterKeep = yamlx.StrList(filter["keep"])
	for _, item := range yamlx.List(m["volumes"]) {
		vm := yamlx.Map(item)
		y.Volumes = append(y.Volumes, YMLVolume{
			Name: yamlx.Str(vm["name"]), Mount: yamlx.Str(vm["mount"]),
			Size: yamlx.Str(vm["size"]), Seed: yamlx.Str(vm["seed"]),
		})
	}
	rt := yamlx.Map(m["runtime"])
	y.User = yamlx.Str(rt["user"])
	y.Command = yamlx.StrList(rt["command"])
	y.Entrypoint = yamlx.StrList(rt["entrypoint"])
	y.WorkingDir = yamlx.Str(rt["working_dir"])
	y.Expose = yamlx.StrList(rt["expose"])
	y.StopSignal = yamlx.Str(rt["stop_signal"])
	y.Environment = map[string]string{}
	for k, v := range yamlx.Map(rt["environment"]) {
		y.Environment[k] = yamlx.Str(v)
	}
	vm := yamlx.Map(m["vm"])
	y.CPUs = yamlx.Int(vm["cpus"])
	y.Memory = yamlx.Str(vm["memory"])
	y.Restart = yamlx.Str(vm["restart"])
	net := yamlx.Map(m["network"])
	y.NetworkName = yamlx.Str(net["name"])
	y.Ports = yamlx.StrList(net["ports"])
	for _, section := range []string{"probes", "secrets", "replicas", "service"} {
		if _, ok := m[section]; ok {
			y.Unused = append(y.Unused, section)
		}
	}
	return y, nil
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

// Unused exists so the strings package stays referenced if sections change.
var _ = strings.TrimSpace
