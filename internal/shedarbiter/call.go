// call.go implements the arbiter call for a stop the run's driver cannot settle.
// It returns the validated verdict of a cold arbiter agent on the stop.

package shedarbiter

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/discussionparser"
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
	// Commands is the command group whose verbs act on the run, named in the re-launch line and the goto refusals.
	// Empty reads as `lym loom`.
	Commands string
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
	return &Call{deps: deps, in: in, status: status, stop: stop}, nil
}

// Settle returns the validated verdict for the call's stop:
// an earlier attempt's when one arbitrated this stop and was not yet handed to the run's parent, else a fresh attempt's.
// For such an earlier attempt it spawns nothing, and it waits on that attempt's arbiter when it is live.
// It spawns at most the run's arbiter spawn budget of agents, a count no restart resets,
// and it moves no run itself.
func (c *Call) Settle() (loomengine.ArbiterEnvelope, error) {
	settings := c.deps.Settings
	return sheddriver.Judge[loomengine.ArbiterEnvelope]{
		Role:         loomengine.ArbiterRole,
		RunID:        c.in.RunID,
		Status:       c.status,
		AttemptsRoot: c.deps.ArbiterDir,
		AttemptDir:   c.deps.AttemptDir,
		MarkerPath:   c.deps.MarkerPath,
		ModelChoice:  settings.ModelChoice,
		Timeout:      settings.Timeout,
		Shuttle:      c.deps.Shuttle,
		Now:          c.deps.Now,
		Closed:       c.deps.Closed,
		PausedWithin: c.deps.PausedWithin,
		WayForward:   wayForward(c.deps),
		Prepare:      c.prepare,
		Spec: func(prompt, dir, engine string) shuttleengine.Spec {
			return Spec(prompt, sheddriver.AttemptVerdictPath(dir), engine, settings)
		},
		Gate: func(dir string) shuttleengine.GateSpec { return VerdictGate(sheddriver.AttemptVerdictPath(dir)) },
		HasVerdict: func(dir string) bool {
			_, found, err := loomengine.ReadArbiterVerdict(sheddriver.AttemptVerdictPath(dir))
			return found || err != nil
		},
		Conclude: c.conclude,
		HandBack: c.handOn,
		AppliedAgain: func(attempt sheddriver.Attempt) error {
			return refusal(c.deps, "an applied resume left the stop key unchanged: attempt %d was applied and the run stopped at the same place", attempt.Number)
		},
		StartFailed: func(_ sheddriver.Attempt, err error) (loomengine.ArbiterEnvelope, error) {
			return loomengine.ArbiterEnvelope{}, fmt.Errorf("arbiter: start the arbiter agent: %w; %s", err, wayForward(c.deps))
		},
		// The marker is the hold on the settling verbs, so it stands before the agent can run its first command:
		// the start can return as late as the session's end.
		MarksBeforeStart: true,
		Overridden:       loomengine.ArbiterOverridden,
		AbsentCause: func(marked bool) string {
			if marked {
				return sheddriver.CauseDied
			}
			return sheddriver.CauseMissing
		},
	}.Settle()
}

// prepare returns the inputs and prompt of a fresh attempt whose files belong in dir.
// The stop must be one the arbiter may settle, and used must be within the spawn budget.
func (c *Call) prepare(dir, engine string, used int) (sheddriver.Attempt, string, error) {
	var none sheddriver.Attempt
	stop, briefPath, err := arbiterstop.CheckStop(c.status, c.stop.Kind, c.stop.Transient, c.deps.Stop)
	if err != nil {
		return none, "", err
	}
	maxSpawns := c.deps.Settings.MaxSpawns
	if maxSpawns == 0 {
		// The budget may be the run's own module's key rather than shed.yaml's, so the text names both.
		return none, "", refusal(c.deps, "off: the run's arbiter spawn budget is 0; the run's own module key sets it, else %s", sheddriver.ArbiterMaxSpawnsName())
	}
	if used >= maxSpawns {
		return none, "", refusal(c.deps, "spawn budget spent: the run has used %d of its %d arbiter spawns", used, maxSpawns)
	}
	attempt := sheddriver.Attempt{EnvelopePath: c.in.EnvelopePath, ReportPath: c.in.ReportPath, CaseBriefPath: c.in.CaseBriefPath}
	if c.deps.Worktree != nil {
		snapshot, err := c.deps.Worktree.Snapshot()
		if err != nil {
			return none, "", refusal(c.deps, "the worktree could not be read before the spawn: %v", err)
		}
		attempt.Snapshot = &snapshot
		attempt.Changes, err = c.deps.Worktree.Changes()
		if err != nil {
			return none, "", refusal(c.deps, "the worktree's uncommitted paths could not be read before the spawn: %v", err)
		}
	}

	promptInput := c.deps.Prompt
	promptInput.RunID = c.in.RunID
	promptInput.EnvelopePath = c.in.EnvelopePath
	promptInput.ReportPath = c.in.ReportPath
	promptInput.BriefPath = briefPath
	promptInput.CaseBriefPath = c.in.CaseBriefPath
	promptInput.HandBackPath = c.in.HandBackPath
	promptInput.VerdictPath = sheddriver.AttemptVerdictPath(dir)
	promptInput.AmendmentTarget = c.deps.AmendmentTarget()
	promptInput.MayEdit = c.deps.Worktree != nil
	if stop.EscalationCause == shedadapters.EscalationBudget {
		promptInput.BudgetFacts = c.budgetPromptFacts()
	}
	promptInput.ExtraRound = c.extraRoundReading()
	prompt, err := Prompt(c.deps.StencilsDir, engine, promptInput)
	if err != nil {
		return none, "", err
	}
	return attempt, prompt, nil
}

