package state

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// CloneIdentity is the fresh per-VM identity a cloned VM must get
// instead of inheriting the source VM's. Hostname/MAC/IP are reset
// by the clone command itself; this covers the fields a plain
// record copy would silently carry over: machine-id, vsock guest
// CID and the RNG seed. SSH host keys and the baked machine-id
// inside the rootfs are stripped at image pack time
// (image.ReseedRootfsIdentity) so the guest regenerates them.
type CloneIdentity struct {
	Hostname   string // the clone's name
	MachineID  string // 32 lowercase hex chars (systemd format)
	MAC        string // eth0 MAC, same derivation as vm.MacFor
	VsockCID   int    // smallest unused guest CID >= 3
	RandomSeed []byte // 32 fresh bytes for the guest RNG seed
}

// NewCloneIdentity mints a fresh identity for a clone named name.
// usedCIDs holds the vsock guest CIDs of existing VMs (nil is
// fine); the clone gets the smallest CID >= 3 not in use, so two
// clones never share a CID on the host.
func NewCloneIdentity(name string, usedCIDs map[int]bool) (CloneIdentity, error) {
	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return CloneIdentity{}, fmt.Errorf("clone identity machine-id: %w", err)
	}
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		return CloneIdentity{}, fmt.Errorf("clone identity random seed: %w", err)
	}
	return CloneIdentity{
		Hostname:   name,
		MachineID:  hex.EncodeToString(idBytes[:]),
		MAC:        MACForName(name),
		VsockCID:   NextVsockCID(usedCIDs),
		RandomSeed: seed,
	}, nil
}

// NextVsockCID returns the smallest guest CID >= 3 not in used.
// CIDs 0-2 are reserved (hypervisor/host); Firecracker requires
// guest_cid >= 3.
func NextVsockCID(used map[int]bool) int {
	cid := 3
	for used[cid] {
		cid++
	}
	return cid
}

// MACForName returns the stable locally-administered MAC for a VM
// name. It must stay identical to vm.MacFor so a clone's MAC is
// the same whether the clone command or this helper assigns it.
func MACForName(name string) string {
	h := sha256.Sum256([]byte("koto-mac:" + name))
	return fmt.Sprintf("AA:FC:00:%02X:%02X:%02X", h[0], h[1], h[2])
}

// MACForInterface returns the MAC for a clone's extra interface
// (ethN, N >= 1), matching the "<name>-eth<N>" derivation used at
// create time, so cloned extra interfaces do not keep the source
// VM's MACs.
func MACForInterface(name string, idx int) string {
	return MACForName(fmt.Sprintf("%s-eth%d", name, idx))
}
