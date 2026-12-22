// Package compose runs multi-service koto compose files. Each service is one VM
// named PROJECT-SERVICE (or its container_name). The VM functions come in
// through a vm.Cmds value.
//
// Fidelity rule: a compose key koto cannot honour is an error, never silently
// ignored. x-* extension keys are allowed (and ignored) as in Docker Compose.
package compose

import (
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/yamlx"
)

// service is one entry under services: in a compose file, resolved to the
// values `koto run` is invoked with.
type service struct {
	Name          string
	Image         string
	BuildContext  string
	ContainerName string
	Hostname      string
	WorkingDir    string
	User          string
	Entrypoint    []string
	Command       []string
	Env           []string
	Ports         []string
	Volumes       []string
	NamedVolumes  []string // volume names referenced by Volumes (auto-created on up)
	Tmpfs         []string
	DNS           []string
	Network       string // primary network (first non-default); the VM's one NIC
	Networks      []serviceNetwork
	CPUs          int
	Memory        string
	Restart       string
	StopSignal    string
	StopTimeout   int // seconds, from stop_grace_period
	Healthcheck   string
	// Healthcheck timing (Docker defaults applied when a test is set:
	// interval/timeout 30s, retries 3, start_period 0).
	HealthInterval    time.Duration
	HealthTimeout     time.Duration
	HealthRetries     int
	HealthStartPeriod time.Duration
	Labels            map[string]string
	Replicas          int // deploy.replicas (0/1 = single VM)
	ReplicaIndex      int // 1-based when expanded by up()
	DependsOn         []string
	NetworkingMode    string
	AllowOut          []string
	AllowIn           []string
	DependsCond       map[string]string // service -> condition
}

// serviceNetwork is one networks: attachment of a service.
type serviceNetwork struct {
	Name    string
	Aliases []string
}

// composeFile is a parsed compose document.
type composeFile struct {
	Name     string // top-level name:, the default project name
	Services []service
	Volumes  map[string]bool // declared top-level volumes
	Networks map[string]bool // declared top-level networks
}

var topLevelKeys = map[string]bool{
	"name": true, "services": true, "volumes": true, "networks": true,
	"version": true, // obsolete in Compose; accepted and ignored
}

var serviceKeys = map[string]bool{
	"image": true, "build": true, "command": true, "entrypoint": true,
	"environment": true, "env_file": true, "ports": true, "volumes": true,
	"tmpfs": true, "labels": true, "cpus": true, "mem_limit": true,
	"memory": true, "deploy": true, "restart": true, "depends_on": true,
	"networks": true, "hostname": true, "container_name": true,
	"working_dir": true, "user": true, "dns": true, "stop_signal": true,
	"stop_grace_period": true, "healthcheck": true, "networking": true,
	"firewall": true, "egress": true, "egress_allow": true, "inbound_allow": true,
}

func unsupported(where, key string) error {
	return errs.Fail(errs.ExitUsage,
		"%s: %q is not supported by koto compose and would be silently ignored; remove it or use the equivalent koto command", where, key)
}

func checkKeys(where string, m map[string]any, allowed map[string]bool) error {
	var bad []string
	for k := range m {
		if strings.HasPrefix(k, "x-") || allowed[k] {
			continue
		}
		bad = append(bad, k)
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		return unsupported(where, strings.Join(bad, ", "))
	}
	return nil
}

// loadFile reads a compose file and returns its services sorted by name.
func loadFile(path string) ([]service, error) {
	cf, err := loadComposeFile(path)
	if err != nil {
		return nil, err
	}
	return cf.Services, nil
}

func loadComposeFile(path string) (*composeFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errs.Fail(errs.ExitUsage, "cannot read %s: %v", path, err)
	}
	m, err := yamlx.Parse(data)
	if err != nil {
		return nil, err
	}
	if err := checkKeys(path, m, topLevelKeys); err != nil {
		return nil, err
	}
	// ${VAR} interpolation over every string value, as in Docker Compose.
	interpolated, err := interpolateValue(m)
	if err != nil {
		return nil, err
	}
	m = yamlx.Map(interpolated)

	cf := &composeFile{
		Name:     yamlx.Str(m["name"]),
		Volumes:  map[string]bool{},
		Networks: map[string]bool{},
	}
	for name := range yamlx.Map(m["volumes"]) {
		cf.Volumes[name] = true
	}
	for name := range yamlx.Map(m["networks"]) {
		cf.Networks[name] = true
	}
	raw := yamlx.Map(m["services"])
	if len(raw) == 0 {
		return nil, errs.Fail(errs.ExitUsage, "%s has no services section", path)
	}
	dir := filepath.Dir(path)
	for name, r := range raw {
		if err := util.ValidName("service", name); err != nil {
			return nil, err
		}
		s, err := parseService(name, yamlx.Map(r), dir, cf)
		if err != nil {
			return nil, err
		}
		cf.Services = append(cf.Services, s)
	}
	sort.Slice(cf.Services, func(a, b int) bool { return cf.Services[a].Name < cf.Services[b].Name })
	return cf, nil
}

