package main

import (
	"os"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/cli"
)

// TestV1CommandInventory is the drift guard for the v1 command loop:
// every leaf/alias command in docs/koto-cli-docker-v1-release.md must
// be in cli.V1Commands, every registry command must be in the doc,
// every top-level verb must be routed in dispatch.go, and every
// top-level verb must have help (UsageByCmd or RootHelp).
func TestV1CommandInventory(t *testing.T) {
	doc, err := os.ReadFile("../../docs/koto-cli-docker-v1-release.md")
	if err != nil {
		t.Fatal(err)
	}
	docCmds := map[string]bool{}
	inBlock := false
	for _, line := range strings.Split(string(doc), "\n") {
		if strings.HasPrefix(line, "```") {
			inBlock = !inBlock
			continue
		}
		if !inBlock || !strings.HasPrefix(line, "koto ") {
			continue
		}
		var toks []string
		for _, tok := range strings.Fields(line)[1:] {
			if strings.HasPrefix(tok, "<") || strings.HasPrefix(tok, "[") ||
				strings.HasPrefix(tok, "-") || tok == "->" ||
				strings.ContainsAny(tok, "=:") ||
				(tok[0] >= 'A' && tok[0] <= 'Z') {
				break
			}
			toks = append(toks, tok)
		}
		if len(toks) == 0 {
			continue
		}
		name := strings.Join(toks, " ")
		if name == "agent" {
			continue // §25 group shorthand, not a leaf command
		}
		docCmds[name] = true
	}
	reg := map[string]string{}
	for _, c := range cli.V1Commands {
		if _, dup := reg[c.Name]; dup {
			t.Errorf("duplicate registry command %q", c.Name)
		}
		reg[c.Name] = c.Status
		switch c.Status {
		case "implemented+tested", "implemented-untested", "blocked-no-kvm", "stub-notbuilt":
		default:
			t.Errorf("command %q has unknown status %q", c.Name, c.Status)
		}
	}
	for name := range docCmds {
		if _, ok := reg[name]; !ok {
			t.Errorf("doc command %q missing from cli.V1Commands registry", name)
		}
	}
	for name := range reg {
		if !docCmds[name] {
			t.Errorf("registry command %q not in v1 doc", name)
		}
	}
	dispatch, err := os.ReadFile("dispatch.go")
	if err != nil {
		t.Fatal(err)
	}
	tops := map[string]bool{}
	for name := range reg {
		tops[strings.Fields(name)[0]] = true
	}
	for top := range tops {
		if !strings.Contains(string(dispatch), `"`+top+`"`) {
			t.Errorf("top-level command %q not routed in dispatch.go", top)
		}
		if _, ok := cli.UsageByCmd[top]; !ok && !strings.Contains(cli.RootHelp, top) {
			t.Errorf("top-level command %q has no help entry", top)
		}
	}
	if len(reg) != 371 {
		t.Errorf("v1 inventory = %d commands, want 371 (update doc, registry, docs/COMMANDS.md together)", len(reg))
	}
}
