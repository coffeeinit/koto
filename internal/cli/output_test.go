package cli

import "testing"

func TestListFlagsJSONAliases(t *testing.T) {
	rows := []map[string]any{{"Name": "web"}}
	cols := []Column{{Key: "Name", Header: "NAME"}}
	for _, lf := range []ListFlags{
		{JSON: true}, {Output: "json"}, {Format: "json"}, {Output: "table"},
	} {
		if err := RenderRows(rows, cols, lf, "Name"); err != nil {
			t.Errorf("RenderRows(%+v): %v", lf, err)
		}
	}
	if err := RenderRows(rows, cols, ListFlags{Output: "yaml"}, "Name"); err == nil {
		t.Error("invalid -o value must error")
	}
	if err := InspectObjects([]any{map[string]any{"Name": "web"}}, "json"); err != nil {
		t.Errorf("InspectObjects json alias: %v", err)
	}
}
