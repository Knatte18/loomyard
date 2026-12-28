// call.go implements the arbiter call for a stop the run's driver cannot settle.
// It returns the validated verdict of a cold arbiter agent on the stop.

package shedarbiter

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// overriddenReason and overriddenQuestion are the reason and question of the hand-on that ends an overridden attempt:
// the run's parent settled the stop itself while the arbiter judged it, and its decision stands.
const (
	overriddenReason   = "the run's parent settled the stop itself while the arbiter judged it"
	overriddenQuestion = "You settled this stop yourself while the arbiter judged it, so its attempt ended unjudged; resume the run on your recorded decision."
)

// Input is what one call is told about the stop it settles.
type Input struct {
	// RunID is the run whose stop is judged.
	RunID string
	// EnvelopePath is the stop envelope the driver saved.
	EnvelopePath string
	// ReportPath is the driver's stop or fork report; empty when there is none.
	ReportPath string
	// CaseBriefPath is the tackler's case brief; empty when the stop reached the arbiter without one.
	CaseBriefPath string
	// HandBackPath is the verdict file of the tackler's hand-back the arbiter takes before the run's parent;
	// empty when the stop reached the arbiter any other way.
	HandBackPath string
}

// Deps is every seam and fixed value a call reads.
type Deps struct {
	// Closed reports whether the attempt for key, spawned at spawned, was already handed to the run's parent.
	Closed func(key sheddriver.StopKey, spawned time.Time) (bool, error)
	// ReadStatus reads the run's status; found is false when it has no status file.
	ReadStatus func() (status shedengine.Status, found bool, err error)
	// Settings is the resolved arbiter role.
	Settings sheddriver.ArbiterSettings
	// ArbiterDir is the durable directory holding every attempt of the run.
	ArbiterDir string
	// AttemptDir returns the directory of the attempt with the given number.
	AttemptDir func(number int) string
	// MarkerPath is the ephemeral in-flight marker's path.
	MarkerPath string
	// Producers is the run's producer list, for goto checks.
	Producers []shedengine.ProducerDef
	// GotoGuard is the recipe's check of a verdict's goto target, returning why it is refused; nil admits every target.
	GotoGuard shedengine.GotoGuard
	// Stop holds the reads that decide whether the stop is eligible.
	Stop arbiterstop.Readers
	// PendingCirclingDecision reports whether a circling decision is recorded and unsettled at a Bouncer row;
	// it is false at any other row.
	PendingCirclingDecision func(producer string) (bool, error)
	// WithdrawCirclingDecision moves aside the pending circling decision at a Bouncer row, leaving its escalation pending.
	// It is called only for a decision at a budget escalation that the budget rules close.
	WithdrawCirclingDecision func(producer string) error
	// ScopeClosed reports whether the task's scope is closed at producer.
	// It is closed when the row runs at or past the first Code-Review round.
	// It is read only for an accepted budget escalation that leaves BLOCKING findings open.
	ScopeClosed func(producer string) (bool, error)
	// RecordRulings writes each ruling into the run's decision record and commits the record;
	// it is called only for a resume that carries rulings.
	RecordRulings func(rulings []discussionparser.Ruling) error
	// PausedWithin reports how long a pause covered the run inside the window from to.
	PausedWithin func(from, to time.Time) (time.Duration, error)
	// Prompt holds the prompt inputs that do not vary per attempt; StencilsDir is where the arbiter stencil is read from.
	Prompt      PromptInput
	StencilsDir string
	// AmendmentTarget is the row a plan amendment routes to, or "none";
	// it can differ from one spawn to the next, as the plan is approved mid-drive.
	AmendmentTarget func() string
	// Worktree reads the task's code worktree the arbiter may edit and commit in;
	// nil keeps the arbiter to a verdict, with no edit of its own.
	Worktree *WorktreeSeam
	// Shuttle starts, attaches to and stops the arbiter.
	Shuttle sheddriver.AgentShuttle
	// Now is the clock.
	Now func() time.Time
	// RelaunchRunID is the run id the re-launch line names.
	RelaunchRunID string
	// HandBackWayForward is the clause every refusal of the call ends with, naming how the run's parent finds the stop.
	// Empty takes the default hand-back clause.
	HandBackWayForward string
}

