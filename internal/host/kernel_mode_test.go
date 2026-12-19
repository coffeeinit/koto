package host

import "testing"

func TestKernelModeCheck(t *testing.T) {
	if ok, _ := kernelModeCheck(0o600, "/var/lib/koto/kernels/default/vmlinux"); ok {
		t.Fatal("0600 kernel must warn")
	}
	if ok, _ := kernelModeCheck(0o644, "/var/lib/koto/kernels/default/vmlinux"); !ok {
		t.Fatal("0644 kernel must pass")
	}
}
