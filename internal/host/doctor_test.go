package host

import (
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/jailer"
)

func TestDoctorHelpers(t *testing.T) {
	if got := cpuVirtFlag("flags\t\t: fpu vme vmx sse\n"); got != "vmx" {
		t.Fatalf("vmx: %q", got)
	}
	if got := cpuVirtFlag("flags : svm npt\n"); got != "svm" {
		t.Fatalf("svm: %q", got)
	}
	if got := cpuVirtFlag("flags : fpu sse\n"); got != "" {
		t.Fatalf("none: %q", got)
	}
	if !versionMatches("Firecracker v1.19.0", "1.19.0") || versionMatches("Firecracker v1.18.0", "1.19.0") {
		t.Fatal("version match wrong")
	}
}

func TestJailerDoctorCheck(t *testing.T) {
	// Missing/unusable jailer warns (never fails) and explains the
	// new-VM fallback plus the explicit opt-out.
	status, label, detail := jailerDoctorCheck(jailer.Availability{Reason: "jailer binary not found on PATH"})
	if status != "warn" || !strings.Contains(label, "default for new VMs") ||
		!strings.Contains(detail, "fall back to unjailed") || !strings.Contains(detail, "--no-jailer") {
		t.Fatalf("missing jailer check: %s %q %q", status, label, detail)
	}
	status, _, detail = jailerDoctorCheck(jailer.Availability{
		Path: "/usr/local/bin/jailer", Reason: "jailer at /usr/local/bin/jailer is not usable: --version failed: exit status 1"})
	if status != "warn" || !strings.Contains(detail, "not usable") {
		t.Fatalf("unusable jailer check: %s %q", status, detail)
	}
	// A runnable but mismatched version still defaults on, with a warning.
	status, label, detail = jailerDoctorCheck(jailer.Availability{
		Path: "/usr/local/bin/jailer", Version: "Jailer v1.18.0", Usable: true})
	if status != "warn" || label != "jailer version" || !strings.Contains(detail, "still default") {
		t.Fatalf("mismatched jailer check: %s %q %q", status, label, detail)
	}
	status, _, detail = jailerDoctorCheck(jailer.Availability{
		Path: "/usr/local/bin/jailer", Version: "Jailer v1.19.0", Usable: true})
	if status != "ok" || !strings.Contains(detail, "/usr/local/bin/jailer") {
		t.Fatalf("usable jailer check: %s %q", status, detail)
	}
}
