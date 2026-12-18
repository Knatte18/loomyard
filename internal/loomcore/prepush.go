// prepush.go decides a loom run's pre-push check: whether it applies, how it settles a stop and what a pause posts.
// It also decides which pushers pass the hub's pause gate.

package loomcore

import "fmt"

// PushSkipReads are the reads the choice of skipping the pre-push check makes.
// Each runs only when the ones before it left the answer open.
type PushSkipReads struct {
	// PushesOff reports whether pushes or git are off.
	PushesOff bool
	// IsPrime reads whether the pair is the hub's prime.
	IsPrime func() (bool, error)
	// PauseCovers reads whether a pause the check yields to covers the run.
	PauseCovers func() bool
	// CurrentRow reads the row the run's status file names and whether the run is done.
	// row is empty for a run with no status file.
	CurrentRow func() (row string, done bool, err error)
	// FinalizeRow is the row that judges origin and its owners itself.
	FinalizeRow string
}

// PushCheckSkips reports whether a run's commit or push needs no pre-push check.
// It needs none when pushes or git are off, the pair is the prime, or a pause the check yields to covers the run.
// It also needs none while the run stands at FinalizeRow and is not done.
// A failed read is returned with false.
func PushCheckSkips(r PushSkipReads) (bool, error) {
	if r.PushesOff {
		return true, nil
	}
	prime, err := r.IsPrime()
	if err != nil || prime {
		return prime, err
	}
	if r.PauseCovers() {
		return true, nil
	}
	row, done, err := r.CurrentRow()
	if err != nil {
		return false, err
	}
	return row == r.FinalizeRow && !done, nil
}

// PushStop is why the pre-push check stops a run's push; its zero value stops nothing.
type PushStop struct {
	// Reason says why, with the way forward.
	Reason string
	// Owned marks another machine's ownership of the run.
	Owned bool
	// Resumes marks a stop whose pause `lym tender resume` lifts once the way forward ran.
	Resumes bool
	// Rescue names the repository sides whose tips go to rescue branches.
	Rescue []string
	// OriginHeads holds origin's tips of the branches it moved past, which tell one divergence from the next.
	OriginHeads string
}

// WithResume returns the reason, closed by the resume of the run slug when the stop takes one.
func (s PushStop) WithResume(slug string) string {
	if !s.Resumes {
		return s.Reason
	}
	return fmt.Sprintf("%s; then `lym tender resume %s`", s.Reason, slug)
}

// PauseReason returns the lym reason the pause entry of a run this stop pauses carries.
func (s PushStop) PauseReason() string {
	return "the pre-push check stopped the run: " + s.Reason
}

// PushStopAction is how the pre-push check settles a stop.
type PushStopAction int

const (
	// PushStopPauses pauses the run and stops the push.
	PushStopPauses PushStopAction = iota
	// PushStopHalts stops the push and pauses nothing.
	PushStopHalts
	// PushStopGoesOn settles the stop while the push goes on, by rescue branches or by a pause.
	PushStopGoesOn
)

// PushStopActionOf returns how the check settles stop; pusher marks the check of the run's own pusher.
// Another machine's ownership halts every push and pauses nothing, since the dobby's catch-up hands the run over.
// The pusher's check settles every other stop while its push goes on.
// Any other check halts a stop that names sides to rescue and pauses nothing:
// a pause would stop the run for what origin did to its branches, while its pusher keeps its tips on origin.
// Every other stop pauses the run.
func PushStopActionOf(stop PushStop, pusher bool) PushStopAction {
	switch {
	case stop.Owned:
		return PushStopHalts
	case pusher:
		return PushStopGoesOn
	case len(stop.Rescue) > 0:
		return PushStopHalts
	}
	return PushStopPauses
}

// PrePushPauseNotice returns the notice of a stop that pauses the run slug before its push; reason says why.
// paused is false when a pause already covered the run, and pauseErr is the pause's failure.
func PrePushPauseNotice(slug, reason string, paused bool, pauseErr error) string {
	switch {
	case pauseErr != nil:
		return fmt.Sprintf("%s: paused before its push: %s; the pause failed (%v), so the run's next push stops again", slug, reason, pauseErr)
	case !paused:
		return fmt.Sprintf("%s: stopped before its push, already paused: %s", slug, reason)
	}
	return fmt.Sprintf("%s: paused before its push: %s", slug, reason)
}

// PusherPauseNotice returns the notice of a pusher's stop that pauses the run slug and lets its push go; reason says why.
// paused is false when a pause already covered the run, and pauseErr is the pause's failure.
// It is empty for a run a pause already covered, which the pause's own notice already told.
func PusherPauseNotice(slug, reason string, paused bool, pauseErr error) string {
	switch {
	case pauseErr != nil:
		return fmt.Sprintf("%s: paused, its push goes on: %s; the pause failed (%v)", slug, reason, pauseErr)
	case !paused:
		return ""
	}
	return fmt.Sprintf("%s: paused, its push goes on: %s", slug, reason)
}

// PusherPassesPauseGate reports whether a pusher's git calls pass the hub's pause gate.
// A pause of the hub holds no run's commits off origin, so every pusher passes.
// The board's pusher alone yields, since its branch carries no run's commits.
func PusherPassesPauseGate(boardTarget bool) bool {
	return !boardTarget
}
