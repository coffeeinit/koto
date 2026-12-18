// Package cli holds the command line helpers: flag parsing, list output,
// help text, and the sudo re-run.
package cli

import (
	"strconv"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
)

// FlagSpec describes the flags one command accepts.
// Docker-style: flags come before positionals; "--" ends flag parsing.
// Flags that the v1 reference marks "to add" are registered with Plan and
// exit 2 with a clear message instead of being silently ignored.
type FlagSpec struct {
	bools     map[string]*bool
	strs      map[string]*string
	ints      map[string]*int
	slices    map[string]*[]string
	planned   map[string]string
	seen      map[string]bool
	stopAtPos bool // run/exec: everything after IMAGE/NAME is the guest command
}

// NewFlags returns an empty flag set.
func NewFlags() *FlagSpec {
	return &FlagSpec{
		bools:   map[string]*bool{},
		strs:    map[string]*string{},
		ints:    map[string]*int{},
		slices:  map[string]*[]string{},
		planned: map[string]string{},
		seen:    map[string]bool{},
	}
}

// Seen reports whether any of the comma-separated flag names was given in
// Parse. It lets merge-style commands tell "--flag=false" / "--flag=" apart
// from the flag being absent (so a stored value can be cleared or kept).
func (f *FlagSpec) Seen(names string) bool {
	for _, n := range strings.Split(names, ",") {
		if f.seen[n] {
			return true
		}
	}
	return false
}

// StopAtPositional makes parsing stop at the first positional argument, so a
// guest command keeps its own flags (koto run IMAGE cmd --flag, koto exec).
func (f *FlagSpec) StopAtPositional() { f.stopAtPos = true }

// Bool registers one or more comma-separated boolean flag names.
func (f *FlagSpec) Bool(names string, p *bool) {
	for _, n := range strings.Split(names, ",") {
		f.bools[n] = p
	}
}

// Str registers one or more comma-separated string flag names.
func (f *FlagSpec) Str(names string, p *string) {
	for _, n := range strings.Split(names, ",") {
		f.strs[n] = p
	}
}

// Int registers one or more comma-separated integer flag names.
func (f *FlagSpec) Int(names string, p *int) {
	for _, n := range strings.Split(names, ",") {
		f.ints[n] = p
	}
}

// Slice registers one or more comma-separated repeatable flag names.
func (f *FlagSpec) Slice(names string, p *[]string) {
	for _, n := range strings.Split(names, ",") {
		f.slices[n] = p
	}
}

// Plan registers flags that are specified for v1 (or after v1) but not built.
func (f *FlagSpec) Plan(names, note string) {
	for _, n := range strings.Split(names, ",") {
		f.planned[n] = note
	}
}

// Parse reads args and returns the positional arguments.
// usage is returned as errs.HelpError when -h or --help is seen.
func (f *FlagSpec) Parse(args []string, usage string) ([]string, error) {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return append(pos, args[i+1:]...), nil
		}
		if a == "-h" || a == "--help" {
			return nil, errs.HelpError{Usage: usage}
		}
		if len(a) < 2 || a[0] != '-' {
			if f.stopAtPos {
				return append(pos, args[i:]...), nil
			}
			pos = append(pos, a)
			continue
		}
		body := strings.TrimLeft(a, "-")
		name, val, hasVal := strings.Cut(body, "=")
		if note, ok := f.planned[name]; ok {
			return nil, errs.NotBuilt("flag --"+name, note)
		}
		if p, ok := f.bools[name]; ok {
			f.seen[name] = true
			if hasVal {
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, errs.Fail(errs.ExitUsage, "flag --%s wants true or false", name)
				}
				*p = b
			} else {
				*p = true
			}
			continue
		}
		// combined short bools, e.g. -it or -af
		if !strings.HasPrefix(a, "--") && !hasVal && len(name) > 1 {
			allBool, allPlanned := true, true
			var planNote string
			for _, c := range name {
				cs := string(c)
				if _, ok := f.bools[cs]; !ok {
					allBool = false
				}
				if note, ok := f.planned[cs]; ok {
					planNote = note
				} else {
					allPlanned = false
				}
			}
			if allBool {
				for _, c := range name {
					*f.bools[string(c)] = true
					f.seen[string(c)] = true
				}
				continue
			}
			if allPlanned {
				return nil, errs.NotBuilt("flag -"+name, planNote)
			}
		}
		getVal := func() (string, error) {
			if hasVal {
				return val, nil
			}
			if i+1 < len(args) {
				i++
				return args[i], nil
			}
			return "", errs.Fail(errs.ExitUsage, "flag --%s needs a value", name)
		}
		if p, ok := f.strs[name]; ok {
			f.seen[name] = true
			v, err := getVal()
			if err != nil {
				return nil, err
			}
			*p = v
			continue
		}
		if p, ok := f.ints[name]; ok {
			f.seen[name] = true
			v, err := getVal()
			if err != nil {
				return nil, err
			}
			n, err := strconv.Atoi(v)
			if err != nil {
				return nil, errs.Fail(errs.ExitUsage, "flag --%s wants a number, got %q", name, v)
			}
			*p = n
			continue
		}
		if p, ok := f.slices[name]; ok {
			f.seen[name] = true
			v, err := getVal()
			if err != nil {
				return nil, err
			}
			*p = append(*p, v)
			continue
		}
		return nil, errs.Fail(errs.ExitUsage, "unknown flag %q. Run koto help.", a)
	}
	return pos, nil
}
