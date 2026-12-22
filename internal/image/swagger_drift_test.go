package image

import (
	"os"
	"strings"
	"testing"
)

// Swagger drift guard (YAML side): every FullVmConfiguration key in
// the vendored official swagger must be accepted by the strict
// firecracker: allowlist, same-to-same. The fc-side guard
// (internal/fc/swagger_drift_test.go) covers structs and enums.
func TestSwaggerFullVmKeysAcceptedInFirecrackerBlock(t *testing.T) {
	data, err := os.ReadFile("../fc/testdata/firecracker.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	inDef, inProps := false, false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		switch {
		case indent == 2:
			inDef = trimmed == "FullVmConfiguration:"
			inProps = false
		case inDef && indent == 4:
			inProps = trimmed == "properties:"
		case inDef && inProps && indent == 6 && strings.HasSuffix(trimmed, ":"):
			keys = append(keys, strings.TrimSuffix(trimmed, ":"))
		}
	}
	if len(keys) != 15 {
		t.Fatalf("FullVmConfiguration keys = %v, want 15 (vendored swagger changed?)", keys)
	}
	allowed := map[string]bool{}
	for _, k := range firecrackerKeys {
		allowed[k] = true
	}
	for _, key := range keys {
		if !allowed[key] {
			t.Errorf("FullVmConfiguration key %q not in firecracker: strict allowlist", key)
		}
		// And the strict checker must not call it unknown (nested
		// shape issues with the dummy value are fine).
		dummy := any(map[string]any{})
		switch key {
		case "drives", "network-interfaces", "pmem", "device-passthrough":
			dummy = []any{map[string]any{}}
		}
		for _, issue := range checkFirecracker("firecracker", map[string]any{key: dummy}) {
			if strings.Contains(issue, "unknown key") {
				t.Errorf("firecracker.%s rejected: %s", key, issue)
			}
		}
	}
}
