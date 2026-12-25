package vm

import (
	"bufio"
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
	var tail, since, grep, source, export string
	fs := cli.NewFlags()
	fs.Bool("f,follow", &follow)
	fs.Bool("t,timestamps", &timestamps)
	fs.Str("tail", &tail)
	fs.Str("since", &since)
	fs.Str("grep", &grep)
	fs.Str("source", &source)
	fs.Str("export", &export)
	args, err := fs.Parse(rest, cli.UsageByCmd["logs"])
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageLogs)
	}
	// Canonical name: logs by ID prefix must read the real VM's log.
	loaded, err := Load(args[0])
	if err != nil {
		return err
	}
	name := loaded.Name
	tailN := 200 // sane default; --tail all for full log
	if tail != "" && tail != "all" {
		tailN, err = atoiTail(tail)
		if err != nil || tailN < 0 {
			return errs.Fail(errs.ExitUsage, "invalid --tail %q (a non-negative number or all)", tail)
		}
	}
	path := ConsolePath(name)
	if source != "" && source != "console" && source != "supervisor" {
		return errs.Fail(errs.ExitUsage, "invalid --source %q (console|supervisor)", source)
	}
	if source == "supervisor" {
		path = SupLogPath(name)
	}
	if since != "" {
		if _, err := time.Parse(time.RFC3339, since); err != nil {
			if d, derr := time.ParseDuration(since); derr != nil || d <= 0 {
				return errs.Fail(errs.ExitUsage, "invalid --since %q (RFC3339 timestamp or duration like 10m)", since)
			} else {
				since = time.Now().Add(-d).Format(time.RFC3339)
			}
		}
	}
	if export != "" {
		if follow {
			return errs.Fail(errs.ExitUsage, "--export cannot be combined with --follow")
		}
		return exportLog(path, export, grep, since)
	}
	offset := streamLogTailFiltered(path, tailN, timestamps, grep, since)
	if !follow {
		return nil
	}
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
			chunk := make([]byte, 32*1024)
			n, _ := f.Read(chunk)
			f.Close()
			if n > 0 {
				offset += int64(n)
				buf += string(chunk[:n])
				// Bound the partial-line buffer: a guest emitting
				// one endless line must not grow host memory.
				if len(buf) > 1<<20 && !strings.Contains(buf, "\n") {
					PrintConsoleLine(buf[:1<<20]+"…[truncated]", timestamps)
					buf = ""
				}
				for {
					i := strings.IndexByte(buf, '\n')
					if i < 0 {
						break
					}
					if line := buf[:i]; (grep == "" || strings.Contains(line, grep)) && (since == "" || len(line) > 20 && line[:20] >= since[:20]) {
						PrintConsoleLine(line, timestamps)
					}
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

// streamLogTail prints the last tailN lines (all when tailN<0) without
// loading the whole log: a ring buffer holds only the requested tail.
// Returns the file size for follow offset.
func streamLogTail(path string, tailN int, timestamps bool) int64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	st, _ := f.Stat()
	var size int64
	if st != nil {
		size = st.Size()
	}
	if tailN < 0 {
		readBoundedLines(f, func(line string) { PrintConsoleLine(line, timestamps) })
		return size
	}
	ringCap := tailN
	if ringCap > 100000 {
		ringCap = 100000
	}
	ring := make([]string, 0, ringCap)
	readBoundedLines(f, func(line string) {
		if tailN == 0 {
			return
		}
		if len(ring) == tailN {
			copy(ring, ring[1:])
			ring = ring[:tailN-1]
		}
		ring = append(ring, line)
	})
	for _, l := range ring {
		PrintConsoleLine(l, timestamps)
	}
	return size
}

// streamLogTailFiltered is streamLogTail with grep/since filtering.
func streamLogTailFiltered(path string, tailN int, timestamps bool, grep, since string) int64 {
	if grep == "" && since == "" {
		return streamLogTail(path, tailN, timestamps)
	}
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	st, _ := f.Stat()
	var size int64
	if st != nil {
		size = st.Size()
	}
	var matched []string
	readBoundedLines(f, func(line string) {
		if grep != "" && !strings.Contains(line, grep) {
			return
		}
		if since != "" {
			if i := strings.IndexByte(line, ' '); i <= 0 || line[:i] < since {
				return
			}
		}
		matched = append(matched, line)
		if tailN >= 0 && len(matched) > tailN && tailN > 0 {
			matched = matched[len(matched)-tailN:]
		}
	})
	if tailN == 0 {
		matched = nil
	}
	for _, l := range matched {
		PrintConsoleLine(l, timestamps)
	}
	return size
}

func exportLog(path, dst, grep, since string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	w := bufio.NewWriter(out)
	defer w.Flush()
	readBoundedLines(in, func(line string) {
		if grep != "" && !strings.Contains(line, grep) {
			return
		}
		if since != "" {
			if i := strings.IndexByte(line, ' '); i <= 0 || line[:i] < since {
				return
			}
		}
		_, _ = w.WriteString(line + "\n")
	})
	return nil
}

// readBoundedLines calls fn for each line in f, capping each line at
// 1MiB (truncation marker appended) and continuing past over-long
// lines instead of stopping like bufio.Scanner does at its limit.
func readBoundedLines(f *os.File, fn func(string)) {
	br := bufio.NewReaderSize(f, 32*1024)
	for {
		line, err := br.ReadString('\n')
		line = strings.TrimRight(line, "\n")
		line = strings.TrimRight(line, "\r")
		if len(line) > 1<<20 {
			line = line[:1<<20] + "…[truncated]"
		}
		if line != "" || err == nil {
			fn(line)
		}
		if err != nil {
			return
		}
	}
}
