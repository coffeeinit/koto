package image

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/packer"
	"github.com/coffeeinit/koto/internal/util"
)

// Packer builder isolation.
//
// Exec steps (npm/pip/composer install, build scripts) run untrusted
// repo code, so on a KVM host they run inside a throwaway builder
// microVM booted by koto itself (own guest kernel, KVM boundary, NAT
// egress with localhost isolation, no published ports). Only when KVM
// is unavailable — or the operator explicitly opts out with
// KOTO_BUILDER_VM=0 — does the build fall back to the labelled chroot
// backend on the host kernel (trusted code only). A builder-VM failure
// on a KVM host is a build failure, never a silent downgrade to chroot.
//
// The microVM backend lives in the supervisor package (it needs the VM
// lifecycle + guest agent, which import this package); wire.go injects
// it here to avoid an import cycle, the same pattern as vm.GrowFSHook.

// BuilderVMHook runs a packer plan inside a throwaway builder microVM.
// builderRootfs is the prepared builder rootfs directory (context
// already copied to /app, composer provisioned for php); the hook
// mutates it in place so the caller can pack it exactly like the
// chroot backend's output. log reports progress lines.
var BuilderVMHook func(plan *packer.Plan, contextDir, builderRootfs string, log func(string)) error

type builderBackend string

const (
	builderMicroVM builderBackend = "microvm"
	builderChroot  builderBackend = "chroot"
)

// kvmAvailable reports whether this process can use KVM. Opening
// /dev/kvm read/write is the same probe `koto doctor` uses; a device
// node that exists but is not accessible counts as no KVM.
var kvmAvailable = func() bool {
	f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// selectBuilderBackend picks the packer exec backend from
// KOTO_BUILDER_VM and KVM availability. The returned reason is shown
// to the user so a chroot build is always labelled with why.
func selectBuilderBackend() (builderBackend, string, error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("KOTO_BUILDER_VM"))) {
	case "", "auto":
		if kvmAvailable() {
			return builderMicroVM, "KVM available", nil
		}
		return builderChroot, "no KVM available (/dev/kvm not accessible)", nil
	case "0", "false", "no", "off", "chroot":
		return builderChroot, "KOTO_BUILDER_VM opt-out", nil
	case "1", "true", "yes", "on", "microvm", "vm":
		if !kvmAvailable() {
			return "", "", errs.Fail(errs.ExitHost, "KOTO_BUILDER_VM=1 requires KVM but /dev/kvm is not accessible; enable VT-x/AMD-V and kvm group access, or unset it to allow the labelled chroot fallback")
		}
		return builderMicroVM, "KVM available (KOTO_BUILDER_VM=1)", nil
	default:
		return "", "", errs.Fail(errs.ExitUsage, "invalid KOTO_BUILDER_VM=%q (want auto, 1 to require the builder microVM, or 0 to opt out to the chroot backend)", os.Getenv("KOTO_BUILDER_VM"))
	}
}

// executePlanInBuilder runs a packer plan's steps in the builder
// rootfs via the selected backend: builder microVM on KVM hosts,
// labelled chroot fallback otherwise (see selectBuilderBackend).
func executePlanInBuilder(plan *packer.Plan, contextDir, builderRootfs string, rep *progressReporter) error {
	backend, reason, err := selectBuilderBackend()
	if err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return errs.Fail(errs.ExitHost, "packer builder (%s backend, %s) needs root; re-run with sudo", backend, reason)
	}
	if err := prepareBuilderRootfs(plan, contextDir, builderRootfs, rep); err != nil {
		return err
	}
	if backend == builderMicroVM {
		if BuilderVMHook == nil {
			// Fail closed: on a KVM host, silently dropping to the
			// host-kernel chroot would weaken isolation unnoticed.
			return errs.Fail(errs.ExitHost, "packer builder microVM backend is not wired into this binary; refusing to fall back to chroot on a KVM host (set KOTO_BUILDER_VM=0 to opt out explicitly)")
		}
		rep.stage("build", "builder", "running install/build steps in throwaway builder microVM (KVM isolation, "+reason+"; no host-kernel execution)")
		log := func(msg string) { rep.stage("build", "builder", msg) }
		if err := BuilderVMHook(plan, contextDir, builderRootfs, log); err != nil {
			return errs.Fail(errs.ExitBuild, "packer builder microVM: %v (no chroot fallback taken; set KOTO_BUILDER_VM=0 to opt out explicitly)", err)
		}
		return nil
	}
	rep.stage("build", "builder", "running install/build steps in builder rootfs (chroot backend — "+reason+"; host kernel, trusted code only)")
	return executePlanInChrootFn(plan, builderRootfs, rep)
}

// prepareBuilderRootfs provisions the builder rootfs shared by both
// backends: composer for php, and the build context at /app.
func prepareBuilderRootfs(plan *packer.Plan, contextDir, builderRootfs string, rep *progressReporter) error {
	if plan.Provider == "php" || plan.Provider == "laravel" {
		if err := ensureComposer(builderRootfs, rep); err != nil {
			return err
		}
	}
	appDir := filepath.Join(builderRootfs, "app")
	if err := util.CopyTree(contextDir, appDir); err != nil {
		return errs.Fail(errs.ExitBuild, "copy context into builder rootfs: %v", err)
	}
	return nil
}

// ExtractExt4Rootfs unpacks an ext4 rootfs file into destDir
// (replacing it). The builder microVM backend uses it to read the
// mutated root drive back out of the stopped builder VM.
func ExtractExt4Rootfs(path, destDir string) error {
	return extractRootfsFile(path, "ext4", destDir)
}
