package vm

import (
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/util"
)

// PrintConsoleLine prints one console line. Lines are stored as "<rfc3339nano> <text>".
// With timestamps set, the stamp is kept.
func PrintConsoleLine(line string, timestamps bool) {
	if timestamps {
		util.Outf("%s", line)
		return
	}
	if i := strings.IndexByte(line, ' '); i > 0 && strings.Contains(line[:i], "T") {
		util.Outf("%s", line[i+1:])
		return
	}
	util.Outf("%s", line)
}

// LogsCmd implements koto logs [-f] [-t] [--tail N] NAME.
func LogsCmd(rest []string) error {
	var follow, timestamps bool
	var tail string
	fs := cli.NewFlags()
	fs.Bool("f,follow", &follow)
	fs.Bool("t,timestamps", &timestamps)
	fs.Str("tail", &tail)
	fs.Plan("since,grep,source,export", "Log filtering and export are specified for v1 but not built yet.")
	args, err := fs.Parse(rest, cli.UsageByCmd["logs"])
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageLogs)
	}
	name := args[0]
	if _, err := Load(name); err != nil {
		return err
	}
	tailN := -1
	if tail != "" && tail != "all" {
		tailN, err = atoiTail(tail)
		if err != nil || tailN < 0 {
			return errs.Fail(errs.ExitUsage, "invalid --tail %q (a non-negative number or all)", tail)
		}
	}
	path := ConsolePath(name)
	data, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	if tailN >= 0 && tailN < len(lines) {
		lines = lines[len(lines)-tailN:]
	}
	for _, l := range lines {
		PrintConsoleLine(l, timestamps)
	}
	if !follow {
		return nil
	}
	offset := int64(len(data))
	buf := ""
	for {
		v, err := Load(name)
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err == nil {
			// The log may have been truncated or rotated under us;
			// restart from the beginning instead of seeking past EOF
			// and silently missing everything written afterwards.
			if st, serr := f.Stat(); serr == nil && st.Size() < offset {
				offset = 0
				buf = ""
			}
			_, _ = f.Seek(offset, io.SeekStart)
			chunk, _ := io.ReadAll(f)
			f.Close()
			if len(chunk) > 0 {
				offset += int64(len(chunk))
				buf += string(chunk)
				for {
					i := strings.IndexByte(buf, '\n')
					if i < 0 {
						break
					}
					PrintConsoleLine(buf[:i], timestamps)
					buf = buf[i+1:]
				}
			}
		}
		if v.State == "exited" {
			// Flush a final line that has no trailing newline instead
			// of waiting forever for one that will never arrive.
			if buf != "" {
				PrintConsoleLine(buf, timestamps)
			}
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// AttachCmd implements koto attach NAME. It follows the console log.
func AttachCmd(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageAttach)
	}
	return LogsCmd(append([]string{"-f"}, rest...))
}

func atoiTail(s string) (int, error) {
	return strconv.Atoi(s)
}
