// pauselift.go keeps each run's pause episode in the state record.
// It also decides the pass that resumes a hand-back once the pause lifts.

package dobbyengine

import (
	"time"

	"github.com/Knatte18/loomyard/internal/runfsm"
)

// RunStop is where a run that batten does not read running stands: batten's state and row, and its history episode.
type RunStop struct {
	State       string `json:"state"`
	Producer    string `json:"producer"`
	HistoryLen  int    `json:"history_len"`
	LastRepeats int    `json:"last_repeats,omitempty"`
}

// PauseEpisode is the dobby's memory of one stretch in which a pause covered a run, kept until its lift is answered.
// It lives in the state record, so a restarted dobby still answers a lift it did not see.
type PauseEpisode struct {
	// Before is the stop the run stood at when the dobby first saw a pause cover it, nil when the run was running.
	Before *RunStop `json:"before,omitempty"`
	// HandBack is the stop the run made while a pause covered it, the hand-back the lift resumes; nil when it made none.
	HandBack *RunStop `json:"hand_back,omitempty"`
	// Held reports whether an entry carrying a hold reason covered the run during the stretch.
	// A held run is never resumed by the lift.
	Held bool `json:"held,omitempty"`
	// Lifted reports that no pause covers the run any more, so the dobby resumes HandBack.
	Lifted bool `json:"lifted,omitempty"`
	// Since is the pause time of the pause that began the stretch.
	// A hold lifted from then on covered the run during it, whether or not the dobby saw the hold stand.
	Since time.Time `json:"since"`
}

// stopOf returns where run stands, nil for a run batten reads running.
func stopOf(run RunView) *RunStop {
	if drivable(run) {
		return nil
	}
	return &RunStop{State: run.State, Producer: run.Producer, HistoryLen: run.HistoryLen, LastRepeats: run.LastRepeats}
}

// sameStop reports whether a and b are the same stop; nil is the same only as nil.
func sameStop(a, b *RunStop) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// stoppedWhileCovered reports whether run's newest history entry was recorded once its covering pause had begun.
// It answers a stop the dobby did not see happen, as one made before its first tick under the pause.
// The comparison is to the second, the precision of a history time,
// so a stop in the pause's own second counts, whichever of the two came first.
func stoppedWhileCovered(run RunView) bool {
	return !run.PausedSince.IsZero() && !run.StoppedAt.IsZero() && !run.StoppedAt.Before(run.PausedSince.Truncate(time.Second))
}

// holdLiftedSince reports whether a hold covering run was lifted at or after since.
func holdLiftedSince(run RunView, since time.Time) bool {
	return !run.HoldLiftedAt.IsZero() && !run.HoldLiftedAt.Before(since)
}

// handedBackByPause reports whether run stands at a stop a pause hands back:
// a paused stop, or a failed or blocked one batten marked as a pause refusal.
// An awaiting hand-off, and a failure or block the pause did not cause, are left to whoever settles them.
func handedBackByPause(run RunView) bool {
	switch run.State {
	case runStatePaused:
		return true
	case runStateFailed, runStateBlocked:
		return run.PauseRefusal
	}
	return false
}

// nextPauseEpisode returns run's pause episode after this tick's listing, given the one the state record holds.
// While a pause covers the run, a stop the pause hands back becomes the stretch's hand-back.
// That holds for a stop other than the one the run stood at when the stretch began.
// It also holds for the stop it stood at then, when its newest history entry is no older than the covering pause.
// A stop the pause does not hand back leaves the stretch with no hand-back.
// A stretch that starts while an earlier lift's hand-back still stands keeps that hand-back.
// A run running again has no hand-back.
// Any entry carrying a hold reason marks the stretch held, a live one or one lifted since the stretch began.
// Once nothing covers the run the episode is lifted.
// A lifted episode is dropped once it is held, has no hand-back or the run moved off it, and so is a done run's.
// It is also dropped when the pause does not hand back the stop the run stands at.
func nextPauseEpisode(previous *PauseEpisode, run RunView) *PauseEpisode {
	if run.State == runStateDone {
		return nil
	}
	stop := stopOf(run)
	if !run.Covered {
		if previous == nil {
			return nil
		}
		episode := *previous
		episode.Lifted = true
		episode.Held = episode.Held || holdLiftedSince(run, episode.Since)
		if episode.Held || episode.HandBack == nil || !sameStop(stop, episode.HandBack) || !handedBackByPause(run) {
			return nil
		}
		return &episode
	}
	var episode PauseEpisode
	switch {
	case previous != nil && !previous.Lifted:
		episode = *previous
	case previous != nil && sameStop(stop, previous.HandBack):
		episode = PauseEpisode{Before: stop, HandBack: previous.HandBack, Since: previous.Since}
	default:
		episode = PauseEpisode{Before: stop, Since: run.PausedSince}
		if stop != nil && stoppedWhileCovered(run) && handedBackByPause(run) {
			episode.HandBack = stop
		}
	}
	switch {
	case stop == nil:
		episode.HandBack = nil
	case !sameStop(stop, episode.Before):
		episode.HandBack = nil
		if handedBackByPause(run) {
			episode.HandBack = stop
		}
	}
	episode.Held = episode.Held || run.PauseHold || holdLiftedSince(run, episode.Since)
	return &episode
}

// liftResumeOwed reports whether rs holds a lifted episode whose hand-back run still stands at.
func liftResumeOwed(run RunView, rs RunState) bool {
	return rs.Pause != nil && rs.Pause.Lifted && !rs.Pause.Held && rs.Pause.HandBack != nil && sameStop(stopOf(run), rs.Pause.HandBack)
}

// liftResumable reports whether a pass may resume run from the hand-back its lift owes.
// The run stands uncovered, with no cancel under way, no driver lock held and its work not on its parent.
// Its verdict acts, or waits only on a shed pause, which a pass sets aside; a pause intent still holds it.
func liftResumable(run RunView) bool {
	if run.Covered || run.CancelMarker || run.DriverLockHeld || run.ReachedParent {
		return false
	}
	switch {
	case run.Verdict.Answer == runfsm.AnswerAct:
		return true
	case run.Verdict.Answer == runfsm.AnswerWait && run.Verdict.Reason == runfsm.ReasonPaused:
		return !run.Verdict.PausedByIntent
	}
	return false
}

// planLiftPass returns a full pass for a run its lift owes a resume, and none otherwise.
// The pass goes at the lift itself, at the dobby's start and at each probe tick, and never while one is in flight.
// So a resume the child's driver refused because it had not parked is tried again a probe interval later.
func planLiftPass(run RunView, rs RunState, trigger passTrigger) passKind {
	if trigger.InFlight || !liftResumeOwed(run, rs) || !liftResumable(run) {
		return passNone
	}
	if trigger.Lift || trigger.Start || trigger.ProbeTick {
		return passFull
	}
	return passNone
}

// recordPauseEpisodes writes each listed run's next pause episode into the state record s.
// A run with no episode before or after gets no record of its own.
func recordPauseEpisodes(s *State, runs []RunView) {
	for _, run := range runs {
		rs, found := s.Runs[run.Slug]
		next := nextPauseEpisode(rs.Pause, run)
		if !found && next == nil {
			continue
		}
		rs.Pause = next
		if s.Runs == nil {
			s.Runs = map[string]RunState{}
		}
		s.Runs[run.Slug] = rs
	}
}
