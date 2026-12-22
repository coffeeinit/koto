package apply

import (
	"sort"

	"github.com/coffeeinit/koto/internal/image"
	"github.com/coffeeinit/koto/internal/vm"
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
