package network

import (
	"strings"
	"testing"
)

func TestForwardRuleSpecsScoped(t *testing.T) {
	specs := forwardRuleSpecs("kotobr0", "10.44.0.0/16")
	if len(specs) != 2 {
		t.Fatalf("want in+out rules, got %v", specs)
	}
	joined := strings.Join(specs[0], " ") + "|" + strings.Join(specs[1], " ")
	for _, want := range []string{"-i kotobr0", "-s 10.44.0.0/16", "-o kotobr0", "-d 10.44.0.0/16", "koto-forward-kotobr0-out", "koto-forward-kotobr0-in", "-j ACCEPT"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %s", want, joined)
		}
	}
}
