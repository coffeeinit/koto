// Package compose runs multi-service koto compose files. Each service is one VM
// named PROJECT-SERVICE. The VM functions come in through a vm.Cmds value.
package compose

import (
	"os"
	"sort"
	"strings"

	"github.com/yourorg/koto/internal/errs"
	"github.com/yourorg/koto/internal/yamlx"
)

// service is one entry under services: in a compose file.
type service struct {
	Name            string
	Image           string
	BuildContext    string
	BuildDockerfile string
	Command         []string
	Env             []string
	Ports           []string
	Volumes         []string
	CPUs            int
	Memory          string
	Restart         string
	Labels          map[string]string
	DependsOn       []string
}

// loadFile reads a compose file and returns its services sorted by name.
func loadFile(path string) ([]service, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errs.Fail(errs.ExitUsage, "cannot read %s: %v", path, err)
	}
	m, err := yamlx.Parse(data)
	if err != nil {
		return nil, err
	}
	raw := yamlx.Map(m["services"])
	if len(raw) == 0 {
		return nil, errs.Fail(errs.ExitUsage, "%s has no services section", path)
	}
	var out []service
	for name, r := range raw {
		sm := yamlx.Map(r)
		s := service{Name: name, Image: yamlx.Str(sm["image"]), Labels: map[string]string{}}
		switch b := sm["build"].(type) {
		case string:
			s.BuildContext = b
		case map[string]any:
			s.BuildContext = yamlx.Str(b["context"])
			s.BuildDockerfile = yamlx.Str(b["dockerfile"])
		}
		switch c := sm["command"].(type) {
		case string:
			s.Command = strings.Fields(c)
		case []any:
			s.Command = yamlx.StrList(c)
		}
		switch e := sm["environment"].(type) {
		case map[string]any:
			for k, v := range e {
				s.Env = append(s.Env, k+"="+yamlx.Str(v))
			}
			sort.Strings(s.Env)
		case []any:
			s.Env = yamlx.StrList(e)
		}
		s.Ports = yamlx.StrList(sm["ports"])
		s.Volumes = yamlx.StrList(sm["volumes"])
		s.CPUs = yamlx.Int(sm["cpus"])
		s.Memory = yamlx.Str(sm["memory"])
		s.Restart = yamlx.Str(sm["restart"])
		for k, v := range yamlx.Map(sm["labels"]) {
			s.Labels[k] = yamlx.Str(v)
		}
		s.DependsOn = yamlx.StrList(sm["depends_on"])
		out = append(out, s)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out, nil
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
