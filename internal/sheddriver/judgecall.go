// judgecall.go implements the call that settles a stop through a cold judge agent, whatever the judge's role.
// It reuses or spawns an attempt, waits its agent out and saves the envelope the role makes of the verdict.

package sheddriver

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Judge is one call on a stop: what every role's call shares as fields, and what a role decides for itself as functions.
// E is the envelope type of the role.
// A field is required unless its comment says what nil means.
type Judge[E any] struct {
	// Role names the judge in its records, log lines and texts, such as "tackler".
	Role string
	// RunID is the run whose stop is judged.
	RunID string
	// Status is the run's status at the stop.
	Status shedengine.Status
	// AttemptsRoot is the durable directory holding every attempt of the run.
	AttemptsRoot string
	// AttemptDir names the directory of attempt number.
	AttemptDir func(number int) string
	// MarkerPath is the ephemeral in-flight marker's path.
	MarkerPath string
	// ModelChoice is what the agent is launched on, and Timeout how long one agent may work.
	ModelChoice shuttleengine.ModelChoice
	Timeout     time.Duration
	// Shuttle starts, attaches to and stops the agent.
	Shuttle AgentShuttle
	// Now is the clock.
	Now func() time.Time
	// Closed reports whether the attempt for key, spawned at spawned, was already handed to the run's parent.
	Closed func(key StopKey, spawned time.Time) (bool, error)
	// PausedWithin reports how long a pause covered the run inside the window from to.
	PausedWithin func(from, to time.Time) (time.Duration, error)
	// WayForward is the clause a failed stop of the agent ends its error with.
	WayForward string

	// Prepare checks that a fresh attempt may start after used earlier ones.
	// It returns the attempt's inputs and the prompt for the engine, whose verdict belongs in dir.
	// An error records no attempt and spends none of the spawn budget.
	Prepare func(dir, engine string, used int) (attempt Attempt, prompt string, err error)
	// Spec returns the launch of the agent of the attempt in dir, and Gate what gates its run;
	// an empty gate runs it ungated.
	Spec func(prompt, dir, engine string) shuttleengine.Spec
	Gate func(dir string) shuttleengine.GateSpec
	// HasVerdict reports whether the agent wrote a verdict file in dir, whether or not it reads.
	HasVerdict func(dir string) bool
	// Conclude returns the envelope of an attempt whose agent is done, a missing verdict included.
	Conclude func(attempt Attempt) (E, error)
	// HandBack returns the envelope of a stop the call hands back itself, for cause and with detail as its reason.
	HandBack func(attempt Attempt, cause, detail string) (E, error)
	// AppliedAgain returns the error of a stop whose attempt was applied and which stopped at the same place.
	AppliedAgain func(attempt Attempt) error
	// StartFailed returns the envelope or error of an attempt whose agent did not start.
	StartFailed func(attempt Attempt, err error) (E, error)
	// MarksBeforeStart has the in-flight marker stand before the agent starts, naming no strand until the start returns.
	MarksBeforeStart bool
	// Overridden reports whether the run's parent settled the stop of the attempt in dir itself;
	// nil is a judge no parent overrides.
	Overridden func(dir string) (bool, error)
	// AbsentCause returns the hand-back's cause when no agent is live and none left a verdict;
	// marked is whether the in-flight marker names the attempt's strand.
	// The strand on record must then stop before the stop is handed back.
	// Nil concludes the attempt as it stands, over a strand that fails to stop too.
	AbsentCause func(marked bool) string
}

// judgeStrand is the strand of an attempt's agent and how to end it;
// guid is empty when no record names the strand.
type judgeStrand struct {
	guid string
	stop func() error
}

// strand returns the strand guid names, ended through the shuttle.
func (j Judge[E]) strand(guid string) judgeStrand {
	return judgeStrand{guid: guid, stop: func() error { return j.Shuttle.StopStrand(guid) }}
}

