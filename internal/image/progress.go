package image

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// progressReporter emits pull/build progress either as Docker
// BuildKit-style human lines (default, plain append-only: no ANSI
// cursor/colour codes ever, so pipes, logs and NO_COLOR are safe) or,
// with --json, as NDJSON: one JSON object per line with
// event ("pull"|"build"), stage, status ("started"|"progress"|"completed"|
// "failed") and a human-readable message, plus stage-specific fields
// (image, step/total, digest, size, error). In JSON mode nothing else may
// write to stdout, so callers route subprocess output to stderr.
type progressReporter struct {
	mu         sync.Mutex
	w          io.Writer
	json       bool
	event      string
	image      string
	started    time.Time
	buildTotal int
	buildDone  int
}

type progressEvent struct {
	Event        string   `json:"event"`
	Stage        string   `json:"stage"`
	Status       string   `json:"status"`
	Message      string   `json:"message,omitempty"`
	Image        string   `json:"image,omitempty"`
	Step         int      `json:"step,omitempty"`
	Total        int      `json:"total,omitempty"`
	Digest       string   `json:"digest,omitempty"`
	Size         int64    `json:"size,omitempty"`
	DedupedBytes int64    `json:"deduped_bytes,omitempty"`
	CachedLayers int      `json:"cached_layers,omitempty"`
	Cached       bool     `json:"cached,omitempty"`
	ElapsedMs    int64    `json:"elapsed_ms,omitempty"`
	Error        string   `json:"error,omitempty"`
	Format       string   `json:"format,omitempty"`
	ReadOnly     bool     `json:"read_only,omitempty"`
	Writable     []string `json:"writable_paths,omitempty"`
	Warning      string   `json:"warning,omitempty"`
}

// formatEvent builds the terminal event carrying explicit format info.
func formatEvent(stage, format, digest string, size int64, msg string) progressEvent {
	if format == "" {
		format = "squashfs"
	}
	return progressEvent{Stage: stage, Status: "completed", Digest: digest, Size: size,
		Format: format, ReadOnly: format != "ext4", Writable: WritablePaths,
		Warning: FormatWarning(format), Message: msg + "\n" + FormatNotice(format)}
}

func newProgressReporter(event string, jsonProgress bool) *progressReporter {
	return &progressReporter{w: os.Stdout, json: jsonProgress, event: event}
}

// humanReporter is the default (non-JSON) reporter for internal callers.
func humanReporter(event string) *progressReporter {
	return newProgressReporter(event, false)
}

func (r *progressReporter) emit(ev progressEvent) {
	if r == nil {
		r = humanReporter(ev.Event)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if ev.Event == "" {
		ev.Event = r.event
	}
	if ev.Image == "" {
		ev.Image = r.image
	}
	if r.json {
		b, err := json.Marshal(ev)
		if err == nil {
			fmt.Fprintln(r.w, string(b))
		}
		return
	}
	if ev.Message != "" {
		fmt.Fprintln(r.w, ev.Message)
	}
}

// stage reports one progress stage; human is the exact line printed in
// non-JSON mode ("" prints nothing, e.g. a JSON-only started/completed pair
// around a stage whose human form is a single line).
func (r *progressReporter) stage(stage, status, human string) {
	r.emit(progressEvent{Stage: stage, Status: status, Message: human})
}

func (r *progressReporter) step(stage string, step, total int, human string) {
	r.emit(progressEvent{Stage: stage, Status: "progress", Message: human, Step: step, Total: total})
}

// failed emits a terminal failed event in JSON mode; human mode keeps the
// historical behaviour of printing nothing here (the error is reported by
// the caller).
func (r *progressReporter) failed(stage string, err error) {
	if r == nil || !r.json || err == nil {
		return
	}
	r.emit(progressEvent{Stage: stage, Status: "failed", Message: err.Error(), Error: err.Error()})
}

// --- Docker BuildKit-style human progress (plain, append-only) ---

// formatElapsed renders a duration the BuildKit way: 0.0s, 1.3s, 13.9s,
// and 1m05s once a step runs past a minute.
func formatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// formatTransferSize renders context/definition sizes like BuildKit:
// 854B, 2B, 5.24MB, 50.00MB (decimal units, two decimals above bytes).
func formatTransferSize(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%dB", n)
	}
	units := []string{"kB", "MB", "GB", "TB"}
	v := float64(n)
	u := ""
	for _, unit := range units {
		v /= 1000
		u = unit
		if v < 1000 {
			break
		}
	}
	return fmt.Sprintf("%.2f%s", v, u)
}