// stopEnvelope is the part of the driver's stop envelope the call reads.
type stopEnvelope struct {
	Kind      string `json:"kind"`
	Transient string `json:"transient"`
}

// Call is one settlement of a stop over a status read at its start.
type Call struct {
	deps   Deps
	in     Input
	status shedengine.Status
	stop   stopEnvelope
	key    sheddriver.StopKey
}

// wayForward returns the clause deps' refusals end with.
func wayForward(deps Deps) string {
	if deps.HandBackWayForward == "" {
		return arbiterstop.HandBackWayForward
	}
	return deps.HandBackWayForward
}

// refusal builds an error whose way forward is the hand-back to the run's parent.
func refusal(deps Deps, format string, args ...any) error {
	return fmt.Errorf("arbiter: "+format+"; %s", append(args, wayForward(deps))...)
}

// NewCall returns a call for the stop, holding the run's status and the stop envelope as they are now.
func NewCall(deps Deps, in Input) (*Call, error) {
	status, found, err := deps.ReadStatus()
	if err != nil {
		return nil, refusal(deps, "status or envelope unreadable: the status file: %v", err)
	}
	if !found {
		return nil, refusal(deps, "status or envelope unreadable: the run has no status file")
	}
	data, err := os.ReadFile(in.EnvelopePath)
	if err != nil {
		return nil, refusal(deps, "status or envelope unreadable: the stop envelope: %v", err)
	}
	var stop stopEnvelope
	if err := json.Unmarshal(data, &stop); err != nil {
		return nil, refusal(deps, "status or envelope unreadable: the stop envelope %s: %v", in.EnvelopePath, err)
	}
	return &Call{deps: deps, in: in, status: status, stop: stop, key: sheddriver.StopKeyOf(status)}, nil
}

// Settle returns the validated verdict for the call's stop:
// an earlier attempt's when one arbitrated this stop and was not yet handed to the run's parent, else a fresh attempt's.
// For such an earlier attempt it spawns nothing, and it waits on that attempt's arbiter when it is live.
// It spawns at most the run's arbiter spawn budget of agents, a count no restart resets,
// and it moves no run itself.
func (c *Call) Settle() (loomengine.ArbiterEnvelope, error) {
	attempts, err := loomengine.ListArbiterAttempts(c.deps.ArbiterDir)
	if err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	for i := len(attempts) - 1; i >= 0; i-- {
		if attempts[i].StopKey != c.key {
			continue
		}
		// A row that halts again after the parent's resume can leave the stop key unchanged.
		closed, err := c.deps.Closed(c.key, attempts[i].SpawnedAt)
		if err != nil {
			return loomengine.ArbiterEnvelope{}, err
		}
		if closed {
			continue
		}
		return c.settleExisting(attempts[i])
	}
	return c.settleFresh(attempts)
}

