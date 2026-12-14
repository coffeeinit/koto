package image

import "sort"

// VMRef is the name and image of one VM. The caller builds these from the vm package.
// Keeping this type here avoids an import cycle: vm imports image, not the other way.
type VMRef struct {
	Name  string
	Image string
}

// Deps gives the image commands the VM data they need.
type Deps struct {
	// VMs returns every VM, sorted by name. Nil means no VMs.
	VMs func() []VMRef
}

func (d Deps) vms() []VMRef {
	if d.VMs == nil {
		return nil
	}
	out := d.VMs()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