// Settle returns the validated envelope for the judge's stop, and moves no run itself.
// It settles the stop from the newest attempt at it that was not yet handed to the run's parent, spawning nothing.
// Without such an attempt it spawns a fresh one.
func (j Judge[E]) Settle() (E, error) {
	var none E
	attempts, err := ListAttempts(j.AttemptsRoot)
	if err != nil {
		return none, err
	}
	key := StopKeyOf(j.Status)
	for _, attempt := range slices.Backward(attempts) {
		if attempt.StopKey != key {
			continue
		}
		// A row that halts again after the parent's resume can leave the stop key unchanged.
		closed, err := j.Closed(key, attempt.SpawnedAt)
		if err != nil {
			return none, err
		}
		if !closed {
			return j.settleExisting(attempt)
		}
	}
	return j.settleFresh(attempts)
}

// settleExisting settles the stop from attempt, the newest open one for it.
func (j Judge[E]) settleExisting(attempt Attempt) (E, error) {
	var none E
	applied, err := AttemptApplied(attempt.Dir)
	if err != nil {
		return none, err
	}
	if applied {
		return none, j.AppliedAgain(attempt)
	}
	marker, markerFound, markerErr := ReadAttemptMarker(j.MarkerPath)
	markerOfAttempt := markerErr == nil && markerFound && marker.Attempt == attempt.Number
	// A marker with no strand was written before a start that never recorded its strand,
	// so it tells nothing the attempt record does not.
	marked := markerOfAttempt && marker.StrandGUID != ""
	strand := j.strand(attempt.StrandGUID)
	if marked {
		strand = j.strand(marker.StrandGUID)
	}
	if j.HasVerdict(attempt.Dir) {
		return j.stopAndConclude(attempt, strand)
	}
	if markerErr != nil {
		return none, markerErr
	}
	overridden, err := j.overridden(attempt)
	if err != nil {
		return none, err
	}
	if overridden && strand.guid != "" {
		return j.stopOverridden(attempt, strand)
	}
	extended, err := j.extendDeadline(&attempt, strand.guid, markerOfAttempt)
	if err != nil {
		return none, err
	}
	deadline := attempt.Deadline
	if marked && !extended {
		deadline = marker.Deadline
	}
	remaining := deadline.Sub(j.Now())
	switch {
	case remaining > 0:
		return j.attachAndConclude(attempt, strand, remaining, marked)
	case marked:
		return j.stopAndHandBack(attempt, strand, CauseTimeout, fmt.Sprintf("the %s ran past its deadline", j.Role))
	}
	return j.handBack(attempt, CauseMissing, fmt.Sprintf("the %s left no verdict", j.Role))
}

// settleFresh records a new attempt for the stop, spawns its agent and settles the stop from it.
func (j Judge[E]) settleFresh(attempts []Attempt) (E, error) {
	var none E
	number := 1
	if len(attempts) > 0 {
		number = attempts[len(attempts)-1].Number + 1
	}
	dir := j.AttemptDir(number)
	engine := j.Shuttle.EngineName(j.ModelChoice)
	// The prompt must be rendered before the attempt is recorded:
	// a render failure then leaves no attempt a later call reads as open and spends none of the spawn budget.
	attempt, prompt, err := j.Prepare(dir, engine, len(attempts))
	if err != nil {
		return none, err
	}
	attempt.Number, attempt.Dir = number, dir
	attempt.StopKey = StopKeyOf(j.Status)
	attempt.PauseBefore, attempt.PauseAfter = j.Status.PauseBefore, j.Status.PauseAfter
	attempt.SpawnedAt = j.Now()
	attempt.Deadline = attempt.SpawnedAt.Add(j.Timeout)
	if err := WriteAttempt(dir, attempt); err != nil {
		return none, err
	}
	if err := os.WriteFile(AttemptPromptPath(dir), []byte(prompt), 0o644); err != nil {
		return none, fmt.Errorf("%s: write the attempt's prompt: %w", j.Role, err)
	}
	return j.spawn(attempt, j.Spec(prompt, dir, engine))
}