// settleExisting settles the stop from attempt, the newest one for it, spawning nothing.
func (c *Call) settleExisting(attempt loomengine.ArbiterAttempt) (loomengine.ArbiterEnvelope, error) {
	applied, err := loomengine.ArbiterApplied(attempt.Dir)
	if err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	if applied {
		return loomengine.ArbiterEnvelope{}, refusal(c.deps, "an applied resume left the stop key unchanged: attempt %d was applied and the run stopped at the same place", attempt.Number)
	}
	marker, markerFound, markerErr := loomengine.ReadArbiterMarker(c.deps.MarkerPath)
	// A marker with no strand was written before a start that never recorded its strand,
	// so it tells nothing the attempt record does not.
	markerOwned := markerErr == nil && markerFound && marker.Attempt == attempt.Number && marker.StrandGUID != ""
	guid := attempt.StrandGUID
	if markerOwned {
		guid = marker.StrandGUID
	}
	if _, found, verdictErr := loomengine.ReadArbiterVerdict(loomengine.ArbiterVerdictPath(attempt.Dir)); found || verdictErr != nil {
		if guid == "" {
			return c.conclude(attempt)
		}
		return c.stopAndConclude(attempt, func() error { return c.deps.Shuttle.StopStrand(guid) }, guid)
	}
	if markerErr != nil {
		return loomengine.ArbiterEnvelope{}, markerErr
	}
	// The run's parent settled the stop while this attempt's strand ran, so the strand is stopped rather than waited on.
	overridden, err := loomengine.ArbiterOverridden(attempt.Dir)
	if err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	if overridden && guid != "" {
		return c.stopAndHandOn(attempt, guid, sheddriver.CauseOverridden, overriddenReason)
	}
	markerOfAttempt := markerFound && marker.Attempt == attempt.Number
	extended, err := c.extendDeadline(&attempt, guid, markerOfAttempt)
	if err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	if extended && markerOwned {
		marker.Deadline = attempt.Deadline
	}
	now := c.deps.Now()
	switch {
	case markerOwned && !now.Before(marker.Deadline):
		return c.stopAndHandOn(attempt, marker.StrandGUID, sheddriver.CauseTimeout, "the arbiter ran past its deadline")
	case markerOwned:
		return c.attachAndConclude(attempt, marker.StrandGUID, marker.Deadline.Sub(now), sheddriver.CauseDied)
	case attempt.Deadline.After(now):
		return c.attachAndConclude(attempt, attempt.StrandGUID, attempt.Deadline.Sub(now), sheddriver.CauseMissing)
	}
	return c.handOn(attempt, sheddriver.CauseMissing, "the arbiter left no verdict")
}

// attachAndConclude waits on the live arbiter of attempt for at most remaining and concludes the attempt.
// guid is the strand a failed wait stops; when it is empty the attached run's own strand is stopped.
// absentCause is the cause of the hand-on when no arbiter is live and none left a verdict.
func (c *Call) attachAndConclude(attempt loomengine.ArbiterAttempt, guid string, remaining time.Duration, absentCause string) (loomengine.ArbiterEnvelope, error) {
	result, found, err := c.attach(attempt, remaining)
	if err == nil && !found {
		return c.concludeUnattached(attempt, func() error { return c.deps.Shuttle.StopStrand(guid) }, guid, absentCause)
	}
	if guid == "" {
		guid = result.StrandGUID
	}
	return c.concludeWait(attempt, result, err, func() error { return c.deps.Shuttle.StopStrand(guid) }, guid)
}

// concludeUnattached concludes attempt when there is no live arbiter to wait on.
// A verdict on disk wins, else the attempt reads as a hand-on with absentCause.
// The strand guid names is stopped through stop either way; an empty guid stops nothing.
func (c *Call) concludeUnattached(attempt loomengine.ArbiterAttempt, stop func() error, guid, absentCause string) (loomengine.ArbiterEnvelope, error) {
	const detail = "no arbiter is live for the attempt and it left no verdict"
	_, found, verdictErr := loomengine.ReadArbiterVerdict(loomengine.ArbiterVerdictPath(attempt.Dir))
	hasVerdict := found || verdictErr != nil
	switch {
	case hasVerdict && guid != "":
		return c.stopAndConclude(attempt, stop, guid)
	case hasVerdict:
		return c.conclude(attempt)
	case guid != "":
		return c.stopRunAndHandOn(attempt, stop, guid, absentCause, detail)
	}
	return c.handOn(attempt, absentCause, detail)
}

// attach waits on a live arbiter of attempt for at most remaining.
func (c *Call) attach(attempt loomengine.ArbiterAttempt, remaining time.Duration) (shuttleengine.Result, bool, error) {
	verdictPath := loomengine.ArbiterVerdictPath(attempt.Dir)
	spec := Spec("", verdictPath, c.deps.Shuttle.EngineName(c.deps.Settings.ModelChoice), c.deps.Settings)
	spec.Timeout = remaining
	return c.deps.Shuttle.AttachIfLive(spec, VerdictGate(verdictPath))
}

