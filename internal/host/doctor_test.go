package host

import "testing"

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
