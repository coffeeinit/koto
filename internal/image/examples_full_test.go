package image

import "testing"

// examples/full is the updated old docs/koto.full.yml (shop) in the
// two-file format; both files must load through the strict parser.
func TestExamplesFullLoads(t *testing.T) {
	build, err := LoadKotoYML("../../examples/full/firecracker-build.yml")
	if err != nil {
		t.Fatalf("firecracker-build.yml: %v", err)
	}
	if len(build.Images) != 7 {
		t.Errorf("build images = %d, want 7", len(build.Images))
	}
	run, err := LoadKotoYML("../../examples/full/firecracker.yml")
	if err != nil {
		t.Fatalf("firecracker.yml: %v", err)
	}
	if len(run.Services) != 8 {
		t.Errorf("run services = %d, want 8", len(run.Services))
	}
	for _, s := range run.Services {
		if s.NetworkingMode == "" && len(s.EgressAllow) == 0 && len(s.InboundAllow) == 0 {
			t.Errorf("service %s: networking.firewall must be explicit", s.Name)
		}
	}
}