func parseService(name string, sm map[string]any, dir string, cf *composeFile) (service, error) {
	where := "service " + name
	if err := checkKeys(where, sm, serviceKeys); err != nil {
		return service{}, err
	}
	s := service{
		Name: name, Image: yamlx.Str(sm["image"]), Labels: map[string]string{},
		ContainerName: yamlx.Str(sm["container_name"]),
		Hostname:      yamlx.Str(sm["hostname"]),
		WorkingDir:    yamlx.Str(sm["working_dir"]),
		User:          yamlx.Str(sm["user"]),
		StopSignal:    yamlx.Str(sm["stop_signal"]),
		DependsCond:   map[string]string{},
	}
	if s.ContainerName != "" {
		if err := util.ValidName("container_name", s.ContainerName); err != nil {
			return service{}, err
		}
	}
	switch b := sm["build"].(type) {
	case string:
		s.BuildContext = b
	case map[string]any:
		if err := checkKeys(where+" build", b, map[string]bool{"context": true}); err != nil {
			return service{}, err
		}
		s.BuildContext = yamlx.Str(b["context"])
		if s.BuildContext == "" {
			return service{}, errs.Fail(errs.ExitUsage, "%s: build needs a context", where)
		}
	case nil:
	default:
		return service{}, errs.Fail(errs.ExitUsage, "%s: build must be a path or a map with context", where)
	}
	var err error
	if s.Command, err = stringOrList(sm["command"]); err != nil {
		return service{}, errs.Fail(errs.ExitUsage, "%s: command %v", where, err)
	}
	if s.Entrypoint, err = stringOrList(sm["entrypoint"]); err != nil {
		return service{}, errs.Fail(errs.ExitUsage, "%s: entrypoint %v", where, err)
	}
	// env_file entries are read now (relative to the compose file) so
	// `compose config` shows the resolved environment; environment: wins.
	env := map[string]string{}
	var envOrder []string
	setEnv := func(kv string) {
		k, _, _ := strings.Cut(kv, "=")
		if _, ok := env[k]; !ok {
			envOrder = append(envOrder, k)
		}
		env[k] = kv
	}
	for _, ef := range yamlx.StrList(sm["env_file"]) {
		p := ef
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		entries, err := readEnvFile(p)
		if err != nil {
			return service{}, errs.Fail(errs.ExitUsage, "%s: %v", where, err)
		}
		for _, kv := range entries {
			setEnv(kv)
		}
	}
	switch e := sm["environment"].(type) {
	case map[string]any:
		keys := make([]string, 0, len(e))
		for k := range e {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := yamlx.Str(e[k])
			if v == "" {
				// `KEY:` (null) takes the value from the host environment.
				// An explicit empty string is indistinguishable in yamlx.
				v = os.Getenv(k)
			}
			setEnv(k + "=" + v)
		}
	case []any:
		for _, kv := range yamlx.StrList(e) {
			if !strings.Contains(kv, "=") {
				// KEY alone takes the value from the host environment.
				kv = kv + "=" + os.Getenv(kv)
			}
			setEnv(kv)
		}
	case nil:
	default:
		return service{}, errs.Fail(errs.ExitUsage, "%s: environment must be a map or a list", where)
	}
	for _, k := range envOrder {
		s.Env = append(s.Env, env[k])
	}
	if s.Ports, err = parsePorts(where, sm["ports"]); err != nil {
		return service{}, err
	}
	if err := parseVolumes(where, sm["volumes"], dir, &s); err != nil {
		return service{}, err
	}
	s.Tmpfs = append(s.Tmpfs, yamlx.StrList(sm["tmpfs"])...)
	s.DNS = yamlx.StrList(sm["dns"])
	switch l := sm["labels"].(type) {
	case map[string]any:
		for k, v := range l {
			s.Labels[k] = yamlx.Str(v)
		}
	case []any:
		for _, kv := range yamlx.StrList(l) {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				return service{}, errs.Fail(errs.ExitUsage, "%s: invalid label %q (want K=V)", where, kv)
			}
			s.Labels[k] = v
		}
	case nil:
	default:
		return service{}, errs.Fail(errs.ExitUsage, "%s: labels must be a map or a list", where)
	}
	if s.CPUs, err = parseCPUs(where, sm["cpus"]); err != nil {
		return service{}, err
	}
	s.Memory = yamlx.Str(sm["memory"])
	if s.Memory == "" {
		s.Memory = yamlx.Str(sm["mem_limit"])
	}
	if err := parseDeploy(where, sm["deploy"], &s); err != nil {
		return service{}, err
	}
	if s.Restart, err = parseRestart(where, yamlx.Str(sm["restart"])); err != nil {
		return service{}, err
	}
	if err := parseDependsOn(where, sm["depends_on"], &s); err != nil {
		return service{}, err
	}
	if err := parseNetworks(where, sm["networks"], cf, &s); err != nil {
		return service{}, err
	}
	if gp := yamlx.Str(sm["stop_grace_period"]); gp != "" {
		d, err := time.ParseDuration(gp)
		if err != nil || d < 0 {
			return service{}, errs.Fail(errs.ExitUsage, "%s: invalid stop_grace_period %q (want a duration like 30s or 1m30s)", where, gp)
		}
		s.StopTimeout = int(math.Ceil(d.Seconds()))
	}
	if err := parseHealthcheck(where, sm["healthcheck"], &s); err != nil {
		return service{}, err
	}
	if nw := yamlx.Map(sm["networking"]); len(nw) > 0 {
		parsed, perr := network.ParseNetworkingBlock(nw, network.LegacyNetworkingKeys(sm))
		if perr != nil {
			return service{}, errs.Fail(errs.ExitUsage, "%s: %v", where, perr)
		}
		s.NetworkingMode = parsed.Mode
		s.AllowOut = parsed.AllowOut
		s.AllowIn = parsed.AllowIn
	} else if fw := yamlx.Map(sm["firewall"]); len(fw) > 0 || yamlx.Str(sm["egress"]) != "" {
		// Legacy firewall:/egress: mapped to networking mode.
		s.AllowOut = yamlx.StrList(sm["egress_allow"])
		s.AllowIn = yamlx.StrList(sm["inbound_allow"])
		if v := yamlx.StrList(fw["allow_out"]); len(v) > 0 {
			s.AllowOut = v
		}
		if v := yamlx.StrList(fw["allow_in"]); len(v) > 0 {
			s.AllowIn = v
		}
		egress := yamlx.Str(sm["egress"])
		if d := yamlx.Str(fw["default"]); d == "allow" || d == "open" || d == "nat" {
			egress = "nat"
		}
		s.NetworkingMode = network.ModeFor(egress, s.AllowOut, s.AllowIn)
	}
	return s, nil
}

