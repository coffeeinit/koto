package apply

import (
	"os"
	"path/filepath"
	"sort"

	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/vm"
	"github.com/coffeeinit/koto/internal/volume"
)

// scaleDownExtras returns existing VMs that belong to a manifest
// service (project/service labels) but are numbered replicas
// beyond the desired count — e.g. shop-queue-001/002 still
// running after the manifest scaled queue 3 -> 1 (desired set is
// the bare shop-queue). They are not foreign VMs: preflight must
// not count them as extra volume writers / IP / port holders,
// because apply stops and removes them before starting the
// desired set. Their volumes are kept.
func scaleDownExtras(y *image.KotoYML, proj string, existing []*vm.KotoVM) map[string]image.YMLService {
	extras := map[string]image.YMLService{}
	for _, s := range y.Services {
		base := serviceVMName(proj, s.Name)
		desired := s.Replicas
		if desired < 1 {
			desired = 1
		}
		var names []string
		for _, v := range existing {
			if v.Labels["com.koto.project"] == proj && v.Labels["com.koto.service"] == s.Name {
				names = append(names, v.Name)
			}
		}
		_, remove := vm.ReplicaDelta(base, desired, names)
		for _, name := range remove {
			extras[name] = s
		}
	}
	return extras
}

func sortedKeysOf[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// squashfsSeedHasContent reports whether a seed directory holds
// real content (anything beyond placeholder .keep files).
func squashfsSeedHasContent(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || found {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if d.Name() == ".keep" || d.Name() == ".gitkeep" {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil && info.Size() > 0 {
			found = true
		}
		return nil
	})
	return found
}

// squashfsRecreateNeeded: an existing squashfs volume packed from
// an empty seed is a few KB. When the seed now has real content
// and no running/paused VM has the volume attached, apply can
// safely repack it instead of keeping the empty image forever.
// Manifest size: is not capacity for squashfs (packed content
// size), so size drift alone never triggers this.
func squashfsRecreateNeeded(existing *volume.Volume, seedDir string, attachedRunning bool) bool {
	if existing == nil || existing.EffectiveFormat() != "squashfs" || attachedRunning {
		return false
	}
	if existing.Size > 64<<10 {
		return false
	}
	return seedDir != "" && squashfsSeedHasContent(seedDir)
}
