package image

import "github.com/coffeeinit/koto/internal/errs"

// RegistryRemoved is the plain error for koto-own-registry commands:
// koto runs no registry, so no push/login/logout/search/manifest.
// Pulling from public registries (docker.io, ghcr.io, ...) works:
// koto pull [REGISTRY/]REPO[:TAG].
func RegistryRemoved(cmd string) error {
	return errs.Fail(errs.ExitUsage,
		"koto %s was removed: koto has no registry of its own (no push/login/search).\n"+
			"Pull public images instead:  koto pull docker.io/library/alpine:latest\n"+
			"                               koto pull ghcr.io/owner/image:tag\n"+
			"Build your own:              koto build -f firecracker-build.yml -t name:tag .", cmd)
}
