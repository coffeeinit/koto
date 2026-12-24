package network

import "testing"

func TestParseNetworkingBlock(t *testing.T) {
	ok := []struct {
		nw   map[string]any
		mode string
	}{
		{map[string]any{"mode": "deny"}, NetworkingDeny},
		{map[string]any{}, NetworkingDeny},
		{map[string]any{"allow_out": []any{"pypi.org:443"}}, NetworkingAllowlist},
		{map[string]any{"mode": "allowlist", "allow_in": []any{"10.0.0.0/8:8080"}}, NetworkingAllowlist},
		{map[string]any{"mode": "allow-all"}, NetworkingAllowAll},
		{map[string]any{"mode": "allow-all", "allow_in": []any{"10.0.0.0/8:8080"}}, NetworkingAllowAll},
	}
	for _, tc := range ok {
		n, err := ParseNetworkingBlock(tc.nw, false)
		if err != nil || n.Mode != tc.mode {
			t.Errorf("%v: got %+v err %v, want mode %s", tc.nw, n, err, tc.mode)
		}
	}
	bad := []map[string]any{
		{"mode": "deny", "allow_out": []any{"pypi.org:443"}},
		{"mode": "allowlist"},
		{"mode": "allow-all", "allow_out": []any{"pypi.org:443"}},
		{"mode": "open"},
		{"mode": "deny", "bogus": "x"},
		{"mode": "allowlist", "allow_out": []any{"not a host!!"}},
	}
	for _, nw := range bad {
		if _, err := ParseNetworkingBlock(nw, false); err == nil {
			t.Errorf("%v: want error", nw)
		}
	}
	if _, err := ParseNetworkingBlock(map[string]any{"mode": "deny"}, true); err == nil {
		t.Error("legacy conflict: want error")
	}
	if got := ModeFor("nat", nil, nil); got != NetworkingAllowAll {
		t.Errorf("legacy nat -> %s", got)
	}
	if got := ModeFor("restricted", []string{"pypi.org:443"}, nil); got != NetworkingAllowlist {
		t.Errorf("legacy restricted -> %s", got)
	}
	if got := ModeFor("", nil, nil); got != NetworkingDeny {
		t.Errorf("legacy empty -> %s", got)
	}
}