// spawn starts the agent of the recorded attempt on spec and concludes the attempt from its run.
func (j Judge[E]) spawn(attempt Attempt, spec shuttleengine.Spec) (E, error) {
	var none E
	if j.MarksBeforeStart {
		if err := j.writeMarker(attempt, "", "before the start"); err != nil {
			return none, err
		}
	}
	logger.Info("sheddriver: judge spawn", "role", j.Role, "run", j.RunID, "attempt", attempt.Number, "producer", j.Status.CurrentProducer, "state", string(j.Status.State), "deadline", attempt.Deadline)
	run, err := j.Shuttle.Start(spec, j.Gate(attempt.Dir))
	if err != nil {
		if j.MarksBeforeStart {
			err = errors.Join(err, j.removeMarker("the start failed"))
		}
		envelope, err := j.StartFailed(attempt, err)
		return j.finish(attempt, envelope, err)
	}
	attempt.StrandGUID = run.StrandGUID()
	strand := judgeStrand{guid: attempt.StrandGUID, stop: run.Stop}
	if err := j.recordStarted(attempt); err != nil {
		// The run must not proceed beside a live agent nothing tracks,
		// and the marker stays while the agent may still be live.
		if stopErr := strand.stop(); stopErr != nil {
			return none, fmt.Errorf("%w; stopping the %s strand %s also failed: %v", err, j.Role, strand.guid, stopErr)
		}
		return none, errors.Join(err, j.removeMarker("the started strand was not recorded"))
	}
	// The run's parent may have settled the stop before the start recorded a strand it could stop.
	// A mark that does not read is left to the conclusion, which reads it again and returns the error.
	if overridden, err := j.overridden(attempt); err == nil && overridden {
		return j.stopOverridden(attempt, strand)
	}
	result, waitErr := run.Wait()
	return j.concludeWait(attempt, strand, result, waitErr)
}

// recordStarted saves the started agent's strand in its attempt record and in the in-flight marker.
func (j Judge[E]) recordStarted(attempt Attempt) error {
	if err := WriteAttempt(attempt.Dir, attempt); err != nil {
		return err
	}
	return j.writeMarker(attempt, attempt.StrandGUID, "the start returned")
}

// attachAndConclude waits on the live agent of attempt for at most remaining and concludes the attempt.
// strand is what a failed wait stops; when it names none, the attached run's own strand is stopped.
// marked is whether the in-flight marker named strand.
func (j Judge[E]) attachAndConclude(attempt Attempt, strand judgeStrand, remaining time.Duration, marked bool) (E, error) {
	result, found, err := j.attach(attempt, remaining)
	if err == nil && !found {
		return j.concludeAbsent(attempt, strand, marked)
	}
	if strand.guid == "" {
		strand = j.strand(result.StrandGUID)
	}
	return j.concludeWait(attempt, strand, result, err)
}

// attach waits on a live agent of attempt for at most remaining and reports whether it found one.
func (j Judge[E]) attach(attempt Attempt, remaining time.Duration) (shuttleengine.Result, bool, error) {
	spec := j.Spec("", attempt.Dir, j.Shuttle.EngineName(j.ModelChoice))
	spec.Timeout = remaining
	return j.Shuttle.AttachIfLive(spec, j.Gate(attempt.Dir))
}

// concludeAbsent concludes attempt when no agent is live to wait on; a verdict on disk wins.
func (j Judge[E]) concludeAbsent(attempt Attempt, strand judgeStrand, marked bool) (E, error) {
	if j.AbsentCause == nil || j.HasVerdict(attempt.Dir) {
		return j.stopAndConclude(attempt, strand)
	}
	cause, detail := j.AbsentCause(marked), fmt.Sprintf("no %s is live for the attempt and it left no verdict", j.Role)
	if strand.guid == "" {
		return j.handBack(attempt, cause, detail)
	}
	return j.stopAndHandBack(attempt, strand, cause, detail)
}

