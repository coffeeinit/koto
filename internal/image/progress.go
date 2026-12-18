package image

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
)

// progressReporter emits pull/build progress either as the historical human
// lines (default) or, with --json, as NDJSON: one JSON object per line with
// event ("pull"|"build"), stage, status ("started"|"progress"|"completed"|
// "failed") and a human-readable message, plus stage-specific fields
// (image, step/total, digest, size, error). In JSON mode nothing else may
// write to stdout, so callers route subprocess output to stderr.
type progressReporter struct {
	mu    sync.Mutex
	w     io.Writer
	json  bool
	event string
	image string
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
