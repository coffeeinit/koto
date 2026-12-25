package vm

import (
	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/snapshot"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/volume"
)

// SnapshotVMInfo is the snapshot package's view of one VM record.
// TrackDirtyPages must be populated here: diff snapshots require
// machine-config track_dirty_pages, and the snapshot package cannot
// import vm to read it itself.
func SnapshotVMInfo(v *KotoVM) *snapshot.VMInfo {
	return &snapshot.VMInfo{
		Name: v.Name, State: v.State, Image: v.Image,
		CPUs: v.CPUs, MemoryMiB: v.MemoryMiB, Network: v.Network, IP: v.IP,
		Passthrough: len(v.Passthrough), TrackDirtyPages: v.TrackDirtyPages,
	}
}

// NetworkHooks gives the network package the VM data and actions it needs.
func NetworkHooks() network.Hooks {
	return network.Hooks{
		VMs: func() []network.VMStatus {
			var out []network.VMStatus
			for _, v := range List() {
				out = append(out, network.VMStatus{Name: v.Name, Network: v.Network, IP: v.IP, State: v.State})
			}
			return out
		},
		Connect:          NetworkAttach,
		FirewallOverride: FirewallOverrideCmd,
	}
}

// VolumeHooks gives the volume package the VM data and actions it needs.
func VolumeHooks() volume.Hooks {
	return volume.Hooks{
		VMs: func() []volume.VMStatus {
			var out []volume.VMStatus
			for _, v := range List() {
				st := volume.VMStatus{Name: v.Name, State: v.State}
				for _, m := range v.Mounts {
					st.Volumes = append(st.Volumes, m.Volume)
				}
				out = append(out, st)
			}
			return out
		},
		Attach: VolumeAttach,
		Detach: VolumeDetach,
	}
}

// networkGroup runs koto network with the VM hooks.
func networkGroup(args []string) error { return network.Group(args, NetworkHooks()) }

// volumeGroup runs koto volume with the VM hooks.
func volumeGroup(args []string) error { return volume.Group(args, VolumeHooks()) }

// NetworkAttach connects a VM to a network (connect true) or disconnects it.
func NetworkAttach(netName, vmName string, connect bool) error {
	v, err := Load(vmName)
	if err != nil {
		return err
	}
	n, err := network.Load(netName)
	if err != nil {
		return err
	}
	verb := "disconnect"
	if connect {
		verb = "connect"
		if v.Network == n.Name {
			return errs.Fail(errs.ExitFailed, "vm %s is already on network %s", v.Name, n.Name)
		}
		if v.Network != "none" && v.Network != "" {
			if old, err := network.Load(v.Network); err == nil {
				old.Members = util.RemoveString(old.Members, v.Name)
				_ = network.Save(old)
			}
		}
		ip, err := network.NextFreeIP(n, usedIPs(n.Name))
		if err != nil {
			return err
		}
		v.Network, v.IP = n.Name, ip
		n.Members = util.AppendUnique(n.Members, v.Name)
	} else {
		if v.Network != n.Name {
			return errs.Fail(errs.ExitFailed, "vm %s is not on network %s", v.Name, n.Name)
		}
		v.Network, v.IP = "none", ""
		n.Members = util.RemoveString(n.Members, v.Name)
	}
	if err := saveOrFail(v); err != nil {
		return err
	}
	if err := network.Save(n); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	stateEvent("network", n.Name, verb, v.Name)
	util.Outf("%s", v.Name)
	if v.State == "running" || v.State == "paused" {
		util.Logf("note: restart vm %s to apply the network change", v.Name)
	}
	return nil
}

// VolumeAttach mounts a volume into a VM at dest.
func VolumeAttach(volName, vmName, dest string, readOnly bool) error {
	vol, err := volume.Load(volName)
	if err != nil {
		return err
	}
	volName = vol.Name // canonical: attach by ID prefix mounts the real volume
	v, err := Load(vmName)
	if err != nil {
		return err
	}
	if v.State == "starting" || v.State == "running" || v.State == "paused" {
		return errs.Fail(
			errs.ExitFailed,
			"stop vm %s before attaching volume %s",
			v.Name,
			volName,
		)
	}
	for _, m := range v.Mounts {
		if m.Volume == volName {
			return errs.Fail(errs.ExitFailed, "volume %s is already attached to %s at %s", volName, v.Name, m.Dest)
		}
		if m.Dest == dest {
			return errs.Fail(errs.ExitFailed, "something is already mounted at %s in %s", dest, v.Name)
		}
	}
	fsType := vol.EffectiveFormat()
	ro := readOnly || vol.ReadOnly || fsType == "squashfs"
	if !ro {
		for _, other := range VolumeAttachments(volName) {
			if other.Name != v.Name && (other.State == "starting" || other.State == "running" || other.State == "paused") {
				return errs.Fail(errs.ExitFailed, "volume %s is attached to running vm %s (ext4 is single-writer; use --read-only to share)", volName, other.Name)
			}
		}
	}
	v.Mounts = append(v.Mounts, VMMount{Volume: volName, Dest: dest, FSType: fsType, RO: ro})
	if err := saveOrFail(v); err != nil {
		return err
	}
	stateEvent("volume", volName, "attach", v.Name+":"+dest)
	util.Outf("%s", volName)
	if v.State == "running" || v.State == "paused" {
		util.Logf("note: restart vm %s to apply (Firecracker cannot hot-plug drives)", v.Name)
	}
	return nil
}

// VolumeDetach removes a volume mount from a VM.
func VolumeDetach(volName, vmName string) error {
	if vol, err := volume.Load(volName); err == nil {
		volName = vol.Name
	} else if errs.IsAmbiguous(err) {
		return err
	}
	v, err := Load(vmName)
	if err != nil {
		return err
	}
	found := false
	var kept []VMMount
	for _, m := range v.Mounts {
		if m.Volume == volName {
			found = true
			continue
		}
		kept = append(kept, m)
	}
	if !found {
		return errs.Fail(errs.ExitFailed, "volume %s is not attached to %s", volName, v.Name)
	}
	v.Mounts = kept
	if err := saveOrFail(v); err != nil {
		return err
	}
	stateEvent("volume", volName, "detach", v.Name)
	util.Outf("%s", volName)
	if v.State == "running" || v.State == "paused" {
		util.Logf("note: restart vm %s to apply", v.Name)
	}
	return nil
}

// Keep the cli import used when the helpers above are trimmed.
var _ = cli.NewFlags

// GrowFSHook is wired in wire.go to the guest agent grow-fs operation.
var GrowFSHook func(v *KotoVM, drive string) error