// extendDeadline moves attempt's deadline out so the arbiter's working time, not the wall time, bounds its run.
// The time since the spawn that a pause covered the run counts toward no deadline.
// Neither does the time the run of strand guid waited at usage limits.
// A paused time or usage-limit wait that cannot be read counts as none and is only logged;
// an empty guid has no wait to read.
// It reports false and changes nothing when the extended deadline is not later than the current deadline or than now.
// Otherwise it rewrites the attempt record with the new deadline, and with writeMarker the in-flight marker too.
func (c *Call) extendDeadline(attempt *loomengine.ArbiterAttempt, guid string, writeMarker bool) (bool, error) {
	now := c.deps.Now()
	paused, err := c.deps.PausedWithin(attempt.SpawnedAt, now)
	if err != nil {
		logger.Warn("loom: arbiter paused time unreadable", "run", c.in.RunID, "attempt", attempt.Number, "error", err)
		paused = 0
	}
	var waited time.Duration
	if guid != "" {
		waited, err = c.deps.Shuttle.UsageLimitWaitWithin(guid, attempt.SpawnedAt, now)
		if err != nil {
			logger.Warn("loom: arbiter usage-limit wait unreadable", "run", c.in.RunID, "attempt", attempt.Number, "error", err)
			waited = 0
		}
	}
	deadline := attempt.SpawnedAt.Add(c.deps.Settings.Timeout + paused + waited)
	if !deadline.After(attempt.Deadline) || !deadline.After(now) {
		return false, nil
	}
	attempt.Deadline = deadline
	if err := loomengine.WriteArbiterAttempt(attempt.Dir, *attempt); err != nil {
		return false, err
	}
	if !writeMarker {
		return true, nil
	}
	marker := loomengine.ArbiterMarker{Attempt: attempt.Number, StrandGUID: guid, Deadline: deadline}
	if err := c.writeMarker(marker, "deadline extended"); err != nil {
		return false, err
	}
	return true, nil
}

// writeMarker writes marker as the in-flight marker and logs the write with why,
// so the run's log shows when the hold on the settling verbs stood, and with which strand and deadline.
func (c *Call) writeMarker(marker loomengine.ArbiterMarker, why string) error {
	if err := loomengine.WriteArbiterMarker(c.deps.MarkerPath, marker); err != nil {
		return err
	}
	logger.Info("loom: arbiter marker written", "run", c.in.RunID, "attempt", marker.Attempt, "strand", marker.StrandGUID, "deadline", marker.Deadline, "why", why)
	return nil
}

// removeMarker removes the in-flight marker and logs the removal with why.
func (c *Call) removeMarker(why string) error {
	if err := loomengine.RemoveArbiterMarker(c.deps.MarkerPath); err != nil {
		return err
	}
	logger.Info("loom: arbiter marker removed", "run", c.in.RunID, "why", why)
	return nil
}

