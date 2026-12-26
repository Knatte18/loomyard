// openasks.go tracks which asks of a session still wait on an answer.

package shuttleengine

import (
	"slices"
	"time"
)

// openAsk is one ask that waits on an answer.
type openAsk struct {
	agentID string
	call    string
	// at is the time of the signal that opened the ask; zero when that signal had none.
	at time.Time
}

// OpenAsks is the asks of a session that no signal has ended yet.
// The zero value holds none.
type OpenAsks struct {
	asks []openAsk
}

// Any reports whether an ask is open.
func (o *OpenAsks) Any() bool {
	return len(o.asks) > 0
}

// Apply moves the open asks by one signal and reports whether they changed.
// Signals are applied in file order.
// An ask that names no call counts as a second notice of the asks already open, and opens one only when none is.
// An ask end that names a call ends one ask of that agent and call;
// one that names none ends every ask of its agent.
// A turn start, a turn end, a session end, and a session start other than a compaction or an unnamed one end every ask.
func (o *OpenAsks) Apply(signal SessionSignal) bool {
	before := len(o.asks)
	switch signal.Kind {
	case SessionSignalAsk:
		if signal.Call == "" && o.Any() {
			return false
		}
		o.asks = append(o.asks, openAsk{agentID: signal.AgentID, call: signal.Call, at: signal.At})
	case SessionSignalAskEnd:
		if signal.Call == "" {
			o.asks = slices.DeleteFunc(o.asks, func(ask openAsk) bool { return ask.agentID == signal.AgentID })
		} else if i := slices.IndexFunc(o.asks, func(ask openAsk) bool { return ask.agentID == signal.AgentID && ask.call == signal.Call }); i >= 0 {
			o.asks = slices.Delete(o.asks, i, i+1)
		}
	case SessionSignalTurnStart, SessionSignalTurnEnd, SessionSignalAPIErrorTurnEnd, SessionSignalSessionEnd:
		o.asks = nil
	case SessionSignalSessionStart:
		if signal.Source != SessionStartCompact && signal.Source != "" {
			o.asks = nil
		}
	}
	return len(o.asks) != before
}

// dropNotNewerThan ends every ask that is not newer than at; a zero time on either side counts as not newer.
func (o *OpenAsks) dropNotNewerThan(at time.Time) {
	o.asks = slices.DeleteFunc(o.asks, func(ask openAsk) bool { return at.IsZero() || ask.at.IsZero() || !at.Before(ask.at) })
}
