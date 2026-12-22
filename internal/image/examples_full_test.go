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
// from: bases fail preflight plainly (no registry pull).
func TestFullBuildPreflightLocalOnly(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	for _, tc := range []struct{ yml, ctx string }{
		{"../../firecracker-build.yml", "../.."},
		{"../../examples/full/firecracker-build.yml", "../../examples/full"},
	} {
		y, err := LoadKotoYML(tc.yml)
		if err != nil {
			t.Fatalf("%s: %v", tc.yml, err)
		}
		err = preflightBuild(y.Images, tc.yml, tc.ctx)
		if err == nil || !strings.Contains(err.Error(), "no registry") {
			t.Fatalf("%s preflight err = %v, want no-registry base error", tc.yml, err)
		}
		if strings.Contains(err.Error(), "copy src") {
			t.Fatalf("%s copy paths must resolve: %v", tc.yml, err)
		}
	}
}

// Missing bases: all listed in one preflight error, plain local-import
// workflow, no network. A base built earlier in the same file passes.
func TestPreflightMissingBasesAllListed(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	sel := []YMLImage{
		{Name: "a", From: "redis:7-alpine"},
		{Name: "b", From: "ghcr.io/acme/queue:1"},
		{Name: "c", From: "a"},
		{Name: "d", From: "oci://ghcr.io/acme/x:1"},
	}
	err := preflightBuild(sel, "firecracker-build.yml", ".")
	if err == nil {
		t.Fatal("want preflight error")
	}
	msg := err.Error()
	for _, want := range []string{"redis:7-alpine", "ghcr.io/acme/queue:1", "docker save", "koto import", "nothing is pulled", "oci-archive:"} {
		if !strings.Contains(msg, want) {
			t.Errorf("preflight error missing %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "image c:") {
		t.Errorf("base built earlier in file must pass:\n%s", msg)
	}
}