// settleFresh spawns a new arbiter for an eligible stop within the spawn budget, and settles the stop from it.
func (c *Call) settleFresh(attempts []loomengine.ArbiterAttempt) (loomengine.ArbiterEnvelope, error) {
	stop, briefPath, err := arbiterstop.CheckStop(c.status, c.stop.Kind, c.stop.Transient, c.deps.Stop)
	if err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	settings := c.deps.Settings
	if settings.MaxSpawns == 0 {
		// The budget may be the run's own module's key rather than shed.yaml's, so the text names both.
		return loomengine.ArbiterEnvelope{}, refusal(c.deps, "off: the run's arbiter spawn budget is 0; the run's own module key sets it, else %s", sheddriver.ArbiterMaxSpawnsName())
	}
	if len(attempts) >= settings.MaxSpawns {
		return loomengine.ArbiterEnvelope{}, refusal(c.deps, "spawn budget spent: the run has used %d of its %d arbiter spawns", len(attempts), settings.MaxSpawns)
	}

	var snapshot *sheddriver.WorktreeSnapshot
	var changes map[string]string
	if c.deps.Worktree != nil {
		read, err := c.deps.Worktree.Snapshot()
		if err != nil {
			return loomengine.ArbiterEnvelope{}, refusal(c.deps, "the worktree could not be read before the spawn: %v", err)
		}
		snapshot = &read
		changes, err = c.deps.Worktree.Changes()
		if err != nil {
			return loomengine.ArbiterEnvelope{}, refusal(c.deps, "the worktree's uncommitted paths could not be read before the spawn: %v", err)
		}
	}

	number := 1
	if len(attempts) > 0 {
		number = attempts[len(attempts)-1].Number + 1
	}
	dir := c.deps.AttemptDir(number)

	promptInput := c.deps.Prompt
	promptInput.RunID = c.in.RunID
	promptInput.EnvelopePath = c.in.EnvelopePath
	promptInput.ReportPath = c.in.ReportPath
	promptInput.BriefPath = briefPath
	promptInput.CaseBriefPath = c.in.CaseBriefPath
	promptInput.HandBackPath = c.in.HandBackPath
	promptInput.VerdictPath = loomengine.ArbiterVerdictPath(dir)
	promptInput.AmendmentTarget = c.deps.AmendmentTarget()
	promptInput.MayEdit = c.deps.Worktree != nil
	if stop.EscalationCause == shedadapters.EscalationBudget {
		promptInput.BudgetFacts = c.budgetPromptFacts()
	}
	promptInput.ExtraRound = c.extraRoundReading()
	engine := c.deps.Shuttle.EngineName(settings.ModelChoice)
	prompt, err := Prompt(c.deps.StencilsDir, engine, promptInput)
	if err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}

	now := c.deps.Now()
	attempt := loomengine.ArbiterAttempt{
		Number:        number,
		StopKey:       c.key,
		PauseBefore:   c.status.PauseBefore,
		PauseAfter:    c.status.PauseAfter,
		SpawnedAt:     now,
		Deadline:      now.Add(settings.Timeout),
		EnvelopePath:  c.in.EnvelopePath,
		ReportPath:    c.in.ReportPath,
		CaseBriefPath: c.in.CaseBriefPath,
		Snapshot:      snapshot,
		Changes:       changes,
		Dir:           dir,
	}
	if err := loomengine.WriteArbiterAttempt(dir, attempt); err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	if err := os.WriteFile(loomengine.ArbiterPromptPath(dir), []byte(prompt), 0o644); err != nil {
		return loomengine.ArbiterEnvelope{}, fmt.Errorf("arbiter: write the attempt's prompt: %w", err)
	}

	// The marker is the hold on the settling verbs, so it stands before the agent can run its first command:
	// the start can return as late as the session's end.
	if err := c.writeMarker(loomengine.ArbiterMarker{Attempt: number, Deadline: attempt.Deadline}, "before the start"); err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	logger.Info("loom: arbiter spawn", "run", c.in.RunID, "attempt", number, "producer", c.status.CurrentProducer, "state", string(c.status.State), "deadline", attempt.Deadline)
	run, err := c.deps.Shuttle.Start(Spec(prompt, promptInput.VerdictPath, engine, settings), VerdictGate(promptInput.VerdictPath))
	if err != nil {
		return loomengine.ArbiterEnvelope{}, fmt.Errorf("arbiter: start the arbiter agent: %w; %s", errors.Join(err, c.removeMarker("the start failed")), wayForward(c.deps))
	}
	attempt.StrandGUID = run.StrandGUID()
	if err := c.recordStartedArbiter(dir, attempt); err != nil {
		// The run must not proceed beside a live arbiter nothing tracks,
		// and the hold stays while the arbiter may still be live.
		if stopErr := run.Stop(); stopErr != nil {
			return loomengine.ArbiterEnvelope{}, fmt.Errorf("%w; stopping the arbiter strand %s also failed: %v", err, attempt.StrandGUID, stopErr)
		}
		return loomengine.ArbiterEnvelope{}, errors.Join(err, c.removeMarker("the started strand was not recorded"))
	}
	// The run's parent may have settled the stop before the start recorded a strand it could stop.
	// A mark that does not read is left to the conclusion, which reads it again and returns the error.
	if overridden, err := loomengine.ArbiterOverridden(dir); err == nil && overridden {
		return c.stopRunAndHandOn(attempt, run.Stop, attempt.StrandGUID, sheddriver.CauseOverridden, overriddenReason)
	}

	result, waitErr := run.Wait()
	return c.concludeWait(attempt, result, waitErr, run.Stop, attempt.StrandGUID)
}