// stringOrList reads a compose command/entrypoint: a string is split with
// shell quoting, a list is taken verbatim.
func stringOrList(v any) ([]string, error) {
	switch t := v.(type) {
	case nil:
		return nil, nil
	case string:
		return splitShellWords(t)
	case []any:
		return yamlx.StrList(t), nil
	default:
		return nil, errs.Fail(errs.ExitUsage, "must be a string or a list")
	}
}

// splitShellWords splits on whitespace, honouring single/double quotes and
// backslash escapes, so `command: sh -c "echo hi there"` keeps its argument.
func splitShellWords(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	inS, inD, started := false, false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inS:
			if c == '\'' {
				inS = false
			} else {
				cur.WriteByte(c)
			}
		case inD:
			if c == '"' {
				inD = false
			} else if c == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\' || s[i+1] == '$') {
				i++
				cur.WriteByte(s[i])
			} else {
				cur.WriteByte(c)
			}
		case c == '\'':
			inS, started = true, true
		case c == '"':
			inD, started = true, true
		case c == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
			started = true
		case c == ' ' || c == '\t':
			if started {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteByte(c)
			started = true
		}
	}
	if inS || inD {
		return nil, errs.Fail(errs.ExitUsage, "unterminated quote in %q", s)
	}
	if started {
		out = append(out, cur.String())
	}
	return out, nil
}

