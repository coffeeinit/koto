// Package events writes and reads the koto event log (one JSON object per line).
package events

import (
	"encoding/json"
	"os"
	"time"
)

// Event is one line in events.log.
type Event struct {
	Time    string `json:"Time"`
	Type    string `json:"Type"`
	Object  string `json:"Object"`
	Action  string `json:"Action"`
	Message string `json:"Message,omitempty"`
}

// Emit appends one event to the log file at logPath.
// Errors are ignored on purpose: the event log must never stop a command.
func Emit(logPath, typ, object, action, msg string) {
	e := Event{Time: time.Now().UTC().Format(time.RFC3339Nano), Type: typ, Object: object, Action: action, Message: msg}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}
