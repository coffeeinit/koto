package fc

import "testing"

func TestSanitizeID(t *testing.T) {
	for in, want := range map[string]string{
		"api-data": "api_data", "eth0": "eth0", "a.b-c": "a_b_c", "": "dev",
	} {
		if got := SanitizeID(in); got != want || !ValidID(got) {
			t.Errorf("SanitizeID(%q) = %q, want %q", in, got, want)
		}
	}
	if ValidID("api-data") || ValidID("") {
		t.Fatal("hyphen/empty ids must be invalid")
	}
}
