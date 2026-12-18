package events

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// CommandAt implements koto events [-f] [--json] [--filter K=V] for the event log at path.
// The path is passed in so this package does not import state.
func CommandAt(path string, rest []string) error {
	var follow bool
	limit := 100 // latest 100 by default; --limit 0 = all
	var lf cli.ListFlags
	fs := cli.NewFlags()
	fs.Bool("f,follow", &follow)
	fs.Int("limit,tail", &limit)
	cli.AddListFlags(fs, &lf)
	args, err := fs.Parse(rest, cli.UsageByCmd["events"])
	if err != nil {
		return err
	}
	objectFilter := ""
	if len(args) == 1 {
		objectFilter = args[0] // spec §6: vm events NAME
	} else if len(args) > 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageEvents)
	}
	data, _ := os.ReadFile(path)
	rows := parseRows(data)
	if objectFilter != "" {
		kept := rows[:0]
		for _, r := range rows {
			if cli.RowString(r, "Object") == objectFilter {
				kept = append(kept, r)
			}
		}
		rows = kept
	}
	if limit < 0 {
		return errs.Fail(errs.ExitUsage, "invalid --limit %d (0 = all)", limit)
	}
	if limit > 0 && len(rows) > limit {
		rows = rows[len(rows)-limit:]
	}
	if !follow {
		cols := []cli.Column{{Key: "Time", Header: "TIME"}, {Key: "Type", Header: "TYPE"}, {Key: "Object", Header: "OBJECT"}, {Key: "Action", Header: "ACTION"}, {Key: "Message", Header: "MESSAGE"}}
		return cli.RenderRows(rows, cols, lf, "Object")
	}
	filtered, err := cli.ApplyFilters(rows, lf.Filters)
	if err != nil {
		return err
	}
	printRow := func(row map[string]any) {
		if lf.JSON {
			b, _ := json.Marshal(row)
			fmt.Println(string(b))
			return
		}
		util.Outf("%s  %s  %s  %s  %s", cli.RowString(row, "Time"), cli.RowString(row, "Type"), cli.RowString(row, "Object"), cli.RowString(row, "Action"), cli.RowString(row, "Message"))
	}
	for _, row := range filtered {
		printRow(row)
	}
	offset := int64(len(data))
	for {
		f, err := os.Open(path)
		if err == nil {
			_, _ = f.Seek(offset, io.SeekStart)
			chunk, _ := io.ReadAll(f)
			f.Close()
			if len(chunk) > 0 {
				offset += int64(len(chunk))
				for _, row := range parseRows(chunk) {
					ok, err := cli.ApplyFilters([]map[string]any{row}, lf.Filters)
					if err != nil {
						return err
					}
					if len(ok) > 0 {
						printRow(row)
					}
				}
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// parseRows reads event lines (one JSON object per line) into table rows.
func parseRows(data []byte) []map[string]any {
	var rows []map[string]any
	start := 0
	for i := 0; i <= len(data); i++ {
		if i < len(data) && data[i] != '\n' {
			continue
		}
		line := data[start:i]
		start = i + 1
		if len(line) == 0 {
			continue
		}
		var e Event
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		rows = append(rows, map[string]any{
			"Time": e.Time, "Type": e.Type, "Object": e.Object,
			"Action": e.Action, "Message": e.Message,
		})
	}
	return rows
}
