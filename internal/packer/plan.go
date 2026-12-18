// Package packer is koto's own zero-config build planner, plan JSON (steps/inputs/commands/deploy), content-addressed cache.
// Zero external dependencies, no Railpack/BuildKit. Execution is native
// (safe copy/file assembly) or builder-rootfs/microVM for exec steps;
// exec commands are never run on the host. Output is a rootfs directory that
// the image package packs DIRECTLY to ext4/squashfs — no OCI round-trip.
package packer

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

type Input struct {
	Step    string   `json:"step,omitempty"`
	Image   string   `json:"image,omitempty"`
	Local   bool     `json:"local,omitempty"`
	Include []string `json:"include,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
}

func (in *Input) UnmarshalJSON(b []byte) error {
	type raw Input
	var r struct {
		raw
		Local json.RawMessage `json:"local"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	*in = Input(r.raw)
	if len(r.Local) > 0 {
		var s string
		if json.Unmarshal(r.Local, &s) == nil {
			in.Local = s != ""
			if s != "." && s != "" {
				in.Include = append([]string{s}, in.Include...)
			}
		} else {
			_ = json.Unmarshal(r.Local, &in.Local)
		}
	}
	return nil
}

type Command struct {
	Kind string `json:"kind"` // exec|copy|file|path
	Cmd  string `json:"cmd,omitempty"`
	Src  string `json:"src,omitempty"`
	Dest string `json:"dest,omitempty"`
	Path string `json:"path,omitempty"`
	Body string `json:"contents,omitempty"`
	Mode int    `json:"mode,omitempty"`
}

func (c *Command) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*c = Command{Kind: "exec", Cmd: s}
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	get := func(k string) string { var v string; _ = json.Unmarshal(m[k], &v); return v }
	switch {
	case m["exec"] != nil:
		c.Kind, c.Cmd = "exec", get("exec")
	case m["cmd"] != nil:
		c.Kind, c.Cmd = "exec", get("cmd")
	case m["copy"] != nil:
		var cp struct{ Src, Dest, From, To string }
		_ = json.Unmarshal(m["copy"], &cp)
		c.Kind, c.Src, c.Dest = "copy", first(cp.Src, cp.From), first(cp.Dest, cp.To)
	case m["file"] != nil:
		var f struct {
			Path, Contents, Body string
			Mode                 int
		}
		_ = json.Unmarshal(m["file"], &f)
		c.Kind, c.Path, c.Body, c.Mode = "file", f.Path, first(f.Contents, f.Body), f.Mode
	case m["path"] != nil:
		c.Kind, c.Path = "path", get("path")
	default:
		// Flat form {"kind":"copy","src":...}
		type flat Command
		var f flat
		if err := json.Unmarshal(b, &f); err != nil {
			return err
		}
		*c = Command(f)
		if c.Kind == "" && c.Cmd != "" {
			c.Kind = "exec"
		}
	}
	return nil
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

type Step struct {
	Name     string            `json:"name"`
	Inputs   []Input           `json:"inputs,omitempty"`
	Commands []Command         `json:"commands,omitempty"`
	Caches   []string          `json:"caches,omitempty"`
	Secrets  []string          `json:"secrets,omitempty"`
	Env      map[string]string `json:"variables,omitempty"`
}

type Deploy struct {
	Inputs       []Input           `json:"inputs,omitempty"`
	StartCommand string            `json:"startCommand,omitempty"`
	Variables    map[string]string `json:"variables,omitempty"`
	Paths        []string          `json:"paths,omitempty"`
}

type Cache struct {
	Directory string `json:"directory,omitempty"`
}

type Plan struct {
	Provider string            `json:"provider,omitempty"`
	Steps    []Step            `json:"steps,omitempty"`
	Caches   map[string]*Cache `json:"caches,omitempty"`
	Secrets  []string          `json:"secrets,omitempty"` // names only, never values
	Deploy   Deploy            `json:"deploy,omitempty"`
}

