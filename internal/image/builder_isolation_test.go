package image

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coffeeinit/koto/internal/packer"
)

func stubKVM(t *testing.T, ok bool) {
	t.Helper()
	old := kvmAvailable
	kvmAvailable = func() bool { return ok }
	t.Cleanup(func() { kvmAvailable = old })
}

func TestSelectBuilderBackend(t *testing.T) {
	cases := []struct {
		env     string
		kvm     bool
		want    builderBackend
		reason  string
		wantErr string
	}{
		{"", true, builderMicroVM, "KVM available", ""},
		{"auto", true, builderMicroVM, "KVM available", ""},
		{"", false, builderChroot, "no KVM available", ""},
		{"auto", false, builderChroot, "no KVM available", ""},
		{"0", true, builderChroot, "opt-out", ""},
		{"false", true, builderChroot, "opt-out", ""},
		{"chroot", false, builderChroot, "opt-out", ""},
		{"1", true, builderMicroVM, "KOTO_BUILDER_VM=1", ""},
		{"microvm", true, builderMicroVM, "KOTO_BUILDER_VM=1", ""},
		{"1", false, "", "", "requires KVM"},
		{"bogus", true, "", "", "invalid KOTO_BUILDER_VM"},
	}
	for _, tc := range cases {
		t.Setenv("KOTO_BUILDER_VM", tc.env)
		stubKVM(t, tc.kvm)
		backend, reason, err := selectBuilderBackend()
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("env=%q kvm=%v err=%v, want %q", tc.env, tc.kvm, err, tc.wantErr)
			}
			continue
		}
		if err != nil || backend != tc.want || !strings.Contains(reason, tc.reason) {
			t.Fatalf("env=%q kvm=%v = %q %q %v, want %q/%q", tc.env, tc.kvm, backend, reason, err, tc.want, tc.reason)
		}
	}
}

// dispatchFixture stubs both backends and returns call counters.
func dispatchFixture(t *testing.T) (vmCalls, chrootCalls *int, rootfs, ctx string) {
	t.Helper()
	vmN, chrootN := 0, 0
	oldHook, oldChroot := BuilderVMHook, executePlanInChrootFn
	BuilderVMHook = func(plan *packer.Plan, contextDir, builderRootfs string, log func(string)) error {
		vmN++
		// Context must already be prepared at /app, like chroot sees.
		if _, err := os.Stat(filepath.Join(builderRootfs, "app", "package.json")); err != nil {
			t.Errorf("builder VM hook: context not prepared at /app: %v", err)
		}
		return nil
	}
	executePlanInChrootFn = func(plan *packer.Plan, builderRootfs string, rep *progressReporter) error {
		chrootN++
		return nil
	}
	t.Cleanup(func() { BuilderVMHook, executePlanInChrootFn = oldHook, oldChroot })
	ctx = t.TempDir()
	writeFile(t, filepath.Join(ctx, "package.json"), `{"scripts":{"start":"node ."}}`)
	rootfs = filepath.Join(t.TempDir(), "builder-rootfs")
	if err := os.MkdirAll(rootfs, 0o755); err != nil {
		t.Fatal(err)
	}
	return &vmN, &chrootN, rootfs, ctx
}

func jsPlan() *packer.Plan {
	return &packer.Plan{Provider: "js", Steps: []packer.Step{
		{Name: "install", Commands: []packer.Command{{Kind: "exec", Cmd: "npm install"}}},
	}}
}

func TestExecutePlanInBuilderDispatch(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("builder dispatch requires root in this test (both backends do)")
	}
	// KVM host: microVM backend, never chroot.
	t.Setenv("KOTO_BUILDER_VM", "")
	stubKVM(t, true)
	vmCalls, chrootCalls, rootfs, ctx := dispatchFixture(t)
	if err := executePlanInBuilder(jsPlan(), ctx, rootfs, humanReporter("build")); err != nil {
		t.Fatal(err)
	}
	if *vmCalls != 1 || *chrootCalls != 0 {
		t.Fatalf("KVM host: vm=%d chroot=%d, want 1/0", *vmCalls, *chrootCalls)
	}

	// No KVM: labelled chroot fallback.
	stubKVM(t, false)
	vmCalls, chrootCalls, rootfs, ctx = dispatchFixture(t)
	if err := executePlanInBuilder(jsPlan(), ctx, rootfs, humanReporter("build")); err != nil {
		t.Fatal(err)
	}
	if *vmCalls != 0 || *chrootCalls != 1 {
		t.Fatalf("no KVM: vm=%d chroot=%d, want 0/1", *vmCalls, *chrootCalls)
	}

	// Env opt-out on a KVM host: chroot, explicitly.
	t.Setenv("KOTO_BUILDER_VM", "0")
	stubKVM(t, true)
	vmCalls, chrootCalls, rootfs, ctx = dispatchFixture(t)
	if err := executePlanInBuilder(jsPlan(), ctx, rootfs, humanReporter("build")); err != nil {
		t.Fatal(err)
	}
	if *vmCalls != 0 || *chrootCalls != 1 {
		t.Fatalf("opt-out: vm=%d chroot=%d, want 0/1", *vmCalls, *chrootCalls)
	}
}

func TestExecutePlanInBuilderVMFailureNoSilentChroot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("builder dispatch requires root in this test (both backends do)")
	}
	t.Setenv("KOTO_BUILDER_VM", "")
	stubKVM(t, true)
	_, chrootCalls, rootfs, ctx := dispatchFixture(t)
	BuilderVMHook = func(plan *packer.Plan, contextDir, builderRootfs string, log func(string)) error {
		return errors.New("firecracker exploded")
	}
	err := executePlanInBuilder(jsPlan(), ctx, rootfs, humanReporter("build"))
	if err == nil || !strings.Contains(err.Error(), "no chroot fallback taken") || !strings.Contains(err.Error(), "KOTO_BUILDER_VM=0") {
		t.Fatalf("err = %v", err)
	}
	if *chrootCalls != 0 {
		t.Fatal("chroot ran after builder VM failure: silent isolation downgrade")
	}

	// Hook not wired on a KVM host: fail closed, still no chroot.
	BuilderVMHook = nil
	err = executePlanInBuilder(jsPlan(), ctx, rootfs, humanReporter("build"))
	if err == nil || !strings.Contains(err.Error(), "refusing to fall back to chroot") {
		t.Fatalf("unwired hook err = %v", err)
	}
	if *chrootCalls != 0 {
		t.Fatal("chroot ran with unwired builder VM hook")
	}
}