// concludeWait concludes attempt after a wait on strand ended with result and waitErr.
// A verdict on disk wins whatever the wait reported.
// A timeout extends the deadline by the time a pause covered the run and the time the run waited at usage limits;
// when that moves it past now, the wait goes on for the remainder.
// Any other run that did not finish is stopped and handed back.
func (j Judge[E]) concludeWait(attempt Attempt, strand judgeStrand, result shuttleengine.Result, waitErr error) (E, error) {
	var none E
	for {
		if j.HasVerdict(attempt.Dir) {
			return j.stopAndConclude(attempt, strand)
		}
		switch {
		case waitErr != nil:
			return j.stopAndHandBack(attempt, strand, CauseDied, fmt.Sprintf("waiting on the %s failed: %v", j.Role, waitErr))
		case result.Outcome == shuttleengine.OutcomeTimeout:
			extended, err := j.extendDeadline(&attempt, strand.guid, true)
			if err != nil {
				return none, err
			}
			if !extended {
				return j.stopAndHandBack(attempt, strand, CauseTimeout, fmt.Sprintf("the %s ran past its deadline", j.Role))
			}
			var found bool
			result, found, waitErr = j.attach(attempt, attempt.Deadline.Sub(j.Now()))
			if waitErr == nil && !found {
				return j.concludeAbsent(attempt, strand, false)
			}
			if strand.guid == "" {
				strand.guid = result.StrandGUID
			}
			strand = j.strand(strand.guid)
		case result.Outcome == shuttleengine.OutcomeAPIError:
			return j.stopAndHandBack(attempt, strand, CauseAPIError, fmt.Sprintf("the %s's session failed on an API error: %s", j.Role, result.APIError))
		case result.Outcome != shuttleengine.OutcomeDone:
			return j.stopAndHandBack(attempt, strand, CauseDied, fmt.Sprintf("the %s ended %s without a verdict", j.Role, result.Outcome))
		default:
			return j.handBack(attempt, CauseMissing, fmt.Sprintf("the %s finished without writing a verdict", j.Role))
		}
	}
}

// extendDeadline moves attempt's deadline out so the agent's working time, not the wall time, bounds its run.
// The time since the spawn that a pause covered the run counts toward no deadline.
// Neither does the time the run of strand guid waited at usage limits.
// A paused time or usage-limit wait that cannot be read counts as none and is only logged;
// an empty guid has no wait to read.
// It reports false and changes nothing when the extended deadline is not later than the current deadline or than now.
// Otherwise it rewrites the attempt record with the new deadline, and with marks the in-flight marker too.
func (j Judge[E]) extendDeadline(attempt *Attempt, guid string, marks bool) (bool, error) {
	now := j.Now()
	paused, err := j.PausedWithin(attempt.SpawnedAt, now)
	if err != nil {
		logger.Warn("sheddriver: judge paused time unreadable", "role", j.Role, "run", j.RunID, "attempt", attempt.Number, "error", err)
		paused = 0
	}
	var waited time.Duration
	if guid != "" {
		waited, err = j.Shuttle.UsageLimitWaitWithin(guid, attempt.SpawnedAt, now)
		if err != nil {
			logger.Warn("sheddriver: judge usage-limit wait unreadable", "role", j.Role, "run", j.RunID, "attempt", attempt.Number, "error", err)
			waited = 0
		}
	}
	deadline := attempt.SpawnedAt.Add(j.Timeout + paused + waited)
	if !deadline.After(attempt.Deadline) || !deadline.After(now) {
		return false, nil
	}
	attempt.Deadline = deadline
	if err := WriteAttempt(attempt.Dir, *attempt); err != nil {
		return false, err
	}
	if !marks {
		return true, nil
	}
	if err := j.writeMarker(*attempt, guid, "deadline extended"); err != nil {
		return false, err
	}
	return true, nil
}