// Parse accepts BuildPlan JSON (steps as array, Railpack-compatible) and config style
// config style (steps as map name->step).
func Parse(b []byte) (*Plan, error) {
	var probe struct {
		Steps json.RawMessage `json:"steps"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		return nil, fmt.Errorf("plan JSON: %w", err)
	}
	var p Plan
	if len(probe.Steps) > 0 && probe.Steps[0] == '{' {
		var alt struct {
			Plan
			Steps map[string]Step `json:"steps"`
		}
		// decode non-steps fields via Plan alias trick
		type planAlias Plan
		var base planAlias
		if err := json.Unmarshal(b, &base); err != nil {
			// steps map will error into []Step; decode manually below
			_ = err
		}
		p = Plan(base)
		if err := json.Unmarshal(b, &alt); err != nil {
			return nil, fmt.Errorf("plan JSON: %w", err)
		}
		p.Provider, p.Caches, p.Secrets, p.Deploy = alt.Provider, alt.Caches, alt.Secrets, alt.Deploy
		names := make([]string, 0, len(alt.Steps))
		for n := range alt.Steps {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			st := alt.Steps[n]
			st.Name = n
			p.Steps = append(p.Steps, st)
		}
	} else if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("plan JSON: %w", err)
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

var secretName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (p *Plan) Validate() error {
	if len(p.Steps) == 0 && len(p.Deploy.Inputs) == 0 {
		return fmt.Errorf("plan has no steps and no deploy inputs")
	}
	seen := map[string]bool{}
	for _, s := range p.Secrets {
		if !secretName.MatchString(s) {
			return fmt.Errorf("plan secret %q is not a valid name (names only, never values)", s)
		}
	}
	for _, st := range p.Steps {
		if st.Name == "" {
			return fmt.Errorf("plan step missing name")
		}
		if seen[st.Name] {
			return fmt.Errorf("plan duplicate step %q", st.Name)
		}
		for _, in := range st.Inputs {
			if err := validateInput(in, seen); err != nil {
				return fmt.Errorf("step %q: %w", st.Name, err)
			}
		}
		for _, c := range st.Commands {
			switch c.Kind {
			case "exec":
				if strings.TrimSpace(c.Cmd) == "" {
					return fmt.Errorf("step %q: empty exec command", st.Name)
				}
			case "copy":
				if c.Src == "" || c.Dest == "" {
					return fmt.Errorf("step %q: copy needs src and dest", st.Name)
				}
				if err := validatePlanPath(c.Src); err != nil {
					return fmt.Errorf("step %q: copy src: %w", st.Name, err)
				}
				if err := validatePlanPath(c.Dest); err != nil {
					return fmt.Errorf("step %q: copy dest: %w", st.Name, err)
				}
			case "file":
				if c.Path == "" {
					return fmt.Errorf("step %q: file needs path", st.Name)
				}
				if err := validatePlanPath(c.Path); err != nil {
					return fmt.Errorf("step %q: file path: %w", st.Name, err)
				}
			case "path":
				if c.Path == "" {
					return fmt.Errorf("step %q: path command needs path", st.Name)
				}
				if err := validatePlanPath(c.Path); err != nil {
					return fmt.Errorf("step %q: path: %w", st.Name, err)
				}
			default:
				return fmt.Errorf("step %q: unknown command kind %q", st.Name, c.Kind)
			}
		}
		for _, s := range st.Secrets {
			if !secretName.MatchString(s) {
				return fmt.Errorf("step %q: secret %q is not a valid name", st.Name, s)
			}
		}
		seen[st.Name] = true
	}
	for _, in := range p.Deploy.Inputs {
		if err := validateInput(in, seen); err != nil {
			return fmt.Errorf("deploy: %w", err)
		}
	}
	return nil
}

func validateInput(in Input, seen map[string]bool) error {
	n := 0
	if in.Step != "" {
		n++
		if !seen[in.Step] {
			return fmt.Errorf("input references unknown/forward step %q", in.Step)
		}
	}
	if in.Image != "" {
		n++
	}
	if in.Local {
		n++
	}
	if n != 1 {
		return fmt.Errorf("input must set exactly one of step/image/local")
	}
	return nil
}

// NeedsExternal reports why native execution cannot run this plan safely.
func (p *Plan) NeedsExternal() string {
	for _, st := range p.Steps {
		for _, in := range st.Inputs {
			if in.Image != "" {
				return "step " + st.Name + " needs base image " + in.Image
			}
		}
		for _, c := range st.Commands {
			if c.Kind == "exec" {
				return "step " + st.Name + " has exec commands (never run on host)"
			}
		}
	}
	for _, in := range p.Deploy.Inputs {
		if in.Image != "" {
			return "deploy needs base image " + in.Image
		}
	}
	return ""
}

// validatePlanPath rejects paths escaping their root via ".." segments.
func validatePlanPath(p string) error {
	for _, seg := range strings.Split(strings.ReplaceAll(p, "\\", "/"), "/") {
		if seg == ".." {
			return fmt.Errorf("path %q escapes its root", p)
		}
	}
	return nil
}
