package fc

import (
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// Swagger drift guard. The vendored official swagger
// (testdata/firecracker.yaml, Apache-2.0, see its header) is the
// source of truth: every definition property must have an exact fc
// JSON tag (or a listed N/A), and every swagger enum must equal the
// hardcoded validation list. Replacing the vendored copy with a
// newer upstream swagger fails here until structs, enums and the
// counts below are updated in the same change — that is the point.

type swaggerDef struct {
	props []string
	enums map[string][]string // property name ("" = scalar def) -> values
}

// parseSwaggerDefinitions is a deliberately small line parser for
// the definitions: section only (zero deps; the full YAML grammar
// is not needed to extract definition/property/enum names).
func parseSwaggerDefinitions(t *testing.T, path string) map[string]*swaggerDef {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defs := map[string]*swaggerDef{}
	var cur *swaggerDef
	curProp := ""
	inDefs, inProps := false, false
	enumIndent := -1
	enumProp := ""
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		trimmed := strings.TrimSpace(line)
		if !inDefs {
			if line == "definitions:" {
				inDefs = true
			}
			continue
		}
		// Collect block enum items (- value) deeper than `enum:`.
		if enumIndent >= 0 {
			if indent > enumIndent && strings.HasPrefix(trimmed, "- ") {
				v := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")), `"'`)
				cur.enums[enumProp] = append(cur.enums[enumProp], v)
				continue
			}
			enumIndent = -1
		}
		switch {
		case indent == 2 && strings.HasSuffix(trimmed, ":"):
			name := strings.TrimSuffix(trimmed, ":")
			cur = &swaggerDef{enums: map[string][]string{}}
			defs[name] = cur
			curProp, inProps = "", false
		case cur == nil:
			// before first definition
		case indent == 4:
			inProps = trimmed == "properties:"
			if !inProps {
				curProp = ""
			}
			if strings.HasPrefix(trimmed, "enum:") {
				enumIndent, enumProp = indent, ""
				if flow := parseFlowEnum(trimmed); flow != nil {
					cur.enums[""] = flow
					enumIndent = -1
				}
			}
		case indent == 6 && inProps && strings.HasSuffix(trimmed, ":"):
			curProp = strings.TrimSuffix(trimmed, ":")
			cur.props = append(cur.props, curProp)
		case strings.HasPrefix(trimmed, "enum:") && curProp != "":
			enumIndent, enumProp = indent, curProp
			if flow := parseFlowEnum(trimmed); flow != nil {
				cur.enums[curProp] = flow
				enumIndent = -1
			}
		}
	}
	return defs
}

func parseFlowEnum(trimmed string) []string {
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "enum:"))
	if !strings.HasPrefix(rest, "[") {
		return nil
	}
	rest = strings.TrimSuffix(strings.TrimPrefix(rest, "["), "]")
	var out []string
	for _, v := range strings.Split(rest, ",") {
		out = append(out, strings.Trim(strings.TrimSpace(v), `"'`))
	}
	return out
}

func jsonTags(v any) []string {
	typ := reflect.TypeOf(v)
	var out []string
	for i := 0; i < typ.NumField(); i++ {
		tag := typ.Field(i).Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		out = append(out, strings.Split(tag, ",")[0])
	}
	sort.Strings(out)
	return out
}

