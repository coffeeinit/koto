package apply

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/kernel"
	"github.com/coffeeinit/koto/internal/network"
	"github.com/coffeeinit/koto/internal/util"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

// preflightPaths lists every missing local path the manifest (and
// sibling build file) references — volume seeds, image copy/context,
// kernel files, env_files — before apply creates anything, so a
// broken example fails once with the full list instead of halfway.
func preflightPaths(y *image.KotoYML, file string) error {
	baseDir := filepath.Dir(file)
	var missing []string
	check := func(kind, name, p string, dir bool) {
		if p == "" || strings.Contains(p, "://") {
			return
		}
		full := p
		if !filepath.IsAbs(full) {
			full = filepath.Join(baseDir, p)
		}
		st, err := os.Stat(full)
		if err != nil || (dir && !st.IsDir()) {
			missing = append(missing, kind+" "+name+": "+p)
		}
	}
	checkImages := func(imgs []image.YMLImage, dir string) {
		saved := baseDir
		baseDir = dir
		for _, img := range imgs {
			check("image context", img.Name, img.Context, true)
			for _, cp := range img.Copy {
				check("image copy", img.Name, cp.Src, false)
			}
		}
		baseDir = saved
	}
	for _, v := range y.Volumes {
		check("volume seed", v.Name, v.Seed, true)
	}
	definedKernels := map[string]bool{}
	for _, k := range y.Kernels {
		definedKernels[k.Name] = true
		if _, err := kernel.Load(k.Name); err == nil {
			continue
		}
		if k.Path != "" {
			check("kernel", k.Name, k.Path, false)
		} else if k.URL == "" && (k.SHA256 != "" || k.Version != "") {
			missing = append(missing, "kernel "+k.Name+": no path: or url:")
		}
	}
	for _, s := range y.Services {
		for _, f := range s.EnvFile {
			check("service env_file", s.Name, f, false)
		}
		check("service build", s.Name, s.BuildContext, true)
		if s.Kernel != "" && !definedKernels[s.Kernel] {
			if _, err := kernel.Load(s.Kernel); err != nil {
				// Path-like or named-but-undefined: either way apply
				// would fail at VM start; list it now.
				if strings.ContainsAny(s.Kernel, "/.") {
					check("service kernel", s.Name, s.Kernel, false)
				} else {
					missing = append(missing, "service kernel "+s.Name+": "+s.Kernel+" (not in kernels: and not installed)")
				}
			}
		}
		if s.Firecracker != nil && s.Firecracker.Boot != nil {
			check("service kernel", s.Name, s.Firecracker.Boot.KernelImagePath, false)
			check("service initrd", s.Name, s.Firecracker.Boot.InitrdPath, false)
		}
		check("service initrd", s.Name, s.Initrd, false)
		// Drive/pmem backing: volume-backed (declared or existing)
		// or a real host file. Koto is a Firecracker CLI: it never
		// creates drive files, so a missing path_on_host is a plain
		// preflight error with the fix, not a mid-apply failure.
		declared := map[string]bool{}
		for _, v := range y.Volumes {
			declared[v.Name] = true
		}
		checkDevice := func(kind, id, vol, path string) {
			if vol != "" {
				if !declared[vol] {
					if _, err := volume.Load(vol); err != nil {
						missing = append(missing, kind+" "+s.Name+"/"+id+": volume "+vol+" (declare it under volumes: or create it: koto volume create "+vol+")")
					}
				}
				return
			}
			if path == "" {
				return
			}
			full := path
			if !filepath.IsAbs(full) {
				full = filepath.Join(baseDir, path)
			}
			if st, err := os.Stat(full); err != nil || (!st.Mode().IsRegular() && st.Mode()&os.ModeDevice == 0) {
				missing = append(missing, kind+" "+s.Name+"/"+id+": path_on_host "+path+" does not exist (create the file first, or use volume: NAME pointing at a declared volume; koto never creates drive files)")
			}
		}
		for _, d := range s.Drives {
			checkDevice("drive", d.ID, d.Volume, d.Path)
		}
		for _, pm := range s.Pmem {
			checkDevice("pmem", pm.ID, pm.Volume, pm.Path)
		}
	}
	for _, d := range y.DefaultRun.Drives {
		if d.Volume == "" && d.Path != "" {
			check("drive path_on_host", d.ID, d.Path, false)
		}
	}
	for _, pm := range y.DefaultRun.Pmem {
		if pm.Volume == "" && pm.Path != "" {
			check("pmem path_on_host", pm.ID, pm.Path, false)
		}
	}
	checkImages(y.Images, baseDir)
	if bf := siblingBuildFile(file); bf != "" {
		if by, err := image.LoadKotoYML(bf); err == nil {
			checkImages(by.Images, filepath.Dir(bf))
		}
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	missing = slices.Compact(missing)
	return errs.Fail(errs.ExitUsage, "apply preflight: %d missing path(s), nothing created:\n  %s", len(missing), strings.Join(missing, "\n  "))
}

// preflightConflicts validates the whole manifest against itself
// and against existing host state before apply (or --dry-run)
// creates anything: expanded replica VM name duplicates, adopt
// checks (an existing VM with the target name must carry this
// project/service labels), per-replica volume name collisions,
// duplicate static IP / host port / MAC / host_dev / vsock CID,
// depends_on cycles and missing references, multiple writers of a
// writable volume (declared, undeclared, or via replicas) or drive
// path_on_host, and network/volume/kernel drift. Warnings are
// non-fatal drift and unused sections; problems abort with the
// full list, nothing created.
func preflightConflicts(y *image.KotoYML, file string) (warnings []string, err error) {
	proj := projectPrefix(y, file)
	baseDir := filepath.Dir(file)
	var problems []string
	problem := func(format string, a ...any) {
		problems = append(problems, fmt.Sprintf(format, a...))
	}

	// Duplicate declared names.
	dupCheck := func(kind string, names []string) {
		seen := map[string]bool{}
		for _, n := range names {
			if n == "" {
				continue
			}
			if seen[n] {
				problem("duplicate %s %q in manifest", kind, n)
			}
			seen[n] = true
		}
	}
	var svcNames, netNames, volNames, kernNames, imgNames []string
	for _, s := range y.Services {
		svcNames = append(svcNames, s.Name)
	}
	for _, n := range y.Networks {
		netNames = append(netNames, n.Name)
	}
	for _, v := range y.Volumes {
		volNames = append(volNames, v.Name)
	}
	for _, k := range y.Kernels {
		kernNames = append(kernNames, k.Name)
	}
	for _, img := range y.Images {
		imgNames = append(imgNames, img.Name)
	}
	dupCheck("service", svcNames)
	dupCheck("network", netNames)
	dupCheck("volume", volNames)
	dupCheck("kernel", kernNames)
	dupCheck("image", imgNames)

	// depends_on: cycle (printed), missing (referrer + known),
	// map-form error — all from orderServices.
	if _, oerr := orderServices(y.Services); oerr != nil {
		problem("%v", oerr)
	}

	declaredVols := map[string]image.YMLVolume{}
	for _, v := range y.Volumes {
		declaredVols[v.Name] = v
	}
	existingVMs := vm.List()
	existingByName := map[string]*vm.KotoVM{}
	for _, v := range existingVMs {
		existingByName[v.Name] = v
	}
	// Scale-down extras: numbered replicas of a manifest service
	// beyond the desired count. Apply stops/removes them before
	// starting the desired set, so they are not foreign holders
	// of volumes/IPs/ports and must not false-conflict re-apply
	// (queue 3 -> 1 with shop-queue-001/002 still running).
	extras := scaleDownExtras(y, proj, existingVMs)
	for _, name := range sortedKeysOf(extras) {
		s := extras[name]
		desired := s.Replicas
		if desired < 1 {
			desired = 1
		}
		warnings = append(warnings, fmt.Sprintf("scale-down: vm %s (service %s, replicas: %d) will be stopped and removed; its volumes are kept", name, s.Name, desired))
	}

	// Expanded VM names + adopt check.
	expanded := map[string]string{} // vm name -> service
	for _, s := range y.Services {
		if s.Image == "" && s.BuildContext == "" && y.Koto != 0 {
			problem("service %s needs an image", s.Name)
		}
		for _, vmName := range vm.ReplicaNames(serviceVMName(proj, s.Name), s.Replicas) {
			if other, dup := expanded[vmName]; dup {
				problem("vm name %q is produced by both service %s and service %s (replica expansion collides); rename a service", vmName, other, s.Name)
				continue
			}
			expanded[vmName] = s.Name
			if existing, ok := existingByName[vmName]; ok {
				if existing.Labels["com.koto.project"] != proj || existing.Labels["com.koto.service"] != s.Name {
					problem("vm %q already exists but is not managed by project %q service %q (labels com.koto.project=%q com.koto.service=%q); refusing to adopt it — rename the project/service or koto rm %s first",
						vmName, proj, s.Name, existing.Labels["com.koto.project"], existing.Labels["com.koto.service"], vmName)
				}
			}
		}
	}

	// Static IPs, host ports, MACs, host_devs, vsock CIDs.
	ipClaims := map[string]string{}
	var portClaims []struct {
		pm    network.PortMap
		owner string
	}
	macClaims := map[string]string{}
	devClaims := map[string]string{}
	cidClaims := map[int]string{}
	claimStr := func(kind string, claims map[string]string, key, owner string) {
		if prev, dup := claims[key]; dup && prev != owner {
			problem("duplicate %s %s: claimed by both %s and %s", kind, key, prev, owner)
			return
		}
		claims[key] = owner
	}
	for _, s := range y.Services {
		owner := "service " + s.Name
		if s.IP != "" {
			netName := errs.DefaultNetworkName
			if len(s.Networks) > 0 {
				netName = s.Networks[0]
			}
			if s.Replicas > 1 {
				problem("service %s: static ip %s with replicas: %d gives every replica the same IP; drop ip: or replicas:", s.Name, s.IP, s.Replicas)
			}
			claimStr("static IP on network "+netName, ipClaims, netName+"/"+s.IP, owner)
		}
		if len(s.Ports) > 0 && s.Replicas > 1 {
			problem("service %s: published ports %v with replicas: %d collide on the host; publish from a single-replica service", s.Name, s.Ports, s.Replicas)
		}
		for _, p := range s.Ports {
			pm, perr := network.ParsePort(p)
			if perr != nil {
				problem("service %s: %v", s.Name, perr)
				continue
			}
			for _, prev := range portClaims {
				if prev.owner != owner && network.PortsConflict(prev.pm, pm) {
					problem("duplicate host port %s: claimed by both %s and %s", pm.String(), prev.owner, owner)
				}
			}
			portClaims = append(portClaims, struct {
				pm    network.PortMap
				owner string
			}{pm, owner})
		}
		macs, devs, cid := serviceNetIdentity(s)
		if s.Replicas > 1 && len(macs) > 0 {
			problem("service %s: explicit guest_mac %v with replicas: %d gives every replica the same MAC; drop guest_mac or replicas:", s.Name, macs, s.Replicas)
		}
		if s.Replicas > 1 && len(devs) > 0 {
			problem("service %s: explicit host_dev_name %v with replicas: %d gives every replica the same host device; drop host_dev_name or replicas:", s.Name, devs, s.Replicas)
		}
		if s.Replicas > 1 && cid > 0 {
			problem("service %s: explicit vsock guest_cid %d with replicas: %d gives every replica the same CID; drop guest_cid or replicas:", s.Name, cid, s.Replicas)
		}
		for _, mac := range macs {
			claimStr("guest MAC", macClaims, strings.ToUpper(mac), owner)
		}
		for _, dev := range devs {
			claimStr("host_dev_name", devClaims, dev, owner)
		}
		if cid > 0 {
			if prev, dup := cidClaims[cid]; dup && prev != owner {
				problem("duplicate vsock guest_cid %d: claimed by both %s and %s", cid, prev, owner)
			}
			cidClaims[cid] = owner
		}
	}
	// Existing foreign VMs (not part of this manifest) holding the
	// same IP/port/MAC/host_dev.
	for _, v := range existingVMs {
		if _, ours := expanded[v.Name]; ours {
			continue
		}
		if _, extra := extras[v.Name]; extra {
			continue
		}
		if v.IP != "" && v.Network != "" {
			if owner, dup := ipClaims[v.Network+"/"+v.IP]; dup {
				problem("static IP %s on network %s (%s) is already used by existing vm %s", v.IP, v.Network, owner, v.Name)
			}
		}
		if v.State != "running" && v.State != "starting" && v.State != "paused" {
			continue // exited VM holds no host port (IP/MAC checked above)
		}
		for _, pm := range v.Ports {
			for _, prev := range portClaims {
				if network.PortsConflict(prev.pm, pm) {
					problem("host port %s (%s) is already published by existing vm %s", pm.String(), prev.owner, v.Name)
				}
			}
		}
		if v.MAC != "" {
			if owner, dup := macClaims[strings.ToUpper(v.MAC)]; dup {
				problem("guest MAC %s (%s) is already used by existing vm %s", v.MAC, owner, v.Name)
			}
		}
		if v.Eth0HostDev != "" {
			if owner, dup := devClaims[v.Eth0HostDev]; dup {
				problem("host_dev_name %s (%s) is already used by existing vm %s", v.Eth0HostDev, owner, v.Name)
			}
		}
		for _, e := range v.ExtraInterfaces {
			if e.MAC != "" {
				if owner, dup := macClaims[strings.ToUpper(e.MAC)]; dup {
					problem("guest MAC %s (%s) is already used by existing vm %s", e.MAC, owner, v.Name)
				}
			}
			if e.HostDev != "" {
				if owner, dup := devClaims[e.HostDev]; dup {
					problem("host_dev_name %s (%s) is already used by existing vm %s", e.HostDev, owner, v.Name)
				}
			}
		}
	}

	// Writable volume / drive writers: ext4 and raw drive files are
	// single-writer. Count every expanded VM instance, including
	// undeclared volumes and replicas that do not get per-replica
	// volumes (undeclared, or drives).
	writers := map[string]map[string]bool{}
	writerLabel := map[string]string{}
	addWriters := func(key, label string, vmNames []string) {
		if writers[key] == nil {
			writers[key] = map[string]bool{}
			writerLabel[key] = label
		}
		for _, n := range vmNames {
			writers[key][n] = true
		}
	}
	volumeReadOnly := func(name string) bool {
		if spec, ok := declaredVols[name]; ok && spec.ReadOnly {
			return true
		}
		if vol, err := volume.Load(name); err == nil {
			return vol.ReadOnly || vol.EffectiveFormat() == "squashfs"
		}
		return false
	}
	for _, s := range y.Services {
		vmNames := vm.ReplicaNames(serviceVMName(proj, s.Name), s.Replicas)
		for _, mount := range s.Volumes {
			src, _, ro := parseVolumeMount(mount)
			if src == "" || ro || isHostPathSrc(src) || volumeReadOnly(src) {
				continue
			}
			addWriters("volume:"+src, "writable volume "+src, vmNames)
		}
		for _, d := range s.Drives {
			if d.ReadOnly {
				continue
			}
			if d.Volume != "" && !volumeReadOnly(d.Volume) {
				addWriters("volume:"+d.Volume, "writable volume "+d.Volume+" (drive)", vmNames)
			}
			if d.Path != "" {
				addWriters("path:"+cleanHostPath(baseDir, d.Path), "drive path_on_host "+d.Path, vmNames)
			}
		}
		for _, p := range s.Pmem {
			if p.ReadOnly {
				continue
			}
			if p.Volume != "" && !volumeReadOnly(p.Volume) {
				addWriters("volume:"+p.Volume, "writable volume "+p.Volume+" (pmem)", vmNames)
			}
			if p.Path != "" {
				addWriters("path:"+cleanHostPath(baseDir, p.Path), "pmem path "+p.Path, vmNames)
			}
		}
	}
	// A running foreign VM already writing the same volume/path.
	// Scale-down extras are excluded: apply removes them before
	// the desired replica mounts its (per-replica) volume.
	for _, v := range existingVMs {
		if _, ours := expanded[v.Name]; ours {
			continue
		}
		if _, extra := extras[v.Name]; extra {
			continue
		}
		if v.State != "starting" && v.State != "running" && v.State != "paused" {
			continue
		}
		for _, m := range v.Mounts {
			if m.RO {
				continue
			}
			if m.Volume != "" {
				if _, wanted := writers["volume:"+m.Volume]; wanted {
					addWriters("volume:"+m.Volume, writerLabel["volume:"+m.Volume], []string{v.Name + " (existing, running)"})
				}
			}
			if m.PathOnHost != "" {
				key := "path:" + cleanHostPath(baseDir, m.PathOnHost)
				if _, wanted := writers[key]; wanted {
					addWriters(key, writerLabel[key], []string{v.Name + " (existing, running)"})
				}
			}
		}
		for _, pm := range v.Pmem {
			if pm.ReadOnly {
				continue
			}
			if pm.Volume != "" {
				if _, wanted := writers["volume:"+pm.Volume]; wanted {
					addWriters("volume:"+pm.Volume, writerLabel["volume:"+pm.Volume], []string{v.Name + " (existing, running)"})
				}
			}
			if pm.PathOnHost != "" {
				key := "path:" + cleanHostPath(baseDir, pm.PathOnHost)
				if _, wanted := writers[key]; wanted {
					addWriters(key, writerLabel[key], []string{v.Name + " (existing, running)"})
				}
			}
		}
	}
	for key, set := range writers {
		if len(set) > 1 {
			names := make([]string, 0, len(set))
			for n := range set {
				names = append(names, n)
			}
			sort.Strings(names)
			problem("%s has %d writers (%s); ext4/raw drives are single-writer — mount :ro, or give each service/replica its own declared volume (koto never invents per-replica volumes)",
				writerLabel[key], len(names), strings.Join(names, ", "))
		}
	}

	// Network drift: subnet change is an error (cannot move a live
	// network under its members); the rest warns.
	for _, n := range y.Networks {
		existing, err := network.Load(n.Name)
		if err != nil {
			continue
		}
		if n.Subnet != "" {
			normal, _, serr := network.SubnetConfig(n.Subnet)
			if serr != nil {
				problem("network %s: %v", n.Name, serr)
			} else if normal != existing.Subnet {
				problem("network %s already exists with subnet %s, manifest wants %s; apply cannot change a subnet in place — koto network update %s --subnet %s (after disconnecting members) or rename the network",
					n.Name, existing.Subnet, normal, n.Name, normal)
			}
		}
		if n.Gateway != "" && n.Gateway != existing.Gateway {
			warnings = append(warnings, fmt.Sprintf("network %s gateway drift: existing %s, manifest %s (keeping existing)", n.Name, existing.Gateway, n.Gateway))
		}
		if n.Driver != "" && existing.Driver != "" && n.Driver != existing.Driver {
			warnings = append(warnings, fmt.Sprintf("network %s driver drift: existing %s, manifest %s (keeping existing)", n.Name, existing.Driver, n.Driver))
		}
		if n.Bridge != "" && n.Bridge != existing.Bridge {
			warnings = append(warnings, fmt.Sprintf("network %s bridge drift: existing %s, manifest %s (keeping existing)", n.Name, existing.Bridge, n.Bridge))
		}
		if n.MTU > 0 && n.MTU != existing.MTU {
			warnings = append(warnings, fmt.Sprintf("network %s mtu drift: existing %d, manifest %d (keeping existing)", n.Name, existing.MTU, n.MTU))
		}
		if len(n.DNS) > 0 && !sameStringSet(n.DNS, existing.DNS) {
			warnings = append(warnings, fmt.Sprintf("network %s dns drift: existing %v, manifest %v (keeping existing)", n.Name, existing.DNS, n.DNS))
		}
		if n.Outbound != "" && n.Outbound != network.EffectiveOutbound(existing) {
			warnings = append(warnings, fmt.Sprintf("network %s outbound drift: existing %s, manifest %s (keeping existing)", n.Name, network.EffectiveOutbound(existing), n.Outbound))
		}
		if n.Inbound != "" && n.Inbound != network.EffectiveInboundDefault(existing) {
			warnings = append(warnings, fmt.Sprintf("network %s inbound drift: existing %s, manifest %s (keeping existing)", n.Name, network.EffectiveInboundDefault(existing), n.Inbound))
		}
	}

	// Volume drift: format change is an error; size/read-only warn
	// (apply never resizes or reformats an existing volume).
	for _, v := range y.Volumes {
		if v.Name == "" {
			continue
		}
		existing, err := volume.Load(v.Name)
		if err != nil {
			continue
		}
		if v.Format != "" && !strings.EqualFold(v.Format, existing.EffectiveFormat()) {
			problem("volume %s already exists as %s, manifest wants format %s; apply cannot reformat it — rename the volume or koto volume rm %s first",
				v.Name, existing.EffectiveFormat(), v.Format, v.Name)
		}
		// Squashfs size is packed-content size, not capacity:
		// a seed of .keep packs to ~4KB and manifest size: does
		// not apply, so it is never drift (models 4KB vs 2G).
		if v.Size != "" && existing.EffectiveFormat() != "squashfs" {
			want, serr := util.ParseSize(v.Size)
			if serr != nil {
				problem("volume %s: %v", v.Name, serr)
			} else if existing.Size > 0 && want != existing.Size {
				warnings = append(warnings, fmt.Sprintf("volume %s size drift: existing %s, manifest %s (keeping existing; koto volume resize %s --size %s to grow)",
					v.Name, util.HumanSize(existing.Size), util.HumanSize(want), v.Name, v.Size))
			}
		}
		if v.ReadOnly != existing.ReadOnly {
			warnings = append(warnings, fmt.Sprintf("volume %s read_only drift: existing %v, manifest %v (keeping existing)", v.Name, existing.ReadOnly, v.ReadOnly))
		}
	}

	// Kernel drift: pinned sha256 mismatch fails before creation,
	// not after networks/volumes were made.
	for _, k := range y.Kernels {
		if existing, err := kernel.Load(k.Name); err == nil && k.SHA256 != "" && !sha256Matches(existing.Digest, k.SHA256) {
			problem("kernel %s already installed with digest %s, want sha256 %s (remove it first)", k.Name, existing.Digest, k.SHA256)
		}
	}

	for _, section := range y.Unused {
		warnings = append(warnings, fmt.Sprintf("section %q is not used by apply; ignoring it", section))
	}

	if len(problems) == 0 {
		return warnings, nil
	}
	sort.Strings(problems)
	problems = slices.Compact(problems)
	return warnings, errs.Fail(errs.ExitUsage, "apply preflight: %d conflict(s), nothing created:\n  %s",
		len(problems), strings.Join(problems, "\n  "))
}

// parseVolumeMount splits SRC:DST[:ro|rw]; src is "" when malformed.
func parseVolumeMount(mount string) (src, dst string, ro bool) {
	parts := strings.Split(mount, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return "", "", false
	}
	if len(parts) == 3 {
		ro = parts[2] == "ro"
	}
	return parts[0], parts[1], ro
}

func isHostPathSrc(src string) bool {
	return strings.HasPrefix(src, "/") || strings.HasPrefix(src, "./") ||
		strings.HasPrefix(src, "../") || strings.HasPrefix(src, "~/") || src == "."
}

func cleanHostPath(baseDir, p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(baseDir, p)
	}
	return filepath.Clean(p)
}

// serviceNetIdentity extracts explicit MACs, host_dev_names and the
// vsock guest CID a service pins in its firecracker: block.
func serviceNetIdentity(s image.YMLService) (macs, devs []string, cid int) {
	fc := s.Firecracker
	if fc == nil {
		return nil, nil, 0
	}
	if fc.NetworkInterface != nil {
		if fc.NetworkInterface.GuestMAC != "" {
			macs = append(macs, fc.NetworkInterface.GuestMAC)
		}
		if fc.NetworkInterface.HostDevName != "" {
			devs = append(devs, fc.NetworkInterface.HostDevName)
		}
	}
	for _, ni := range fc.NetworkInterfaces {
		if ni.GuestMAC != "" {
			macs = append(macs, ni.GuestMAC)
		}
		if ni.HostDevName != "" {
			devs = append(devs, ni.HostDevName)
		}
	}
	if fc.Vsock != nil && fc.Vsock.GuestCID > 0 && (fc.Vsock.Disabled == nil || !*fc.Vsock.Disabled) {
		cid = fc.Vsock.GuestCID
	}
	return macs, devs, cid
}