func buildHeaderLine(elapsed time.Duration, done, total int) string {
	return fmt.Sprintf("[+] Building %s (%d/%d)", formatElapsed(elapsed), done, total)
}

func internalLine(msg string, elapsed time.Duration) string {
	return fmt.Sprintf("=> [internal] %s %s", msg, formatElapsed(elapsed))
}

// stageStepLine is one firecracker.yml step, e.g.
// "=> [stage-0 2/7] RUN apk add --no-cache curl 1.3s". CACHED is only
// ever passed for a truly reused base image, never for RUN/COPY steps
// (firecracker.yml has no step cache).
func stageStepLine(step, total int, raw string, elapsed time.Duration, cached bool) string {
	if cached {
		return fmt.Sprintf("=> CACHED %s %s", raw, formatElapsed(elapsed))
	}
	return fmt.Sprintf("=> [stage-0 %d/%d] %s %s", step, total, raw, formatElapsed(elapsed))
}

// beginBuild starts the BuildKit-style header for one image build.
// total counts every displayed line: internal lines + stage steps +
// exporting/naming.
func (r *progressReporter) beginBuild(total int) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.started = time.Now()
	r.buildTotal = total
	r.buildDone = 0
	r.mu.Unlock()
	r.emit(progressEvent{Stage: "build", Status: "started", Total: total,
		Message: buildHeaderLine(0, 0, total)})
}

func (r *progressReporter) buildElapsed() time.Duration {
	if r == nil || r.started.IsZero() {
		return 0
	}
	return time.Since(r.started)
}

// internal reports one [internal] line and advances the header count.
func (r *progressReporter) internal(msg string, elapsed time.Duration) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.buildDone++
	done, total := r.buildDone, r.buildTotal
	r.mu.Unlock()
	r.emit(progressEvent{Stage: "internal", Status: "progress", Step: done, Total: total,
		ElapsedMs: elapsed.Milliseconds(), Message: internalLine(msg, elapsed)})
}

// buildStep reports one finished stage step with its measured time.
func (r *progressReporter) buildStep(step, total int, raw string, elapsed time.Duration, cached bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.buildDone++
	r.mu.Unlock()
	r.emit(progressEvent{Stage: "step", Status: "progress", Step: step, Total: total,
		Cached: cached, ElapsedMs: elapsed.Milliseconds(),
		Message: stageStepLine(step, total, raw, elapsed, cached)})
}

// plain reports one "=> ..." line (exporting, naming, resolve, ...).
func (r *progressReporter) plain(stage, msg string, elapsed time.Duration) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.buildDone++
	done, total := r.buildDone, r.buildTotal
	r.mu.Unlock()
	r.emit(progressEvent{Stage: stage, Status: "progress", Step: done, Total: total,
		ElapsedMs: elapsed.Milliseconds(),
		Message:   fmt.Sprintf("=> %s %s", msg, formatElapsed(elapsed))})
}

// finishBuild prints the closing header with the honest total time.
func (r *progressReporter) finishBuild() {
	if r == nil {
		return
	}
	r.mu.Lock()
	done, total := r.buildDone, r.buildTotal
	r.mu.Unlock()
	if total > 0 && done > total {
		done = total
	}
	elapsed := r.buildElapsed()
	r.emit(progressEvent{Stage: "build", Status: "progress", Step: done, Total: total,
		ElapsedMs: elapsed.Milliseconds(), Message: buildHeaderLine(elapsed, done, total)})
}

// linePrefixWriter prefixes every subprocess output line with
// "=> # ", like BuildKit. Partial lines are buffered until newline;
// call Flush after the command exits so a final unterminated line
// still appears.
type linePrefixWriter struct {
	mu     sync.Mutex
	w      io.Writer
	prefix string
	buf    []byte
}

func newLinePrefixWriter(w io.Writer) *linePrefixWriter {
	return &linePrefixWriter{w: w, prefix: "=> # "}
}

func (p *linePrefixWriter) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.buf = append(p.buf, b...)
	for {
		i := bytes.IndexByte(p.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimSuffix(string(p.buf[:i]), "\r")
		fmt.Fprintln(p.w, p.prefix+line)
		p.buf = p.buf[i+1:]
	}
	return len(b), nil
}

func (p *linePrefixWriter) Flush() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.buf) > 0 {
		fmt.Fprintln(p.w, p.prefix+strings.TrimSuffix(string(p.buf), "\r"))
		p.buf = nil
	}
}
