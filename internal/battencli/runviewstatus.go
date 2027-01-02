// runviewstatus.go derives the part of a run's dobby view that its batten status and its pause coverage alone decide.

package battencli

import (
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
)

// statusRunView returns the view of the run slug as far as its batten status and its pause coverage decide it.
// The status gives its state, row, history length, the newest entry's folded repeats and time, and its reason.
// It also tells whether a pause refusal failed the run.
// The coverage gives whether a pause covers or holds the run, since when, and when its last hold lifted.
// Every field that needs the run's records, board entry, locks or pair is left unset.
func statusRunView(slug string, status shedengine.Status, coverage pauserecord.Coverage) dobbyengine.RunView {
	return dobbyengine.RunView{
		Slug:         slug,
		State:        string(status.State),
		Producer:     status.CurrentProducer,
		HistoryLen:   len(status.History),
		LastRepeats:  lastRepeats(status.History),
		Error:        status.Error,
		Covered:      coverage.Covered,
		PausedSince:  coverage.Entry.PausedAt,
		PauseHold:    coverage.HoldReason != "",
		PauseAsked:   agentAskedCover(coverage) || shedverbs.PauseAskedByAgent(status.PauseReason),
		HoldLiftedAt: coverage.HoldLiftedAt,
		StoppedAt:    newestEntryAt(status.History),
		PauseRefusal: shedengine.RefusalKind(status.Refusal) == shedengine.RefusalPause,
		Held:         coverage.Held,
	}
}

// agentAskedCover reports whether the entry covering the run is one an agent's strand chose, a piecer's apart.
func agentAskedCover(coverage pauserecord.Coverage) bool {
	if !coverage.Covered || coverage.Entry.LymReason != "" {
		return false
	}
	caller, err := agentname.Parse(coverage.Entry.Caller)
	return err == nil && !agentname.MatchesRole(caller.Role, agentname.RolePiecer)
}

// lastRepeats returns the folded repeats of the newest entry of history, zero for an empty history.
func lastRepeats(history []shedengine.HistoryEntry) int {
	if len(history) == 0 {
		return 0
	}
	return history[len(history)-1].Repeats
}

// newestEntryAt returns when the newest history entry was recorded: its newest folded call, else its own time.
// It is zero for an empty history and for a time that does not parse.
func newestEntryAt(history []shedengine.HistoryEntry) time.Time {
	if len(history) == 0 {
		return time.Time{}
	}
	newest := history[len(history)-1]
	at := newest.LastAt
	if at == "" {
		at = newest.At
	}
	parsed, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return time.Time{}
	}
	return parsed
}