// writeMarker writes the in-flight marker of attempt, naming strand guid, and logs the write with why.
// The run's log then shows when the marker stood, and with which strand and deadline.
func (j Judge[E]) writeMarker(attempt Attempt, guid, why string) error {
	marker := AttemptMarker{Attempt: attempt.Number, StrandGUID: guid, Deadline: attempt.Deadline}
	if err := WriteAttemptMarker(j.MarkerPath, marker); err != nil {
		return err
	}
	logger.Info("sheddriver: judge marker written", "role", j.Role, "run", j.RunID, "attempt", marker.Attempt, "strand", guid, "deadline", marker.Deadline, "why", why)
	return nil
}

// removeMarker removes the in-flight marker and logs the removal with why.
func (j Judge[E]) removeMarker(why string) error {
	if err := RemoveAttemptMarker(j.MarkerPath); err != nil {
		return err
	}
	logger.Info("sheddriver: judge marker removed", "role", j.Role, "run", j.RunID, "why", why)
	return nil
}

// overridden reports whether the run's parent settled the stop of attempt itself.
func (j Judge[E]) overridden(attempt Attempt) (bool, error) {
	if j.Overridden == nil {
		return false, nil
	}
	return j.Overridden(attempt.Dir)
}

// stopOverridden stops strand and hands back attempt, whose stop the run's parent settled itself.
func (j Judge[E]) stopOverridden(attempt Attempt, strand judgeStrand) (E, error) {
	return j.stopAndHandBack(attempt, strand, CauseOverridden, fmt.Sprintf("the run's parent settled the stop itself while the %s judged it", j.Role))
}

// stopAndHandBack stops strand, logs it and hands the stop back with cause.
// A stop that fails is returned as an error:
// the agent may still be live, and the run must not proceed beside it.
func (j Judge[E]) stopAndHandBack(attempt Attempt, strand judgeStrand, cause, detail string) (E, error) {
	logger.Warn("sheddriver: judge stopped", "role", j.Role, "run", j.RunID, "attempt", attempt.Number, "strand", strand.guid, "cause", cause)
	if err := strand.stop(); err != nil {
		var none E
		return none, fmt.Errorf("%s: stop the %s strand %s: %w; %s", j.Role, j.Role, strand.guid, err, j.WayForward)
	}
	return j.handBack(attempt, cause, detail)
}

// stopAndConclude ends strand, when a record names one, and concludes attempt from its verdict file.
// An agent that wrote its verdict has no work left, and its idle session would otherwise stand until removed by hand.
// A stop that fails is logged and the verdict still stands, since the strand then stays as it would without the stop.
func (j Judge[E]) stopAndConclude(attempt Attempt, strand judgeStrand) (E, error) {
	if strand.guid != "" {
		if err := strand.stop(); err != nil {
			logger.Warn("sheddriver: judge strand not ended after its verdict", "role", j.Role, "run", j.RunID, "attempt", attempt.Number, "strand", strand.guid, "error", err)
		}
	}
	envelope, err := j.Conclude(attempt)
	return j.finish(attempt, envelope, err)
}

// handBack settles the stop with a hand-back the call made itself.
func (j Judge[E]) handBack(attempt Attempt, cause, detail string) (E, error) {
	envelope, err := j.HandBack(attempt, cause, detail)
	return j.finish(attempt, envelope, err)
}

// finish removes the in-flight marker and saves envelope in the directory of attempt.
// With makeErr, the error of making the envelope, it saves nothing and returns that error.
func (j Judge[E]) finish(attempt Attempt, envelope E, makeErr error) (E, error) {
	var none E
	if makeErr != nil {
		return none, makeErr
	}
	if err := j.removeMarker("the stop is settled"); err != nil {
		return none, err
	}
	if err := WriteAttemptEnvelope(attempt.Dir, envelope); err != nil {
		return none, err
	}
	return envelope, nil
}
