package network

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

func policyPath(name string) string { return state.StatePath("network-policies", name+".json") }

// LoadPolicy reads a policy by name.
func LoadPolicy(name string) (*Policy, error) {
	if err := util.ValidName("network policy", name); err != nil {
		return nil, err
	}
	var p Policy
	if err := util.ReadJSON(policyPath(name), &p); err != nil {
		return nil, errs.NotFound("network policy", name)
	}
	return &p, nil
}

// SavePolicy writes a policy record.
func SavePolicy(p *Policy) error {
	if err := util.WriteJSON(policyPath(p.Name), p); err != nil {
		return errs.Fail(errs.ExitFailed, "save network policy: %v", err)
	}
	return nil
}

// ListPolicies returns every policy, sorted by name.
func ListPolicies() []*Policy {
	var out []*Policy
	entries, _ := os.ReadDir(state.StatePath("network-policies"))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		var p Policy
		if util.ReadJSON(filepath.Join(state.StatePath("network-policies"), entry.Name()), &p) == nil {
			out = append(out, &p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// RemovePolicyFile deletes a policy record.
func RemovePolicyFile(name string) error { return os.Remove(policyPath(name)) }

func groupPath(name string) string { return state.StatePath("network-groups", name+".json") }

// LoadGroup reads a network group by name.
func LoadGroup(name string) (*NetworkGroup, error) {
	if err := util.ValidName("network group", name); err != nil {
		return nil, err
	}
	var g NetworkGroup
	if err := util.ReadJSON(groupPath(name), &g); err != nil {
		return nil, errs.NotFound("network group", name)
	}
	return &g, nil
}

// SaveGroup writes a network group record.
func SaveGroup(g *NetworkGroup) error {
	if err := util.WriteJSON(groupPath(g.Name), g); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	return nil
}

// ListGroups returns every network group, sorted by name.
func ListGroups() []*NetworkGroup {
	var out []*NetworkGroup
	entries, _ := os.ReadDir(state.StatePath("network-groups"))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		var g NetworkGroup
		if util.ReadJSON(filepath.Join(state.StatePath("network-groups"), entry.Name()), &g) == nil {
			out = append(out, &g)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// RemoveGroupFile deletes a network group record.
func RemoveGroupFile(name string) error { return os.Remove(groupPath(name)) }
