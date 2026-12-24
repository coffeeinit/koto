package misc

import (
	"os"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/image"
)

// Every init template uses canonical networking.firewall (the
// firewall allowlist; no legacy egress/outbound/inbound keys) and
// parses+validates with the current firecracker.yml parser.
func TestInitTemplatesParse(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string // networking mode the template must declare
	}{
		{nil, "deny"},
		{[]string{"--simple"}, "deny"},
		{[]string{"--full"}, "allowlist"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := InitCmd(tc.args); err != nil {
				t.Fatal(err)
			}
			// Init writes the pair; both must parse strictly.
			for _, f := range []string{"firecracker-build.yml", "firecracker.yml"} {
				if _, err := image.LoadKotoYML(f); err != nil {
					t.Fatalf("init %s does not parse: %v", f, err)
				}
			}
			data, err := os.ReadFile("firecracker-build.yml")
			if err != nil {
				t.Fatal(err)
			}
			for _, legacy := range []string{"\negress:", "egress_allow:", "outbound:", "outbound_allow:", "inbound:", "inbound_allow:"} {
				if strings.Contains(string(data), legacy) {
					t.Errorf("template %v still has legacy key %q:\n%s", tc.args, legacy, data)
				}
			}
			if !strings.Contains(string(data), "networking:\n") ||
				!strings.Contains(string(data), "firewall:") ||
				!strings.Contains(string(data), "mode: "+tc.want) {
				t.Errorf("template %v missing networking.firewall mode %s:\n%s", tc.args, tc.want, data)
			}
			y, err := image.LoadKotoYML("firecracker.yml")
			if err != nil {
				t.Fatalf("template %v does not parse: %v", tc.args, err)
			}
			if issues := image.ValidateKotoYML(y); len(issues) > 0 {
				t.Errorf("template %v validation issues: %v", tc.args, issues)
			}
		})
	}
}
