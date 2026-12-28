// resumeintent.go decides which runs' pause intents a resume clears, and refuses a run whose state forbids it.

package tenderengine

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// RunIntent holds the seams over one run's pause intent.
type RunIntent struct {
	// Stands reports whether the run's record holds a pause intent, on disk or as last committed.
	Stands func() (bool, error)
	// Verdict returns the act rule's answer over the run, with what a resume sets aside cleared.
	Verdict func() (runfsm.Verdict, error)
	// Clear removes the run's pause intent, and returns an error for one it must leave standing.
	Clear func() error
}

// resumeLifts reports whether a resume of slug lifts the entry live, given the adopt hold.
// An empty slug is a resume of the whole hub.
func resumeLifts(hold BoltHoldState, live pauserecord.Entry, slug string) bool {
	switch {
	case hold.Standing && live.Caller == pauserecord.BoltHoldCaller && live.Scope != pauserecord.ScopeHub:
		return false
	case slug == "":
		return live.HoldReason == ""
	default:
		return live.Scope == slug
	}
}

// refuseByVerdict asks verdict whether the run of slug may resume, and returns the refusal of any answer but act.
// A terminal wait is no refusal, since a resume drives nothing.
// retry is the quoted command a refusal names to run again.
func refuseByVerdict(slug, retry string, verdict func() (runfsm.Verdict, error)) error {
	answer, err := verdict()
	if err != nil {
		return fmt.Errorf("resume: read the state of %s to decide whether it may resume: %w; way forward: fix the cause, then run %s again", slug, err, retry)
	}
	if answer.Answer == runfsm.AnswerWait && answer.Reason == runfsm.ReasonTerminal {
		return nil
	}
	return answer.Refusal(slug, retry)
}

// clearIntent runs clear over the run of slug and wraps its error with the way forward, which names retry.
// A clear refused over a hold names retry as the way to lift the hold.
func clearIntent(slug, retry string, clear func() error) error {
	err := clear()
	switch {
	case errors.Is(err, shedrun.ErrPauseIntentHolds):
		return fmt.Errorf("resume: leave the pause of %s standing: %w; way forward: to lift the hold, run %s", slug, err, retry)
	case err != nil:
		return fmt.Errorf("resume: clear the pause intent of %s: %w; way forward: fix the cause, then run %s again", slug, err, retry)
	}
	return nil
}

// clearLiftedIntents clears the pause intent of each run whose own live entry a resume with no slug lifts.
// It returns the entries that may be lifted, and a note for each entry whose intent could not be cleared.
func clearLiftedIntents(deps Deps, intentOf func(slug string) RunIntent) (liftable []pauserecord.Entry, kept []SessionNote, err error) {
	hold, err := readResumeHold(deps, pauserecord.Record{}, "", `"lym tender resume"`)
	if err != nil {
		return nil, nil, err
	}
	record, err := pauserecord.Read(deps.RecordPath)
	if err != nil {
		return nil, nil, err
	}
	for _, live := range record.Live {
		if live.Scope == pauserecord.ScopeHub || !resumeLifts(hold, live, "") {
			continue
		}
		if err := clearStandingIntent(live.Scope, intentOf(live.Scope)); err != nil {
			kept = append(kept, SessionNote{Slug: live.Scope, Reason: err.Error()})
			continue
		}
		liftable = append(liftable, live)
	}
	return liftable, kept, nil
}

// clearStandingIntent clears the pause intent of the run of slug, when one stands and this machine owns the run.
// It returns nil for a run another machine owns, whose intent it leaves to that machine.
func clearStandingIntent(slug string, run RunIntent) error {
	retry := fmt.Sprintf("%q", "lym tender resume "+slug)
	stands, err := run.Stands()
	if err != nil {
		return fmt.Errorf("resume: read the pause intent of %s: %w; way forward: fix the cause, then run %s again", slug, err, retry)
	}
	if !stands {
		return nil
	}
	ownedElsewhere := false
	refusal := refuseByVerdict(slug, retry, func() (runfsm.Verdict, error) {
		verdict, err := run.Verdict()
		ownedElsewhere = verdict.Reason == runfsm.ReasonOwnedElsewhere
		return verdict, err
	})
	if ownedElsewhere {
		// A resume naming the slug is refused here too, so an entry left live could not be lifted on this machine.
		return nil
	}
	if refusal != nil {
		return refusal
	}
	return clearIntent(slug, retry, run.Clear)
}

// containsEntry reports whether entries holds the same pause as entry.
func containsEntry(entries []pauserecord.Entry, entry pauserecord.Entry) bool {
	return slices.ContainsFunc(entries, func(candidate pauserecord.Entry) bool { return sameEntry(candidate, entry) })
}
