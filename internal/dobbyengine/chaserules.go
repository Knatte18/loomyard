// chaserules.go decides, ahead of any effect, whether a probe tick chases a stall and what it does about one it chases.

package dobbyengine

import (
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// chaseStep is how far a stall's chase has come on one probe tick.
type chaseStep int

const (
	// chaseHold leaves the stall alone: a pause holds it, or its first chase is not yet due.
	chaseHold chaseStep = iota
	// chaseFirst sends the stall its first chase.
	chaseFirst
	// chaseChased follows up a stall already chased.
	chaseChased
)

// chaseMove is what one probe tick does about one stall.
// The zero chaseMove holds the stall.
type chaseMove struct {
	step chaseStep
	// piecer reports whether a piecer may take the first chase in place of the orch.
	piecer bool
	// post reports whether a chased stall has stood long enough to be posted when the orch answers nothing.
	post bool
	// again reports whether a chased stall is due for a further chase.
	again bool
}

// nextChaseMove returns what a probe tick at now does about stall at stop.
// A first chase falls due once the stall has stood its kind's due time under chaseAfter,
// counted from when it began, or from the later end of a cover or pause.
// A chased stall is chased again once chaseAfter has passed since its latest chase or lift.
// The machine sleeps count toward neither for a stall that counts awake time.
func nextChaseMove(stop knockOffStop, stall StallState, now time.Time, chaseAfter time.Duration, sleeps []pauserecord.Interval) chaseMove {
	if !stall.HeldAt.IsZero() {
		return chaseMove{}
	}
	if stall.ChasedAt.IsZero() {
		from := stall.Since
		if stall.LiftedAt.After(from) {
			from = stall.LiftedAt
		}
		if stallElapsed(stall.Kind, from, now, sleeps) < chaseDue(stall.Kind, chaseAfter) {
			return chaseMove{}
		}
		return chaseMove{step: chaseFirst, piecer: piecerTakesStall(stop, stall)}
	}
	sinceLast := stallElapsed(stall.Kind, lastChase(stall), now, sleeps)
	return chaseMove{
		step:  chaseChased,
		post:  postDue(stall, sinceLast, chaseAfter),
		again: sinceLast >= chaseAfter,
	}
}

// stallSkipped reports whether a probe tick leaves stalls[i] unchased.
// It does so for a question while unasked, the open questions not having read, and for a stall of an unread kind.
// It also does so for a stall that a chased stall at its place covers, and for one a wait of waits keeps quiet.
// It records on stalls[i] when a cover over it began or ended.
func stallSkipped(stalls []StallState, i int, unasked bool, unreadKinds []string, waits []ChaseWait, now time.Time) bool {
	stall := stalls[i]
	if (unasked && stall.Kind == stallKindQuestion) || slices.Contains(unreadKinds, stall.Kind) {
		return true
	}
	return coverStall(stalls, i, waits, now) || chaseWaitStands(waits, stall.Key, now)
}
