package image

import "github.com/coffeeinit/koto/internal/errs"

// RegistryRemoved is the plain error for registry commands removed
// from koto: no registry client, no push/pull/login/search. Users
// build their own image and import it locally.
func RegistryRemoved(cmd string) error {
	return errs.Fail(errs.ExitUsage,
		"koto %s was removed: koto has no registry. Build your own image and import it locally:\n"+
			"  koto build -f firecracker-build.yml -t name:tag .\n"+
			"  docker build -t name:tag . && docker save name:tag -o image.tar && koto import image.tar\n"+
			"  koto convert oci-dir:./layout -t name:tag   (or oci-archive:image.tar)", cmd)
}
