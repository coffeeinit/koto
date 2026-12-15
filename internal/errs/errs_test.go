package errs

import (
	"errors"
	"strings"
	"testing"
)

func TestExitCodesAndHelpers(t *testing.T) {
	e := Fail(ExitUsage, "bad %s", "arg")
	if CodeOf(e) != ExitUsage {
		t.Fatalf("expected code %d, got %d", ExitUsage, CodeOf(e))
	}
	nf := NotFound("vm", "web")
	if CodeOf(nf) != ExitNotFound || !strings.Contains(nf.Error(), "web") {
		t.Fatalf("unexpected NotFound: %v", nf)
	}
	nb := NotBuilt("koto debug", "use exec")
	if CodeOf(nb) != ExitUsage || !strings.Contains(nb.Error(), "not built") {
		t.Fatalf("unexpected NotBuilt: %v", nb)
	}
	if CodeOf(errors.New("plain error")) != ExitFailed {
		t.Fatalf("expected ExitFailed for plain error")
	}
	if CodeOf(nil) != ExitOK {
		t.Fatalf("expected ExitOK for nil")
	}
}
