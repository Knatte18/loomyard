// runviewstatus.go derives a run's dobby view as far as its status, pause coverage and receiving orch decide it.

package battencli

import (
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
)

// statusRunView returns the view of the run slug as far as its batten status and its pause coverage decide it.
// The status gives its state, row, history length, the newest entry's folded repeats and time, and its reason.
// It also tells whether a pause refusal failed the run, and whether the orch receiver knows of a pause it records.
// receiver returns that orch's full strand name, empty when it is not known.
// The coverage gives whether a pause covers or holds the run, since when, and when its last hold lifted.
// Every field that needs the run's records, board entry, locks or pair is left unset.
func statusRunView(slug string, status shedengine.Status, coverage pauserecord.Coverage, receiver func() string) dobbyengine.RunView {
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
		HoldLiftedAt: coverage.HoldLiftedAt,
		StoppedAt:    newestEntryAt(status.History),
		PauseRefusal: shedengine.RefusalKind(status.Refusal) == shedengine.RefusalPause,
		Held:         coverage.Held,
		Pause:        pauseOrigin(status, receiver),
	}
}

// pauseOrigin returns whether the orch receiver returns knows of the pause status records.
// A pause intent answers by its own label, and a paused state with no intent by its reason.
// receiver is called only for a status that records a pause.
func pauseOrigin(status shedengine.Status, receiver func() string) dobbyengine.PauseOrigin {
	var asked bool
	switch {
	case status.PauseIntent != nil:
		asked = shedverbs.PauseWithheldFrom(status.PauseIntent.By, receiver())
	case status.State == shedengine.StatePaused:
		asked = shedverbs.PausedAsAsked(status.PauseReason, receiver())
	default:
		return dobbyengine.PauseNone
	}
	if asked {
		return dobbyengine.PauseAsked
	}
	return dobbyengine.PauseOther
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
