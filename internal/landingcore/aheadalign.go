// aheadalign.go holds the choices of one ahead-align fixer run and of the check after each of its turns.

package landingcore

import (
	"fmt"
	"strings"
)

// AheadAlignStep is a step of an ahead-align run or of the check after one of its turns.
type AheadAlignStep int

// The steps of an ahead-align run.
const (
	// AheadAlignStart is the start of a run.
	AheadAlignStart AheadAlignStep = iota
	// AheadAlignFailNoSeats reports that no seat runner is wired.
	AheadAlignFailNoSeats
	// AheadAlignReadRecord reads the row's attempt record.
	AheadAlignReadRecord
	// AheadAlignHalt blocks the run over an attempt record that does not decode.
	AheadAlignHalt
	// AheadAlignStartFresh drops a spent record and then runs the session.
	AheadAlignStartFresh
	// AheadAlignRun runs the session on the record's remaining turns.
	AheadAlignRun
	// AheadAlignFailGate reports the error the check after a turn met.
	AheadAlignFailGate
	// AheadAlignRestoreRecord takes back the first turn's charge of a session that did not start.
	AheadAlignRestoreRecord
	// AheadAlignFailRun reports a session run that failed.
	AheadAlignFailRun
	// AheadAlignRemoveRecord removes the record of a run whose report passed.
	AheadAlignRemoveRecord
	// AheadAlignReportFailure ends the run with no report that passes.
	AheadAlignReportFailure

	// AheadAlignCheckTurn is the start of the check after a turn.
	AheadAlignCheckTurn
	// AheadAlignReadReport reads the report and checks it against the findings.
	AheadAlignReadReport
	// AheadAlignPassTurn passes the session.
	AheadAlignPassTurn
	// AheadAlignEndTerminal ends a session that has no turn left.
	AheadAlignEndTerminal
	// AheadAlignChargeTurn charges a turn and re-prompts the session with what is wrong.
	AheadAlignChargeTurn
)

// AheadAlignFacts are what an ahead-align run or turn check has read so far.
type AheadAlignFacts struct {
	// Last is the step the caller has just made.
	Last AheadAlignStep
	// SeatsWired marks that a session can be run.
	SeatsWired bool
	// Undecodable marks an attempt record that does not decode.
	Undecodable bool
	// Spent is the turns the record holds, and Turns the turns one session may spend.
	Spent, Turns int

	// GateFailed, StartFailed and RunFailed mark how the session run went wrong.
	GateFailed, StartFailed, RunFailed bool
	// Passed marks a report that has passed the check.
	Passed bool
	// Problems are what the last check found wrong.
	Problems []string

	// Row, SessionRef and ReportPath name the run in the failure text.
	Row, SessionRef, ReportPath string
}

// NextAheadAlignStep returns the step due after f.Last.
// A session that did not start outranks the error its run returned,
// and an error of the check after a turn outranks both.
func NextAheadAlignStep(f AheadAlignFacts) AheadAlignStep {
	switch f.Last {
	case AheadAlignStart:
		if !f.SeatsWired {
			return AheadAlignFailNoSeats
		}
		return AheadAlignReadRecord
	case AheadAlignReadRecord:
		switch {
		case f.Undecodable:
			return AheadAlignHalt
		case f.Spent >= f.Turns:
			return AheadAlignStartFresh
		}
		return AheadAlignRun
	case AheadAlignRun:
		switch {
		case f.GateFailed:
			return AheadAlignFailGate
		case f.StartFailed:
			return AheadAlignRestoreRecord
		case f.RunFailed:
			return AheadAlignFailRun
		case f.Passed:
			return AheadAlignRemoveRecord
		}
		return AheadAlignReportFailure
	case AheadAlignCheckTurn:
		if f.Passed {
			return AheadAlignPassTurn
		}
		return AheadAlignReadReport
	default:
		switch {
		case len(f.Problems) == 0:
			return AheadAlignPassTurn
		case f.Spent >= f.Turns:
			return AheadAlignEndTerminal
		}
		return AheadAlignChargeTurn
	}
}

// AheadAlignFailure returns why a session gave no report that passes, on one line and with no way forward.
func AheadAlignFailure(f AheadAlignFacts) string {
	last := "the session ended before its report was checked"
	if len(f.Problems) > 0 {
		last = strings.Join(f.Problems, "; ")
	}
	return fmt.Sprintf("the ahead-align fixer of %s gave no re-align report that passes Go's check (%s); session: %s; report: %s",
		f.Row, strings.Join(strings.Fields(last), " "), f.SessionRef, f.ReportPath)
}