// recordStartedArbiter saves the started arbiter's strand in its attempt record and in the in-flight marker.
func (c *Call) recordStartedArbiter(dir string, attempt loomengine.ArbiterAttempt) error {
	if err := loomengine.WriteArbiterAttempt(dir, attempt); err != nil {
		return err
	}
	marker := loomengine.ArbiterMarker{Attempt: attempt.Number, StrandGUID: attempt.StrandGUID, Deadline: attempt.Deadline}
	return c.writeMarker(marker, "the start returned")
}

// concludeWait concludes attempt after a wait ended with result and waitErr.
// A verdict on disk wins whatever the wait reported, and the strand is stopped through stop.
// A timeout extends the deadline by the time a pause covered the run and the time the run waited at usage limits;
// when that moves it past now, the arbiter gets the remainder.
// Otherwise a run that did not finish is stopped through stop and reads as a hand-on.
func (c *Call) concludeWait(attempt loomengine.ArbiterAttempt, result shuttleengine.Result, waitErr error, stop func() error, guid string) (loomengine.ArbiterEnvelope, error) {
	for {
		if _, found, verdictErr := loomengine.ReadArbiterVerdict(loomengine.ArbiterVerdictPath(attempt.Dir)); found || verdictErr != nil {
			return c.stopAndConclude(attempt, stop, guid)
		}
		switch {
		case waitErr != nil:
			return c.stopRunAndHandOn(attempt, stop, guid, sheddriver.CauseDied, fmt.Sprintf("waiting on the arbiter failed: %v", waitErr))
		case result.Outcome == shuttleengine.OutcomeTimeout:
			extended, err := c.extendDeadline(&attempt, guid, true)
			if err != nil {
				return loomengine.ArbiterEnvelope{}, err
			}
			if !extended {
				return c.stopRunAndHandOn(attempt, stop, guid, sheddriver.CauseTimeout, "the arbiter ran past its deadline")
			}
			var found bool
			result, found, waitErr = c.attach(attempt, attempt.Deadline.Sub(c.deps.Now()))
			if waitErr == nil && !found {
				return c.concludeUnattached(attempt, stop, guid, sheddriver.CauseMissing)
			}
			if guid == "" {
				guid = result.StrandGUID
			}
			stop = func() error { return c.deps.Shuttle.StopStrand(guid) }
		case result.Outcome == shuttleengine.OutcomeAPIError:
			return c.stopRunAndHandOn(attempt, stop, guid, sheddriver.CauseAPIError, fmt.Sprintf("the arbiter's session failed on an API error: %s", result.APIError))
		case result.Outcome != shuttleengine.OutcomeDone:
			return c.stopRunAndHandOn(attempt, stop, guid, sheddriver.CauseDied, fmt.Sprintf("the arbiter ended %s without a verdict", result.Outcome))
		default:
			return c.handOn(attempt, sheddriver.CauseMissing, "the arbiter finished without writing a verdict")
		}
	}
}

// stopAndHandOn stops strand guid, logs it and reads the attempt as a hand-on with cause.
func (c *Call) stopAndHandOn(attempt loomengine.ArbiterAttempt, guid, cause, detail string) (loomengine.ArbiterEnvelope, error) {
	return c.stopRunAndHandOn(attempt, func() error { return c.deps.Shuttle.StopStrand(guid) }, guid, cause, detail)
}

