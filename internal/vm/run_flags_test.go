package vm

import "testing"

func TestValidCPUSet(t *testing.T) {
	for _, ok := range []string{"0", "0,2", "0-3", "0,2-3,7"} {
		if !validCPUSet(ok) {
			t.Errorf("validCPUSet(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "a", "3-1", "0-", "-1", "0,,1", "99999"} {
		if validCPUSet(bad) {
			t.Errorf("validCPUSet(%q) = true", bad)
		}
	}
}