func parsePorts(where string, v any) ([]string, error) {
	var out []string
	for _, item := range yamlx.List(v) {
		var p string
		switch t := item.(type) {
		case string:
			p = t
		case map[string]any:
			if err := checkKeys(where+" ports", t, map[string]bool{
				"target": true, "published": true, "host_ip": true, "protocol": true, "mode": true,
			}); err != nil {
				return nil, err
			}
			target, published := yamlx.Str(t["target"]), yamlx.Str(t["published"])
			if target == "" {
				return nil, errs.Fail(errs.ExitUsage, "%s: port entry needs a target", where)
			}
			if published == "" {
				return nil, errs.Fail(errs.ExitUsage,
					"%s: port %s has no published host port; koto does not allocate random host ports, set published:", where, target)
			}
			if strings.Contains(published, "-") || strings.Contains(target, "-") {
				return nil, errs.Fail(errs.ExitUsage, "%s: port ranges are not supported (%s:%s)", where, published, target)
			}
			p = published + ":" + target
			if ip := yamlx.Str(t["host_ip"]); ip != "" {
				p = ip + ":" + p
			}
			if proto := yamlx.Str(t["protocol"]); proto != "" {
				p += "/" + proto
			}
		default:
			return nil, errs.Fail(errs.ExitUsage, "%s: ports entries must be strings or maps", where)
		}
		if _, err := network.ParsePort(p); err != nil {
			return nil, errs.Fail(errs.ExitUsage, "%s: %v", where, err)
		}
		out = append(out, p)
	}
	return out, nil
}

func parseVolumes(where string, v any, dir string, s *service) error {
	for _, item := range yamlx.List(v) {
		var src, dst string
		ro := false
		switch t := item.(type) {
		case string:
			parts := strings.Split(t, ":")
			if len(parts) < 2 || len(parts) > 3 {
				return errs.Fail(errs.ExitUsage, "%s: invalid volume %q (want SRC:DST[:ro])", where, t)
			}
			src, dst = parts[0], parts[1]
			if len(parts) == 3 {
				if parts[2] != "ro" && parts[2] != "rw" {
					return errs.Fail(errs.ExitUsage, "%s: invalid volume option %q in %q (ro or rw)", where, parts[2], t)
				}
				ro = parts[2] == "ro"
			}
		case map[string]any:
			if err := checkKeys(where+" volumes", t, map[string]bool{
				"type": true, "source": true, "target": true, "read_only": true,
			}); err != nil {
				return err
			}
			src, dst = yamlx.Str(t["source"]), yamlx.Str(t["target"])
			ro = yamlx.Bool(t["read_only"])
			switch typ := yamlx.Str(t["type"]); typ {
			case "", "volume", "bind":
			case "tmpfs":
				if dst == "" {
					return errs.Fail(errs.ExitUsage, "%s: tmpfs volume needs a target", where)
				}
				s.Tmpfs = append(s.Tmpfs, dst)
				continue
			default:
				return errs.Fail(errs.ExitUsage, "%s: volume type %q is not supported (volume, bind or tmpfs)", where, typ)
			}
		default:
			return errs.Fail(errs.ExitUsage, "%s: volumes entries must be strings or maps", where)
		}
		if src == "" || !strings.HasPrefix(dst, "/") {
			return errs.Fail(errs.ExitUsage, "%s: invalid volume %q:%q (destination must be an absolute guest path)", where, src, dst)
		}
		if isHostPath(src) {
			// Relative bind paths are relative to the compose file.
			if !filepath.IsAbs(src) && !strings.HasPrefix(src, "~/") {
				src = filepath.Join(dir, src)
			}
			if abs, err := filepath.Abs(src); err == nil && !strings.HasPrefix(src, "~/") {
				src = abs
			}
		} else {
			s.NamedVolumes = append(s.NamedVolumes, src)
		}
		vol := src + ":" + dst
		if ro {
			vol += ":ro"
		}
		s.Volumes = append(s.Volumes, vol)
	}
	return nil
}

// isHostPath reports whether a volume source is a host path rather than a
// named koto volume (mirrors vm.ParseMount's rule).
func isHostPath(src string) bool {
	return strings.HasPrefix(src, "/") || strings.HasPrefix(src, "./") ||
		strings.HasPrefix(src, "../") || src == "." || strings.HasPrefix(src, "~/") ||
		strings.Contains(src, "/")
}

