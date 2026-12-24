package image

import "testing"

func TestDistrolessExplicitPullScheme(t *testing.T) {
	if got := ResolveDistrolessRef("oci://distroless/static"); got != "oci://gcr.io/distroless/static-debian12:nonroot" {
		t.Fatalf("got %s", got)
	}
	if !IsDistrolessRef("oci://distroless/static") || !IsDistrolessRef("oci://gcr.io/distroless/cc-debian12:nonroot") {
		t.Fatal("oci:// distroless not detected")
	}
}
