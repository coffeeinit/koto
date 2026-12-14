package network

import "github.com/yourorg/koto/internal/state"

// stateEvent writes one event line to the state event log.
func stateEvent(typ, object, action, msg string) { state.EmitEvent(typ, object, action, msg) }