func parseCPUs(where string, v any) (int, error) {
	str := yamlx.Str(v)
	if str == "" {
		return 0, nil
	}
	f, err := strconv.ParseFloat(str, 64)
	if err != nil || f <= 0 {
		return 0, errs.Fail(errs.ExitUsage, "%s: invalid cpus %q", where, str)
	}
	// Firecracker vCPUs are whole; a fractional limit rounds up.
	return int(math.Ceil(f)), nil
}

func parseDeploy(where string, v any, s *service) error {
	if v == nil {
		return nil
	}
	deploy := yamlx.Map(v)
	if err := checkKeys(where+" deploy", deploy, map[string]bool{"resources": true, "replicas": true}); err != nil {
		return err
	}
	if r := yamlx.Str(deploy["replicas"]); r != "" {
		n, err := strconv.Atoi(r)
		if err != nil || n < 1 || n > 1000 {
			return errs.Fail(errs.ExitUsage, "%s: deploy.replicas %q must be 1..1000", where, r)
		}
		s.Replicas = n
	}
	resources := yamlx.Map(deploy["resources"])
	if err := checkKeys(where+" deploy.resources", resources, map[string]bool{"limits": true}); err != nil {
		return err
	}
	limits := yamlx.Map(resources["limits"])
	if err := checkKeys(where+" deploy.resources.limits", limits, map[string]bool{"cpus": true, "memory": true}); err != nil {
		return err
	}
	if cpus, err := parseCPUs(where, limits["cpus"]); err != nil {
		return err
	} else if cpus > 0 {
		s.CPUs = cpus
	}
	if mem := yamlx.Str(limits["memory"]); mem != "" {
		s.Memory = mem
	}
	return nil
}

// parseRestart maps compose restart policies onto koto's (no|on-failure|always).
func parseRestart(where, restart string) (string, error) {
	switch {
	case restart == "" || restart == "no":
		return restart, nil
	case restart == "always" || restart == "unless-stopped":
		// koto has no unless-stopped; always is the closest policy (it also
		// restarts after a manual stop at host boot).
		return "always", nil
	case restart == "on-failure":
		return restart, nil
	case strings.HasPrefix(restart, "on-failure:"):
		// The max-retries count has no koto equivalent; the policy itself is kept.
		if _, err := strconv.Atoi(strings.TrimPrefix(restart, "on-failure:")); err != nil {
			return "", errs.Fail(errs.ExitUsage, "%s: invalid restart %q", where, restart)
		}
		return "on-failure", nil
	default:
		return "", errs.Fail(errs.ExitUsage,
			"%s: invalid restart %q (no, always, unless-stopped or on-failure[:N])", where, restart)
	}
}

func parseDependsOn(where string, v any, s *service) error {
	switch t := v.(type) {
	case nil:
		return nil
	case []any:
		s.DependsOn = yamlx.StrList(t)
	case map[string]any:
		for dep, raw := range t {
			cond := "service_started"
			if m := yamlx.Map(raw); len(m) > 0 {
				if err := checkKeys(where+" depends_on."+dep, m, map[string]bool{"condition": true}); err != nil {
					return err
				}
				if c := yamlx.Str(m["condition"]); c != "" {
					cond = c
				}
			}
			switch cond {
			case "service_started", "service_healthy", "service_completed_successfully":
			default:
				return errs.Fail(errs.ExitUsage, "%s: invalid depends_on condition %q for %s", where, cond, dep)
			}
			s.DependsOn = append(s.DependsOn, dep)
			s.DependsCond[dep] = cond
		}
		sort.Strings(s.DependsOn)
	default:
		return errs.Fail(errs.ExitUsage, "%s: depends_on must be a list or a map", where)
	}
	for _, dep := range s.DependsOn {
		if dep == s.Name {
			return errs.Fail(errs.ExitUsage, "%s: depends_on itself", where)
		}
	}
	return nil
}

