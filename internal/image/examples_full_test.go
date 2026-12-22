package image

import (
	"strings"
	"testing"
)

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

// Root + examples/full build files: copy sources exist, and missing
// from: bases pass preflight (they pull from docker.io at build).
func TestFullBuildPreflightPullBases(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	for _, tc := range []struct{ yml, ctx string }{
		{"../../firecracker-build.yml", "../.."},
		{"../../examples/full/firecracker-build.yml", "../../examples/full"},
	} {
		y, err := LoadKotoYML(tc.yml)
		if err != nil {
			t.Fatalf("%s: %v", tc.yml, err)
		}
		if err := preflightBuild(y.Images, tc.yml, tc.ctx); err != nil {
			t.Fatalf("%s preflight err = %v, want pass (bases pull, copy paths resolve)", tc.yml, err)
		}
	}
}

// Missing registry bases pass preflight (pulled at build from the
// named registry); missing local archives + copy sources still fail.
func TestPreflightMissingBasesWillPull(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	sel := []YMLImage{
		{Name: "a", From: "redis:7-alpine"},
		{Name: "b", From: "ghcr.io/acme/queue:1"},
		{Name: "c", From: "a"},
		{Name: "d", From: "oci://ghcr.io/acme/x:1"},
	}
	if err := preflightBuild(sel, "firecracker-build.yml", "."); err != nil {
		t.Fatalf("registry bases must pass preflight (will pull): %v", err)
	}
	bad := []YMLImage{{Name: "e", From: "oci-archive:/nonexistent/base.tar"}}
	if err := preflightBuild(bad, "firecracker-build.yml", "."); err == nil ||
		!strings.Contains(err.Error(), "local base archive") {
		t.Fatalf("missing archive err = %v", err)
	}
}
