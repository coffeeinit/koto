package nodeagent

import (
	"io"
	"os"
	"strings"

	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/vm"
)

const (
	// LogTailMaxLines caps one node.logs reply, all sources combined.
	LogTailMaxLines = 1000
	// LogTailMaxLine caps one log line in bytes.
	LogTailMaxLine = 4096
	// HeartbeatLogLines is the recent-lines count per heartbeat.
	HeartbeatLogLines = 20
)

// tailLines returns the last n lines of path. It reads a capped tail
// window only. A missing file yields no lines.
func tailLines(path string, n int) []string {
	if n <= 0 {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	window := int64(n) * LogTailMaxLine
	if window < 64*1024 {
		window = 64 * 1024
	}
	if window > 8*1024*1024 {
		window = 8 * 1024 * 1024
	}
	start := st.Size() - window
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return nil
	}
	text := string(b)
	if start > 0 {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			return nil
		}
		text = text[i+1:]
	}
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for i, l := range lines {
		l = strings.TrimSuffix(l, "\r")
		if len(l) > LogTailMaxLine {
			l = l[:LogTailMaxLine]
		}
		lines[i] = l
	}
	return lines
}

// NodeLogLines returns recent node log lines, prefixed by source:
// the agent log file ($KOTO_AGENT_LOG, when set), the state event
// log, and each VM supervisor log. The combined reply keeps the last
// tail lines, capped at LogTailMaxLines.
func NodeLogLines(tail int) []string {
	if tail <= 0 {
		tail = 200
	}
	if tail > LogTailMaxLines {
		tail = LogTailMaxLines
	}
	var out []string
	add := func(prefix, path string) {
		for _, line := range tailLines(path, tail) {
			out = append(out, prefix+line)
		}
	}
	if p := os.Getenv("KOTO_AGENT_LOG"); p != "" {
		add("[agent] ", p)
	}
	add("[events] ", state.StatePath("events.log"))
	for _, v := range vm.List() {
		add("[vm:"+v.Name+" supervisor] ", vm.SupLogPath(v.Name))
	}
	if len(out) > tail {
		out = out[len(out)-tail:]
	}
	if out == nil {
		out = []string{}
	}
	return out
}
