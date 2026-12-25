package vm

import (
	"testing"

	"github.com/coffeeinit/koto/internal/image"
)

// network-interfaces[] hydration: eth0 host_dev_name becomes the
// VM's TAP name, extra interfaces land on ExtraInterfaces (boot
// PUTs each), same-id extras are replaced not duplicated.
func TestApplyYMLNetworkInterfaces(t *testing.T) {
	v := &KotoVM{Name: "app", CPUs: 2, MemoryMiB: 512, Enclave: &EnclaveConfig{Enabled: true}, ExtraInterfaces: []VMInterface{{ID: "eth1", HostDev: "old-tap", Network: "back", IP: "10.0.0.5", Prefix: 24}}}
	s := image.YMLRunProfile{Firecracker: &image.YMLFirecracker{
		NetworkInterface: &image.YMLFCNetIface{IfaceID: "eth0", HostDevName: "tap-app0", MTU: 9000},
		NetworkInterfaces: []image.YMLFCNetIface{
			{IfaceID: "eth0", HostDevName: "tap-app0", MTU: 9000},
			{IfaceID: "eth1", HostDevName: "tap-app1", MTU: 1500, DmbSizeMiB: 2},
			{IfaceID: "eth2", HostDevName: "tap-app2"},
		},
	}}
	if err := ApplyYMLRunProfile(v, s, YMLHydrateOpts{}); err != nil {
		t.Fatal(err)
	}
	if v.TapName() != "tap-app0" || v.Eth0MTU != 9000 {
		t.Errorf("eth0: tap=%q mtu=%d", v.TapName(), v.Eth0MTU)
	}
	if len(v.ExtraInterfaces) != 2 {
		t.Fatalf("extras = %+v, want eth1+eth2", v.ExtraInterfaces)
	}
	e1 := v.ExtraInterfaces[0]
	if e1.ID != "eth1" || e1.HostDev != "tap-app1" || e1.MTU != 1500 ||
		e1.DmbSizeMiB != 2 || e1.Network != "back" || e1.IP != "10.0.0.5" {
		t.Errorf("eth1 replaced but plumbing kept: %+v", e1)
	}
	if v.ExtraInterfaces[1].ID != "eth2" || v.ExtraInterfaces[1].HostDev != "tap-app2" {
		t.Errorf("eth2: %+v", v.ExtraInterfaces[1])
	}
	// No override: generated TAP name.
	if got := (&KotoVM{Name: "app"}).TapName(); got == "" || got == "tap-app0" {
		t.Errorf("generated tap = %q", got)
	}
}
