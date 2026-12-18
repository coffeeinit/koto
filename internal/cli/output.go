package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"text/template"

	"github.com/coffeeinit/koto/internal/errs"
)

// ListFlags holds the output options shared by list commands:
// --json, -q, --filter K=V and --format TEMPLATE.
type ListFlags struct {
	JSON    bool
	Quiet   bool
	Filters []string
	Format  string
	Output  string // -o/--output: ""|table|json (UI/backend friendly)
}

// AddListFlags registers the shared list flags on f.
func AddListFlags(f *FlagSpec, lf *ListFlags) {
	f.Bool("json", &lf.JSON)
	f.Str("o,output", &lf.Output)
	f.Bool("q,quiet", &lf.Quiet)
	f.Slice("filter", &lf.Filters)
	f.Str("format", &lf.Format)
}

// Column is one table column: the map key and the header text.
type Column struct{ Key, Header string }

// RowString returns a row value as text, or "" when it is missing.
func RowString(row map[string]any, key string) string {
	if v, ok := row[key]; ok && v != nil {
		return fmt.Sprint(v)
	}
	return ""
}

// ApplyFilters keeps the rows that match every K=V filter.
// The label=K=V form matches the Labels map.
func ApplyFilters(rows []map[string]any, filters []string) ([]map[string]any, error) {
	for _, f := range filters {
		k, v, ok := strings.Cut(f, "=")
		if !ok {
			return nil, errs.Fail(errs.ExitUsage, "invalid --filter %q (want K=V)", f)
		}
		var kept []map[string]any
		for _, row := range rows {
			if k == "label" {
				lk, lv, ok2 := strings.Cut(v, "=")
				if !ok2 {
					return nil, errs.Fail(errs.ExitUsage, "invalid --filter label=%q (want label=K=V)", v)
				}
				if labels, ok := row["Labels"].(map[string]string); ok && labels[lk] == lv {
					kept = append(kept, row)
				}
				continue
			}
			match := false
			for rk, rv := range row {
				if strings.EqualFold(rk, k) && strings.EqualFold(fmt.Sprint(rv), v) {
					match = true
					break
				}
			}
			if match {
				kept = append(kept, row)
			}
		}
		rows = kept
	}
	return rows, nil
}

var tmplFuncs = template.FuncMap{
	"join":  strings.Join,
	"json":  func(v any) string { b, _ := json.Marshal(v); return string(b) },
	"lower": strings.ToLower,
	"upper": strings.ToUpper,
}

// RenderTemplate runs a Go template on data and prints the result with a newline.
func RenderTemplate(format string, data any) error {
	t, err := template.New("format").Funcs(tmplFuncs).Parse(format)
	if err != nil {
		return errs.Fail(errs.ExitUsage, "invalid --format template: %v", err)
	}
	if err := t.Execute(os.Stdout, data); err != nil {
		return errs.Fail(errs.ExitFailed, "template: %v", err)
	}
	fmt.Println()
	return nil
}

// RenderRows prints list rows as a table, JSON, IDs only, or a template.
func RenderRows(rows []map[string]any, cols []Column, lf ListFlags, idKey string) error {
	rows, err := ApplyFilters(rows, lf.Filters)
	if err != nil {
		return err
	}
	// UI-ready aliases: -o json / --output json / --format json == --json.
	switch lf.Output {
	case "", "table":
	case "json":
		lf.JSON = true
	default:
		return errs.Fail(errs.ExitUsage, "invalid -o/--output %q (want table or json)", lf.Output)
	}
	if lf.Format == "json" {
		lf.JSON, lf.Format = true, ""
	}
	switch {
	case lf.Format != "":
		for _, row := range rows {
			if err := RenderTemplate(lf.Format, row); err != nil {
				return err
			}
		}
	case lf.JSON:
		if rows == nil {
			rows = []map[string]any{}
		}
		b, err := json.MarshalIndent(rows, "", "  ")
		if err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		fmt.Println(string(b))
	case lf.Quiet:
		for _, row := range rows {
			fmt.Println(RowString(row, idKey))
		}
	default:
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 3, ' ', 0)
		var headers []string
		for _, c := range cols {
			headers = append(headers, c.Header)
		}
		fmt.Fprintln(w, strings.Join(headers, "\t"))
		for _, row := range rows {
			var cells []string
			for _, c := range cols {
				cells = append(cells, RowString(row, c.Key))
			}
			fmt.Fprintln(w, strings.Join(cells, "\t"))
		}
		return w.Flush()
	}
	return nil
}

// InspectObjects prints full records as JSON, or with a Go template when format is set.
func InspectObjects(objs []any, format string) error {
	if format == "json" {
		format = ""
	}
	if format != "" {
		for _, o := range objs {
			if err := RenderTemplate(format, o); err != nil {
				return err
			}
		}
		return nil
	}
	b, err := json.MarshalIndent(objs, "", "  ")
	if err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	fmt.Println(string(b))
	return nil
}