func sortedCopy(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func TestSwaggerDriftDefinitionsAndEnums(t *testing.T) {
	// Pin the vendored copy to the release koto targets: a -dev
	// swagger (e.g. 1.20.0-dev) must not drift in unnoticed.
	raw, err := os.ReadFile("testdata/firecracker.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\n  version: 1.19.0\n") {
		t.Fatalf("vendored swagger is not Firecracker v1.19.0 (info.version); replace testdata/firecracker.yaml with the v1.19.0 tag copy")
	}
	defs := parseSwaggerDefinitions(t, "testdata/firecracker.yaml")

	// Counts pin the vendored version; update with the copy.
	totalProps := 0
	for _, d := range defs {
		totalProps += len(d.props)
	}
	if len(defs) != 52 || totalProps != 192 {
		t.Fatalf("swagger definitions = %d defs / %d properties, want 52/192 (vendored copy changed? update structs/enums/counts together)",
			len(defs), totalProps)
	}

	// Definition -> fc struct. Every property must be an exact JSON
	// tag, and every tag must be a swagger property (no extras).
	structs := map[string]any{
		"Balloon": Balloon{}, "BalloonUpdate": BalloonUpdate{},
		"BalloonStats": BalloonStats{}, "BalloonStartCmd": BalloonHintingStart{},
		"BalloonHintingStatus": BalloonHintingStatus{},
		"BalloonStatsUpdate":   BalloonStatsUpdate{},
		"BootSource":           BootSource{}, "CpuConfig": CpuConfig{},
		"CpuidLeafModifier": CpuidLeafModifier{}, "CpuidRegisterModifier": CpuidRegisterModifier{},
		"MsrModifier": MsrModifier{}, "ArmRegisterModifier": ArmRegisterModifier{},
		"VcpuFeatures": VcpuFeatures{}, "Drive": Drive{},
		"BlockTopology": DriveTopology{}, "Pmem": Pmem{},
		"EnclaveConfig": EnclaveConfig{}, "EnclaveNumaNode": EnclaveNumaNode{},
		"DevicePassthrough": DevicePassthrough{}, "Error": Error{},
		"FullVmConfiguration": FullVmConfiguration{},
		"InstanceActionInfo":  InstanceActionInfo{}, "InstanceInfo": InstanceInfo{},
		"Logger": Logger{}, "MachineConfiguration": MachineConfiguration{},
		"MemoryBackend": MemBackend{}, "Metrics": Metrics{},
		"MmdsConfig": MmdsConfig{}, "NetworkInterface": NetworkInterface{},
		"PartialDrive": DrivePatch{}, "PartialNetworkInterface": NetworkInterfacePatch{},
		"PartialPmem": PmemPatch{}, "RateLimiter": RateLimiter{},
		"SnapshotCreateParams": SnapshotCreateParams{}, "NetworkOverride": NetworkOverride{},
		"VsockOverride": VsockOverride{}, "DriveOverride": DriveOverride{},
		"PmemOverride": PmemOverride{}, "SnapshotLoadParams": SnapshotLoadParams{},
		"TokenBucket": TokenBucket{}, "Vm": VmState{},
		"EntropyDevice": EntropyDevice{}, "SerialDevice": SerialConfig{},
		"MemoryHotplugConfig": HotplugMemory{}, "MemoryHotplugSizeUpdate": HotplugMemoryUpdate{},
		"MemoryHotplugStatus": MemoryHotplugStatus{},
		"FirecrackerVersion":  FirecrackerVersion{}, "UnplugParams": UnplugParams{},
		"Vsock": Vsock{},
	}
	// Scalar/free-form definitions with no struct, by design.
	na := map[string]string{
		"CpuTemplate":        "scalar string enum (MachineConfiguration.CPUTemplate)",
		"DmbSizeMib":         "scalar integer (dmb_size_mib fields)",
		"MmdsContentsObject": "free-form object (mmds data map)",
	}
	for name, def := range defs {
		if reason, ok := na[name]; ok {
			if len(def.props) != 0 {
				t.Errorf("%s listed N/A (%s) but swagger now has properties %v", name, reason, def.props)
			}
			continue
		}
		st, ok := structs[name]
		if !ok {
			t.Errorf("swagger definition %s has no fc struct and no N/A entry (properties %v)", name, def.props)
			continue
		}
		if got, want := jsonTags(st), sortedCopy(def.props); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: fc JSON tags %v != swagger properties %v", name, got, want)
		}
	}
	for name := range structs {
		if _, ok := defs[name]; !ok {
			t.Errorf("fc struct mapped to %s, which is not in the vendored swagger", name)
		}
	}

	// Every swagger enum must equal its hardcoded validation list,
	// and every list here must still exist in the swagger.
	enums := map[string][]string{
		"CpuTemplate.":                       ValidCPUTemplates,
		"CpuidRegisterModifier.register":     CpuidRegisters,
		"Drive.cache_type":                   DriveCacheTypes,
		"Drive.io_engine":                    DriveIOEngines,
		"Drive.image_format":                 DriveImageFormats,
		"InstanceActionInfo.action_type":     InstanceActionTypes,
		"InstanceInfo.state":                 InstanceStates,
		"Logger.level":                       LogLevels,
		"MachineConfiguration.huge_pages":    HugePagesValues,
		"MemoryBackend.backend_type":         MemBackendTypes,
		"MmdsConfig.version":                 MmdsVersions,
		"SnapshotCreateParams.snapshot_type": SnapshotTypes,
		"SnapshotLoadParams.huge_pages":      SnapshotHugePagesValues,
		"Vm.state":                           VmStates,
	}
	seen := map[string]bool{}
	for defName, def := range defs {
		for prop, values := range def.enums {
			key := defName + "." + prop
			seen[key] = true
			list, ok := enums[key]
			if !ok {
				t.Errorf("swagger enum %s %v has no hardcoded validation list", key, values)
				continue
			}
			if got, want := sortedCopy(list), sortedCopy(values); !reflect.DeepEqual(got, want) {
				t.Errorf("enum %s: validation list %v != swagger %v", key, list, values)
			}
		}
	}
	for key := range enums {
		if !seen[key] {
			t.Errorf("validation list %s no longer exists in the vendored swagger", key)
		}
	}
}