// conclude returns the envelope of the attempt's verdict file, once the verdict is validated.
// A resume is handed on when the worktree the arbiter left fails readEdits or the resume's precondition;
// an agent's own hand-on keeps its question, followed by the arbiter's commits and any problem with the worktree.
// Every hand-on also withdraws a recorded decision the budget rules close.
// An attempt the run's parent overrode is handed on with cause overridden, whatever its verdict.
func (c *Call) conclude(attempt sheddriver.Attempt) (loomengine.ArbiterEnvelope, error) {
	overridden, err := loomengine.ArbiterOverridden(attempt.Dir)
	if err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	if overridden {
		return c.handOn(attempt, sheddriver.CauseOverridden, overriddenReason)
	}
	verdict, found, err := loomengine.ReadArbiterVerdict(sheddriver.AttemptVerdictPath(attempt.Dir))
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
		VerdictPath: sheddriver.AttemptVerdictPath(attempt.Dir),
		Commits:     edits.commits,
	}
	if verdict.Verdict == loomengine.ArbiterVerdictResume {
		envelope.Relaunch = fmt.Sprintf("%s --until-stop --arbiter-attempt %d", shedengine.RunCommand(c.deps.Commands, "step", c.deps.RelaunchRunID), attempt.Number)
		envelope.Rulings = verdict.Rulings
	}
	return envelope, nil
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
		if err := shedengine.CheckGotoTarget(c.deps.Producers, c.status, verdict.Goto, shedengine.RunCommand(c.deps.Commands, "status", c.in.RunID)); err != nil {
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

// handOn returns the envelope of a hand-on the call made itself, over the edits the arbiter left in the worktree.
func (c *Call) handOn(attempt sheddriver.Attempt, cause, detail string) (loomengine.ArbiterEnvelope, error) {
	return c.handOnWith(attempt, c.readEdits(attempt), cause, detail)
}

// handOnWith returns the envelope of a hand-on the call made itself.
// Its question names cause and, for an API error, the error itself;
// it then names the arbiter's commits and any problem with the worktree, which the envelope also lists.
// On an attempt the run's parent overrode, the hand-on carries cause overridden.
// It then withdraws no decision, since the decision on record is the parent's own.
func (c *Call) handOnWith(attempt sheddriver.Attempt, edits attemptEdits, cause, detail string) (loomengine.ArbiterEnvelope, error) {
	envelope := loomengine.ArbiterEnvelope{
		Verdict:     loomengine.ArbiterVerdictHandOn,
		Attempt:     attempt.Number,
		AttemptDir:  attempt.Dir,
		VerdictPath: sheddriver.AttemptVerdictPath(attempt.Dir),
		Commits:     edits.commits,
	}
	overridden, err := loomengine.ArbiterOverridden(attempt.Dir)
	if err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	if overridden {
		envelope.Reason, envelope.Cause = overriddenReason, sheddriver.CauseOverridden
		envelope.Question = edits.appendTo(overriddenQuestion)
		return envelope, nil
	}
	withdrawn, err := c.withdrawClosedDecision(attempt)
	if err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	envelope.Reason, envelope.Cause = detail, cause
	envelope.Question = edits.appendTo(sheddriver.HandBackQuestion(loomengine.ArbiterRole, cause, detail)) + withdrawn
	return envelope, nil
}
