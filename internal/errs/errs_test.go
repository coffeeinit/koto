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

func TestNotFoundPerKindHintAndAmbiguous(t *testing.T) {
	for kind, want := range map[string]string{
		"vm": "koto ps -a", "volume": "koto volume ls", "network": "koto network ls",
		"kernel": "koto kernel ls", "snapshot": "koto snapshot ls", "image": "koto images",
	} {
		err := NotFound(kind, "nope")
		if CodeOf(err) != ExitNotFound || !strings.Contains(err.Error(), want) {
			t.Errorf("%s hint: %v", kind, err)
		}
	}
	amb := Ambiguous("vm", "abcd", []string{"a (abcd11111111)", "b (abcd22222222)"})
	if !IsAmbiguous(amb) || CodeOf(amb) != ExitFailed ||
		!strings.Contains(amb.Error(), "ambiguous") || !strings.Contains(amb.Error(), "a (") {
		t.Fatalf("ambiguous: %v code=%d", amb, CodeOf(amb))
	}
	if IsAmbiguous(NotFound("vm", "x")) {
		t.Fatal("NotFound must not read as ambiguous")
	}
}
