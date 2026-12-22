package vm

import (
	"strings"
	"testing"
)

// Device-API matrix: live mutations on a VM without the device fail
// in koto, naming the missing device, before any Firecracker 400.
func TestDeviceMatrixPreChecks(t *testing.T) {
	t.Setenv("KOTO_HOME", t.TempDir())
	live := &KotoVM{Name: "live1", State: "running", CPUs: 2, MemoryMiB: 512, Network: "nat", PID: fakeSupervisor(t, "live1")}
	writeRecord(t, live)
	for name, fn := range map[string]func() error{
		"balloon resize": func() error { return BalloonCmd([]string{"resize", "live1", "--target", "64"}) },
		"balloon set":    func() error { return BalloonCmd([]string{"set", "live1", "--target", "64"}) },
		"entropy set":    func() error { return EntropyCmd([]string{"set", "live1"}) },
		"serial set":     func() error { return SerialCmd([]string{"set", "live1", "--out-path", "/tmp/s.log"}) },
		"hotplug resize": func() error { return HotplugCmd([]string{"resize", "live1", "--requested-size", "128"}) },
		"hotplug set":    func() error { return HotplugCmd([]string{"set", "live1", "--total-size", "1024"}) },
		"mmds enable":    func() error { return MMDSCmd([]string{"enable", "live1"}) },
		"pmem add":       func() error { return PmemCmd([]string{"add", "live1", "--id", "p0", "--path", "/srv/p.img"}) },
		"passthrough add": func() error {
			return DevicePassthroughCmd([]string{"add", "live1", "--id", "g0", "--sbdf", "0000:01:00.0"})
		},
		"net iface add": func() error {
			return NetworkInterfaceCmd([]string{"add", "live1", "--id", "eth1", "--host-dev", "tap1"})
		},
		"drive attach": func() error { return DriveCmd([]string{"attach", "live1", "--id", "d0", "--path", "/srv/d.img"}) },
		"drive num-queues": func() error {
			return DriveCmd([]string{"attach", "live1", "--id", "d1", "--path", "/srv/d.img", "--num-queues", "8"})
		},
	} {
		err := fn()
		if err == nil {
			t.Errorf("%s: live VM without device/ports accepted", name)
			continue
		}
		if name == "drive num-queues" {
			// Hotplug-ports guard fires first on this VM; either
			// pre-check naming the blocker is correct here.
			if !strings.Contains(err.Error(), "pcie_hotplug_ports") && !strings.Contains(err.Error(), "num-queues") {
				t.Errorf("%s: error does not name blocker: %v", name, err)
			}
			continue
		}
		if strings.Contains(name, "add") || strings.Contains(name, "attach") {
			if !strings.Contains(err.Error(), "pcie_hotplug_ports") {
				t.Errorf("%s: error must name pcie_hotplug_ports: %v", name, err)
			}
		}
	}
	// Balloon error names the missing device.
	if err := BalloonCmd([]string{"resize", "live1", "--target", "64"}); err == nil ||
		!strings.Contains(err.Error(), "no balloon device") {
		t.Fatalf("balloon resize err = %v", err)
	}
	// Vsock connect with vsock disabled names the device.
	novsock := &KotoVM{Name: "live2", State: "running", CPUs: 1, MemoryMiB: 256, VsockDisabled: true, PID: fakeSupervisor(t, "live2")}
	writeRecord(t, novsock)
	if err := VsockCmd([]string{"connect", "live2", "52"}, Cmds{}); err == nil ||
		!strings.Contains(err.Error(), "no vsock device") {
		t.Fatalf("vsock connect err = %v", err)
	}
	// Stopped VM: set commands configure for next boot, no guard.
	stopped := &KotoVM{Name: "stop1", State: "created", CPUs: 2, MemoryMiB: 512}
	writeRecord(t, stopped)
	if err := BalloonCmd([]string{"set", "stop1", "--target", "64"}); err != nil {
		t.Fatalf("stopped balloon set: %v", err)
	}
	if err := PmemCmd([]string{"add", "stop1", "--id", "p0", "--path", "/srv/p.img"}); err != nil {
		t.Fatalf("stopped pmem add: %v", err)
	}
	// num_queues > vcpus rejected even stopped.
	if err := DriveCmd([]string{"attach", "stop1", "--id", "d0", "--path", "/srv/d.img", "--num-queues", "8"}); err == nil ||
		!strings.Contains(err.Error(), "num-queues") {
		t.Fatalf("drive num-queues err = %v", err)
	}
}
