package main

import (
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/events"
	"github.com/coffeeinit/koto/internal/guestagent"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/jailer"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/security"
	"github.com/coffeeinit/koto/internal/snapshot"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/supervisor"
	"github.com/coffeeinit/koto/internal/vm"
)

func init() {
	vm.GrowFSHook = guestagent.GrowFS
	// Packer exec steps run in a throwaway builder microVM on KVM
	// hosts (labelled chroot fallback otherwise; KOTO_BUILDER_VM=0
	// opts out). See internal/image/builder_isolation.go.
	image.BuilderVMHook = supervisor.ExecutePackerPlanInBuilderVM
}

// vmCmds gives the VM package the functions that live in other packages.
// It is the only place where those packages are joined to the vm package.
func vmCmds() vm.Cmds {
	return vm.Cmds{
		StartVM:   supervisor.StartVM,
		Start:     supervisor.CmdStart,
		Stop:      supervisor.CmdStop,
		Restart:   supervisor.CmdRestart,
		Kill:      supervisor.CmdKill,
		Pause:     supervisor.CmdPause,
		Unpause:   supervisor.CmdUnpause,
		Wait:      supervisor.CmdWait,
		ForceKill: supervisor.KillProcess,
		Exec:      guestagent.CmdExec,
		CP:        guestagent.CmdCP,
		Stats:     guestagent.CmdStats,
		Top:       guestagent.CmdTop,
		Health:    guestagent.CmdHealth,
		Events: func(rest []string) error {
			return events.CommandAt(state.StatePath("events.log"), rest)
		},
		Snapshot: func(rest []string) error { return snapshot.Group(rest, snapshotHooks()) },
		Jailer:   func(rest []string) error { return jailer.Group(rest, jailerHooks()) },
	}
}

// snapshotHooks gives the snapshot package the VM records and the restore network setup.
func snapshotHooks() snapshot.Hooks {
	return snapshot.Hooks{
		Load: func(name string) (*snapshot.VMInfo, error) {
			v, err := vm.Load(name)
			if err != nil {
				return nil, err
			}
			return &snapshot.VMInfo{
				Name: v.Name, State: v.State, Image: v.Image,
				CPUs: v.CPUs, MemoryMiB: v.MemoryMiB, Network: v.Network, IP: v.IP, Passthrough: len(v.Passthrough),
			}, nil
		},
		Names: func() []string {
			var out []string
			for _, v := range vm.List() {
				out = append(out, v.Name)
			}
			return out
		},
		PrepareRestore: prepareRestore,
	}
}

// prepareRestore brings up the host network of a stopped VM before its supervisor starts.
func prepareRestore(name string) error {
	v, err := vm.Load(name)
	if err != nil {
		return err
	}
	if v.Network == "none" {
		return nil
	}
	n, err := network.Load(v.Network)
	if err != nil {
		return err
	}
	if err := network.HostSetup(n); err != nil {
		return err
	}
	// Jailed Firecracker needs a tap owned by the jailer uid/gid;
	// mirror the supervisor spec resolution (sidecar, then record).
	var spec jailer.Spec
	if loaded, lerr := jailer.LoadSpec(v.Name); lerr == nil && loaded.Enabled {
		spec = loaded
	}
	if v.Jailer != nil && v.Jailer.Enabled {
		spec = *v.Jailer
	}
	tapUID, tapGID := 0, 0
	if spec.Enabled {
		tapUID, tapGID = spec.UID, spec.GID
		if tapUID <= 0 {
			tapUID = 1000
		}
		if tapGID <= 0 {
			tapGID = 1000
		}
	}
	if err := network.VMNetUp(v.TapName(), n.Bridge, tapUID, tapGID); err != nil {
		return err
	}
	ports, err := network.PortsUp(v.Ports, v.IP, n)
	if err != nil {
		return err
	}
	v.Ports = ports
	return vm.Save(v)
}

// jailerHooks gives the jailer package the VM check and the start and stop commands.
func jailerHooks() jailer.Hooks {
	return jailer.Hooks{
		Exists: func(name string) error {
			_, err := vm.Load(name)
			return err
		},
		Start: supervisor.CmdStart,
		Stop:  supervisor.CmdStop,
	}
}

// imageDeps gives the image package the VM names and images it needs for prune and rmi.
func imageDeps() image.Deps {
	return image.Deps{
		VMs: func() []image.VMRef {
			var out []image.VMRef
			for _, v := range vm.List() {
				out = append(out, image.VMRef{Name: v.Name, Image: v.Image})
			}
			return out
		},
	}
}

// securityHooks connects koto security check with active VMs and network isolation rules.
func securityHooks() security.Hooks {
	return security.Hooks{
		VMs: func() []security.VMView {
			var out []security.VMView
			for _, v := range vm.List() {
				var ports []string
				for _, p := range v.Ports {
					ports = append(ports, p.String())
				}
				out = append(out, security.VMView{
					Name:          v.Name,
					State:         v.State,
					JailerEnabled: v.Jailer != nil && v.Jailer.Enabled,
					SeccompMode:   v.SeccompMode,
					ExposedPorts:  ports,
				})
			}
			return out
		},
		Images: func() []security.ImageView {
			var out []security.ImageView
			for _, img := range image.ListImages() {
				v := security.ImageView{Name: img.Ref().String()}
				if img.Config.Policy != nil {
					v.HasPolicy = true
					v.Default = img.Config.Policy.Default
					v.AllowOut = img.Config.Policy.AllowOut
				}
				out = append(out, v)
			}
			return out
		},
		Networks: func() []security.NetworkView {
			var out []security.NetworkView
			for _, n := range network.List() {
				out = append(out, security.NetworkView{
					Name:             n.Name,
					IsolateLocalhost: network.EffectiveIsolateLocalhost(n),
					Outbound:         network.EffectiveOutbound(n),
					InboundDefault:   network.EffectiveInboundDefault(n),
				})
			}
			return out
		},
	}
}

// keep errs referenced for future wiring helpers
var _ = errs.ExitOK