// stopRunAndHandOn runs stop, logs it and reads the attempt as a hand-on with cause.
// A failed stop is returned as an error:
// the arbiter may still be live, and the run must not proceed beside it.
func (c *Call) stopRunAndHandOn(attempt loomengine.ArbiterAttempt, stop func() error, guid, cause, detail string) (loomengine.ArbiterEnvelope, error) {
	logger.Warn("loom: arbiter stopped", "run", c.in.RunID, "attempt", attempt.Number, "strand", guid, "cause", cause)
	if err := stop(); err != nil {
		return loomengine.ArbiterEnvelope{}, fmt.Errorf("arbiter: stop the arbiter strand %s: %w; %s", guid, err, wayForward(c.deps))
	}
	return c.handOn(attempt, cause, detail)
}

// stopAndConclude runs stop to end the strand guid names, then concludes attempt from its verdict file.
// An arbiter that wrote its verdict has no work left, and its idle session would otherwise stand until removed by hand.
// A stop that fails is logged and the verdict still stands, since the strand then stays as it would without the stop.
func (c *Call) stopAndConclude(attempt loomengine.ArbiterAttempt, stop func() error, guid string) (loomengine.ArbiterEnvelope, error) {
	if err := stop(); err != nil {
		logger.Warn("loom: arbiter strand not ended after its verdict", "run", c.in.RunID, "attempt", attempt.Number, "strand", guid, "error", err)
	}
	return c.conclude(attempt)
}

// conclude validates the attempt's verdict file and finishes the call with it.
// A resume is handed on when the worktree the arbiter left fails readEdits or the resume's precondition;
// an agent's own hand-on keeps its question, followed by the arbiter's commits and any problem with the worktree.
// Every hand-on also withdraws a recorded decision the budget rules close.
// An attempt the run's parent overrode is handed on with cause overridden, whatever its verdict.
func (c *Call) conclude(attempt loomengine.ArbiterAttempt) (loomengine.ArbiterEnvelope, error) {
	overridden, err := loomengine.ArbiterOverridden(attempt.Dir)
	if err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	if overridden {
		return c.handOn(attempt, sheddriver.CauseOverridden, overriddenReason)
	}
	verdict, found, err := loomengine.ReadArbiterVerdict(loomengine.ArbiterVerdictPath(attempt.Dir))
	if err != nil {
		return c.handOn(attempt, sheddriver.CauseUnparseable, err.Error())
	}
	if !found {
		return c.handOn(attempt, sheddriver.CauseMissing, "the arbiter left no verdict")
	}
	edits := c.readEdits(attempt)
	question := verdict.Question
	if verdict.Verdict == loomengine.ArbiterVerdictResume {
		if edits.problem != "" {
			return c.handOnWith(attempt, edits, sheddriver.CausePrecondition, edits.problem)
		}
		if problem := c.resumePrecondition(verdict, edits.commits); problem != "" {
			return c.handOnWith(attempt, edits, sheddriver.CausePrecondition, problem)
		}
	} else {
		withdrawn, err := c.withdrawClosedDecision(attempt)
		if err != nil {
			return loomengine.ArbiterEnvelope{}, err
		}
		question = edits.appendTo(question) + withdrawn
	}
	envelope := loomengine.ArbiterEnvelope{
		Verdict:     verdict.Verdict,
		Reason:      verdict.Reason,
		Question:    question,
		Goto:        verdict.Goto,
		Verbs:       verdict.Verbs,
		Attempt:     attempt.Number,
		AttemptDir:  attempt.Dir,
		VerdictPath: loomengine.ArbiterVerdictPath(attempt.Dir),
		Commits:     edits.commits,
	}
	if verdict.Verdict == loomengine.ArbiterVerdictResume {
		envelope.Relaunch = fmt.Sprintf("lym shed step %s --until-stop --arbiter-attempt %d", c.deps.RelaunchRunID, attempt.Number)
		envelope.Rulings = verdict.Rulings
	}
	return c.finish(envelope)
}