func parseNetworks(where string, v any, cf *composeFile, s *service) error {
	var nets []serviceNetwork
	switch t := v.(type) {
	case nil:
		return nil
	case []any:
		for _, name := range yamlx.StrList(t) {
			nets = append(nets, serviceNetwork{Name: name})
		}
	case map[string]any:
		for _, name := range sortedKeys(t) {
			sn := serviceNetwork{Name: name}
			if m := yamlx.Map(t[name]); len(m) > 0 {
				if err := checkKeys(where+" networks."+name, m, map[string]bool{"aliases": true}); err != nil {
					return err
				}
				sn.Aliases = yamlx.StrList(m["aliases"])
			}
			nets = append(nets, sn)
		}
	default:
		return errs.Fail(errs.ExitUsage, "%s: networks must be a list or a map", where)
	}
	seen := map[string]bool{}
	for i := range nets {
		name := nets[i].Name
		if err := util.ValidName("network", name); err != nil {
			return errs.Fail(errs.ExitUsage, "%s: %v", where, err)
		}
		if seen[name] {
			return errs.Fail(errs.ExitUsage, "%s: network %q listed twice", where, name)
		}
		seen[name] = true
		if name != "default" && len(cf.Networks) > 0 && !cf.Networks[name] {
			return errs.Fail(errs.ExitUsage, "%s: network %q is not declared under top-level networks:", where, name)
		}
		aliasSeen := map[string]bool{}
		for _, a := range nets[i].Aliases {
			if !validAlias(a) {
				return errs.Fail(errs.ExitUsage, "%s: invalid alias %q on network %q (want a DNS label)", where, a, name)
			}
			if aliasSeen[a] {
				return errs.Fail(errs.ExitUsage, "%s: alias %q listed twice on network %q", where, a, name)
			}
			aliasSeen[a] = true
		}
		sort.Strings(nets[i].Aliases)
		// The first non-default network is primary: it owns the VM's one
		// NIC/IP. The rest are attached as persisted memberships+aliases
		// (see attachNetworks).
		if s.Network == "" && name != "default" {
			s.Network = name
		}
	}
	s.Networks = nets
	return nil
}

// validAlias reports whether a is a single DNS label usable as a network alias.
func validAlias(a string) bool {
	if a == "" || len(a) > 63 {
		return false
	}
	for i := 0; i < len(a); i++ {
		c := a[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
		if (i == 0 || i == len(a)-1) && c == '-' {
			return false
		}
	}
	return true
}

func parseHealthcheck(where string, v any, s *service) error {
	if v == nil {
		return nil
	}
	hc := yamlx.Map(v)
	if err := checkKeys(where+" healthcheck", hc, map[string]bool{
		"test": true, "disable": true, "interval": true, "timeout": true,
		"retries": true, "start_period": true,
	}); err != nil {
		return err
	}
	if yamlx.Bool(hc["disable"]) {
		return nil
	}
	test, err := stringOrList(hc["test"])
	if err != nil {
		return errs.Fail(errs.ExitUsage, "%s: healthcheck.test %v", where, err)
	}
	if len(test) == 1 && test[0] == "NONE" {
		return nil // Docker Compose: test: ["NONE"] disables the healthcheck.
	}
	if len(test) > 0 && (test[0] == "CMD" || test[0] == "CMD-SHELL") {
		test = test[1:]
	}
	if len(test) == 0 {
		return errs.Fail(errs.ExitUsage, "%s: healthcheck needs a test command", where)
	}
	s.Healthcheck = strings.Join(test, " ")
	// Docker defaults; explicit timing overrides each one.
	s.HealthInterval, s.HealthTimeout, s.HealthRetries = 30*time.Second, 30*time.Second, 3
	for _, f := range []struct {
		key string
		dst *time.Duration
		min time.Duration // exclusive lower bound, except start_period allows 0
	}{
		{"interval", &s.HealthInterval, 0},
		{"timeout", &s.HealthTimeout, 0},
		{"start_period", &s.HealthStartPeriod, -1},
	} {
		raw := yamlx.Str(hc[f.key])
		if raw == "" {
			continue
		}
		d, err := parseComposeDuration(raw)
		if err != nil || d <= f.min {
			want := "a positive duration like 5s or 1m30s"
			if f.key == "start_period" {
				want = "a non-negative duration like 10s or 1m30s"
			}
			return errs.Fail(errs.ExitUsage, "%s: invalid healthcheck.%s %q (want %s)", where, f.key, raw, want)
		}
		*f.dst = d
	}
	if raw := yamlx.Str(hc["retries"]); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return errs.Fail(errs.ExitUsage, "%s: invalid healthcheck.retries %q (want an integer >= 1)", where, raw)
		}
		s.HealthRetries = n
	}
	return nil
}

