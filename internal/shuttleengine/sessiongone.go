// sessiongone.go judges, at a tick of a wait, whether the provider's process is gone behind a live pane.

package shuttleengine

import (
	"os"

	"github.com/Knatte18/loomyard/internal/logger"
)

// sessionGone reports whether this tick proves the provider's process is gone behind a live pane.
// An engine that does not both parse session signals and probe session liveness always reports false.
// The session judged is the newest session id the events file names,
// or the record's session id when the file names none.
// It reports true when either of two proofs holds.
// The first is a process-ending session end in the events file past the size taken at the wait's first call;
// the process must also not be alive.
// The second is a dead reading for an id this wait read alive at an earlier tick.
// An alive reading reports false.
// So does an unproven reading.
// A dead reading for an id this wait never read alive is unproven;
// so is a session end at or before the first-call size.
// An unreadable events file counts no session end.
func (run *Run) sessionGone() bool {
	parser, parses := run.engine.(SessionSignalParser)
	prober, probes := run.engine.(SessionProber)
	if !parses || !probes {
		return false
	}
	state := &run.sessionLiveness
	if !state.sizeTaken {
		state.firstTickSize, state.sizeTaken = eventsSize(run.record().EventsPath), true
	}

	var pastFirstTick []SessionSignal
	sessionID := run.record().SessionID
	if data, err := os.ReadFile(run.record().EventsPath); err == nil {
		signals, _ := parser.ParseSessionSignals(data)
		signals = ownSignals(run.record(), signals)
		for i := len(signals) - 1; i >= 0; i-- {
			if signals[i].SessionID != "" {
				sessionID = signals[i].SessionID
				break
			}
		}
		if state.firstTickSize <= int64(len(data)) {
			pastFirstTick, _ = parser.ParseSessionSignals(data[state.firstTickSize:])
			pastFirstTick = ownSignals(run.record(), pastFirstTick)
		}
	}

	liveness := prober.ProcessLiveness(sessionID)
	if liveness == LivenessAlive {
		if state.readAlive == nil {
			state.readAlive = map[string]bool{}
		}
		state.readAlive[sessionID] = true
		return false
	}
	proof := ""
	switch {
	case len(pastFirstTick) > 0 && pastFirstTick[len(pastFirstTick)-1].Kind == SessionSignalSessionEnd && pastFirstTick[len(pastFirstTick)-1].EndsProcess:
		proof = "a process-ending session end past the wait's first tick, and the process not alive"
	case liveness == LivenessDead && state.readAlive[sessionID]:
		proof = "the process read alive earlier in this wait is now dead"
	default:
		return false
	}
	logger.Info("shuttle: the provider's process is gone behind a live pane", "strandGUID", run.record().StrandGUID, "sessionID", sessionID, "proof", proof)
	return true
}