// resumePrecondition returns what stops a resume from being sound at the call's stop, or empty when nothing does.
// commits are the arbiter's own commits: a resume after any needs a goto, so the run's own rows check them.
// Rulings that are not the arbiter's to make at the stop are not sound either.
func (c *Call) resumePrecondition(verdict loomengine.ArbiterVerdict, commits []string) string {
	if len(commits) > 0 && verdict.Goto == "" {
		return "a resume after the arbiter's commits needs a goto target, so the run's own rows check them, and the verdict names none"
	}
	if problem := c.rulingPrecondition(verdict.Rulings); problem != "" {
		return problem
	}
	switch c.status.State {
	case shedengine.StateAwaiting:
		pending, err := c.deps.PendingCirclingDecision(c.status.CurrentProducer)
		if err != nil {
			return fmt.Sprintf("the circling decision could not be read: %v", err)
		}
		if !pending {
			return "a resume at a review escalation needs its circling decision recorded first, and none is pending"
		}
		if problem := c.budgetPrecondition(); problem != "" {
			return problem
		}
	case shedengine.StateBlocked:
		if verdict.Goto == "" {
			return "a resume at a blocked stop needs a goto target, and the verdict names none"
		}
	}
	if verdict.Goto != "" {
		if err := shedengine.CheckGotoTarget(c.deps.Producers, c.status, verdict.Goto, c.in.RunID); err != nil {
			return err.Error()
		}
		if c.deps.GotoGuard != nil {
			refused, err := c.deps.GotoGuard(verdict.Goto)
			if err != nil {
				return fmt.Sprintf("the goto target %q could not be checked: %v", verdict.Goto, err)
			}
			if refused != "" {
				return fmt.Sprintf("the goto target %q is refused: %s", verdict.Goto, refused)
			}
		}
	}
	return ""
}

// handOn finishes the call with a hand-on the call made itself, over the edits the arbiter left in the worktree.
func (c *Call) handOn(attempt loomengine.ArbiterAttempt, cause, detail string) (loomengine.ArbiterEnvelope, error) {
	return c.handOnWith(attempt, c.readEdits(attempt), cause, detail)
}

// handOnWith finishes the call with a hand-on the call made itself.
// Its question names cause and, for an API error, the error itself;
// it then names the arbiter's commits and any problem with the worktree, which the envelope also lists.
// On an attempt the run's parent overrode, the hand-on carries cause overridden.
// It then withdraws no decision, since the decision on record is the parent's own.
func (c *Call) handOnWith(attempt loomengine.ArbiterAttempt, edits attemptEdits, cause, detail string) (loomengine.ArbiterEnvelope, error) {
	overridden, err := loomengine.ArbiterOverridden(attempt.Dir)
	if err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	if overridden {
		return c.finish(loomengine.ArbiterEnvelope{
			Verdict:     loomengine.ArbiterVerdictHandOn,
			Reason:      overriddenReason,
			Question:    edits.appendTo(overriddenQuestion),
			Cause:       sheddriver.CauseOverridden,
			Attempt:     attempt.Number,
			AttemptDir:  attempt.Dir,
			VerdictPath: loomengine.ArbiterVerdictPath(attempt.Dir),
			Commits:     edits.commits,
		})
	}
	question := fmt.Sprintf("The arbiter could not settle this stop (%s); decide it yourself and report the choice in the stop report.", sheddriver.HandBackQuestionCause(cause, detail))
	withdrawn, err := c.withdrawClosedDecision(attempt)
	if err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	return c.finish(loomengine.ArbiterEnvelope{
		Verdict:     loomengine.ArbiterVerdictHandOn,
		Reason:      detail,
		Question:    edits.appendTo(question) + withdrawn,
		Cause:       cause,
		Attempt:     attempt.Number,
		AttemptDir:  attempt.Dir,
		VerdictPath: loomengine.ArbiterVerdictPath(attempt.Dir),
		Commits:     edits.commits,
	})
}

// finish removes the in-flight marker and saves envelope in its attempt directory.
func (c *Call) finish(envelope loomengine.ArbiterEnvelope) (loomengine.ArbiterEnvelope, error) {
	if err := c.removeMarker("the stop is settled"); err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	if err := loomengine.WriteArbiterEnvelope(loomengine.ArbiterEnvelopePath(envelope.AttemptDir), envelope); err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	return envelope, nil
}
