package image

// Distroless image type: from: distroless/static (alias) or the full
// gcr.io/distroless/... ref. Distroless images have no shell, no
// package manager, no libc tools — copy a prebuilt artifact in.
// Defaults: nonroot user 65532:65532, squashfs read-only rootfs,
// label org.koto.image-type=distroless. The :debug variants (busybox
// shell) are accepted only when written explicitly.

import "strings"

// distrolessAliases maps short names to current gcr.io/distroless
// debian12 nonroot images.
var distrolessAliases = map[string]string{
	"distroless/static":   "gcr.io/distroless/static-debian12:nonroot",
	"distroless/base":     "gcr.io/distroless/base-debian12:nonroot",
	"distroless/cc":       "gcr.io/distroless/cc-debian12:nonroot",
	"distroless/python3":  "gcr.io/distroless/python3-debian12:nonroot",
	"distroless/nodejs22": "gcr.io/distroless/nodejs22-debian12:nonroot",
	"distroless/nodejs":   "gcr.io/distroless/nodejs22-debian12:nonroot",
	"distroless/java21":   "gcr.io/distroless/java21-debian12:nonroot",
	"distroless/java":     "gcr.io/distroless/java21-debian12:nonroot",
}

// ResolveDistrolessRef expands a distroless alias to its full ref.
// A trailing :debug on an alias selects the debug variant explicitly,
// e.g. distroless/static:debug -> ...static-debian12:debug-nonroot.
// Non-distroless refs return unchanged.
func ResolveDistrolessRef(from string) string {
	f := strings.TrimSpace(from)
	// Preserve explicit-pull scheme: oci://distroless/static ->
	// oci://gcr.io/distroless/static-debian12:nonroot
	for _, scheme := range []string{"oci://", "docker://"} {
		if strings.HasPrefix(f, scheme) {
			return scheme + ResolveDistrolessRef(strings.TrimPrefix(f, scheme))
		}
	}
	if full, ok := distrolessAliases[f]; ok {
		return full
	}
	if strings.HasSuffix(f, ":debug") {
		if full, ok := distrolessAliases[strings.TrimSuffix(f, ":debug")]; ok {
			return strings.Replace(full, ":nonroot", ":debug-nonroot", 1)
		}
	}
	return from
}

// IsDistrolessRef reports whether from names a distroless base
// (alias or full gcr.io/distroless ref).
func IsDistrolessRef(from string) bool {
	f := strings.TrimSpace(from)
	f = strings.TrimPrefix(strings.TrimPrefix(f, "oci://"), "docker://")
	if _, ok := distrolessAliases[f]; ok {
		return true
	}
	if strings.HasSuffix(f, ":debug") {
		if _, ok := distrolessAliases[strings.TrimSuffix(f, ":debug")]; ok {
			return true
		}
	}
	return strings.HasPrefix(f, "gcr.io/distroless/")
}