// parseComposeDuration parses a compose duration: a Go duration ("5s",
// "1m30s") or a bare number of seconds ("5").
func parseComposeDuration(raw string) (time.Duration, error) {
	if secs, err := strconv.ParseFloat(raw, 64); err == nil {
		return time.Duration(secs * float64(time.Second)), nil
	}
	return time.ParseDuration(raw)
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func readEnvFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errs.Fail(errs.ExitUsage, "cannot read env_file %s: %v", path, err)
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, errs.Fail(errs.ExitUsage, "invalid line in env_file %s: %q (want KEY=VALUE)", path, line)
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		out = append(out, strings.TrimSpace(k)+"="+v)
	}
	return out, nil
}

// interpolateValue expands $VAR / ${VAR} / ${VAR:-default} / ${VAR-default} /
// ${VAR:?error} / ${VAR?error} in every string, with $$ as a literal $.
// An unset variable with no default expands to "" (Docker Compose warns).
func interpolateValue(v any) (any, error) {
	switch t := v.(type) {
	case string:
		return interpolateString(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			iv, err := interpolateValue(val)
			if err != nil {
				return nil, err
			}
			out[k] = iv
		}
		return out, nil
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			iv, err := interpolateValue(val)
			if err != nil {
				return nil, err
			}
			out[i] = iv
		}
		return out, nil
	default:
		return v, nil
	}
}

func interpolateString(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			b.WriteByte(s[i])
			continue
		}
		if i+1 < len(s) && s[i+1] == '$' {
			b.WriteByte('$')
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '{' {
			end := strings.IndexByte(s[i:], '}')
			if end < 0 {
				return "", errs.Fail(errs.ExitUsage, "unterminated ${...} in %q", s)
			}
			expr := s[i+2 : i+end]
			val, err := interpolateExpr(expr, s)
			if err != nil {
				return "", err
			}
			b.WriteString(val)
			i += end
			continue
		}
		// $VAR form
		j := i + 1
		for j < len(s) && (s[j] == '_' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= '0' && s[j] <= '9') {
			j++
		}
		if j == i+1 {
			b.WriteByte('$')
			continue
		}
		b.WriteString(os.Getenv(s[i+1 : j]))
		i = j - 1
	}
	return b.String(), nil
}

func interpolateExpr(expr, whole string) (string, error) {
	name := expr
	op, arg := "", ""
	for _, candidate := range []string{":-", ":?", "-", "?"} {
		if idx := strings.Index(expr, candidate); idx > 0 {
			name, op, arg = expr[:idx], candidate, expr[idx+len(candidate):]
			break
		}
	}
	val, set := os.LookupEnv(name)
	switch op {
	case "":
		return val, nil
	case ":-":
		if !set || val == "" {
			return arg, nil
		}
		return val, nil
	case "-":
		if !set {
			return arg, nil
		}
		return val, nil
	case ":?":
		if !set || val == "" {
			return "", errs.Fail(errs.ExitUsage, "variable %s is required (%s) in %q", name, arg, whole)
		}
		return val, nil
	case "?":
		if !set {
			return "", errs.Fail(errs.ExitUsage, "variable %s is required (%s) in %q", name, arg, whole)
		}
		return val, nil
	}
	return val, nil
}

// order sorts services so that every dependency comes first. Cycles and unknown names are errors.
func order(services []service) ([]service, error) {
	byName := map[string]service{}
	for _, s := range services {
		byName[s.Name] = s
	}
	var out []service
	visited := map[string]int{} // 0 new, 1 in progress, 2 done
	var visit func(string) error
	visit = func(name string) error {
		s, ok := byName[name]
		if !ok {
			return errs.Fail(errs.ExitUsage, "depends_on references unknown service %q", name)
		}
		switch visited[name] {
		case 1:
			return errs.Fail(errs.ExitUsage, "depends_on cycle at service %q", name)
		case 2:
			return nil
		}
		visited[name] = 1
		for _, dep := range s.DependsOn {
			if err := visit(dep); err != nil {
				return err
			}
		}
		visited[name] = 2
		out = append(out, s)
		return nil
	}
	for _, s := range services {
		if err := visit(s.Name); err != nil {
			return nil, err
		}
	}
	return out, nil
}
