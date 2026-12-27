// stopped.go declares the sessions a revive leaves standing stopped, with the reason and the way out of each.

package tenderengine

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// StoppedSession is a session a revive found stopped and did not get going again.
// The revive does nothing more for it, so it names what gets it going again.
type StoppedSession struct {
	Strand string `json:"strand"`
	// Slug is the pair's slug.
	Slug string `json:"slug"`
	// Reason says why the revive gave the session no line.
	Reason string `json:"reason"`
	// WayOut is the step that gets the session going again.
	WayOut string `json:"way_out"`
	// ParentTold reports whether the run's parent was told of the stop;
	// the sequence itself tells no one.
	ParentTold bool `json:"parent_told"`
	// NotTold says why the parent was not told, empty when it was.
	NotTold string `json:"not_told,omitempty"`
}

// skippedStop returns the stop of s, a session that reads state and is not stalled on an API error.
// It reports false for a session that is not stopped, one a live pause entry covers, and an orch, whose idle is no stop.
func skippedStop(deps Deps, s session, state shuttleengine.SessionState) (StoppedSession, bool, error) {
	wayOut := stateWayOut(s.Strand, state, deps.Now())
	if wayOut == "" || isOrchStrand(s.Strand, deps.Shortname) {
		return StoppedSession{}, false, nil
	}
	record, err := pauserecord.Read(deps.RecordPath)
	if err != nil {
		return StoppedSession{}, false, err
	}
	if _, covered := record.Covering(s.Slug); covered {
		return StoppedSession{}, false, nil
	}
	reason := describeState(state) + ", which is no API-error stall"
	return StoppedSession{Strand: s.Strand, Slug: s.Slug, Reason: reason, WayOut: wayOut}, true, nil
}

// stateWayOut names the step that gets strand going again from state at now, empty for a state that is no stop.
// For a dialog young enough to end by itself, the step names the time from which it needs the operator.
func stateWayOut(strand string, state shuttleengine.SessionState, now time.Time) string {
	switch {
	case state.OnDialog() && !state.Since.IsZero() && now.Sub(state.Since) < shuttleengine.DialogNoticeBound:
		due := state.Since.Add(shuttleengine.DialogNoticeBound).Format(time.RFC3339)
		return fmt.Sprintf("the dialog may end by itself; if it still stands at %s, the operator answers it in its pane", due)
	case state.Name == shuttleengine.SessionAsking:
		return "a question it mailed is answered with `lym creel post --reply <id> \"<text>\"`; anything else the operator answers in its pane"
	case state.Name == shuttleengine.SessionIdleStalled:
		return fmt.Sprintf("answer the question it waits on, or tell it to carry on, with `lym creel post %s \"<text>\"`", strand)
	default:
		return ""
	}
}

// sendStop returns the stop of s, a session stalled on an API error whose carry-on line failed with sendErr.
func sendStop(s session, reason string, sendErr error) StoppedSession {
	var busy *shuttleengine.SessionBusyError
	held := errors.As(sendErr, &busy)
	ready := "wait for or clear the cause the reason names"
	switch {
	case errors.Is(sendErr, shuttleengine.ErrSubmissionNotLanded), errors.Is(sendErr, shuttleengine.ErrSentTextInDraft),
		errors.Is(sendErr, shuttleengine.ErrForeignBoxText), held && busy.Draft:
		ready = "clear the text in its pane's input box"
	case errors.Is(sendErr, shuttleengine.ErrRewindPickerOpen), held && busy.NoInputBox:
		ready = "close the menu open in its pane"
	}
	return StoppedSession{Strand: s.Strand, Slug: s.Slug, Reason: reason, WayOut: fmt.Sprintf("%s, then run `lym tender revive %s`", ready, s.Slug)}
}
