// tackler.go implements the shed driver's call to a cold tackler agent at a stop no rule settles.
// The call returns the validated envelope and moves no run itself.

package sheddriver

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Causes beyond the shared ones that a tackler envelope carries when the call, not the agent, made the hand-back.
const (
	tacklerCauseQuestion  = "question"
	tacklerCauseCaseBrief = "case-brief"
)

// TacklerSettings is the tackler role's resolved model choice, timeout and spawn budget.
type TacklerSettings struct {
	shuttleengine.ModelChoice
	// Timeout is how long one tackler spawn may run.
	Timeout time.Duration
	// MaxSpawns is how many tackler spawns a run may use;
	// zero turns the tackler off.
	MaxSpawns int
}

// ErrTacklerUnavailable is returned when the tackler is switched off or its spawn budget is spent.
var ErrTacklerUnavailable = errors.New("tackler unavailable")

// ErrTacklerResumeReturned is returned when an attempt's resume was applied,
// and the run stopped at the same stop key again.
var ErrTacklerResumeReturned = errors.New("tackler resume returned")

// TacklerDeps is every seam and fixed value the call reads.
type TacklerDeps struct {
	// Closed reports whether the attempt for key, spawned at spawned, was already handed to the parent.
	// A hand-back settle record for key later than spawned marks it so.
	Closed func(key StopKey, spawned time.Time) (bool, error)
	// ReadStatus reads the run's status;
	// found is false when it has no status file.
	ReadStatus func() (status shedengine.Status, found bool, err error)
	// Settings is the resolved tackler role.
	Settings TacklerSettings
	// TacklerDir is the durable directory holding every attempt of the run.
	TacklerDir string
	// AttemptDir names the directory of attempt number.
	AttemptDir func(number int) string
	// MarkerPath is the ephemeral in-flight marker's path.
	MarkerPath string
	// Producers is the run's producer list, for goto checks.
	Producers []shedengine.ProducerDef
	// Commands is the command group whose verbs act on the run, named in a goto refusal; empty reads as `lym loom`.
	Commands string
	// Snapshot reads the worktree state a tackler must leave as it found it.
	// It is nil for a recipe that keeps no tamper comparison;
	// the call then records an empty snapshot.
	Snapshot func() (WorktreeSnapshot, error)
	// PausedWithin reports how long the hub's pause record covered the run's slug inside the window from to.
	PausedWithin func(from, to time.Time) (time.Duration, error)
	// Recipe is the one-line description of the recipe the run belongs to, filled into the tackler's prompt.
	Recipe string
	// GotoRoutedFrom is whether a resume may name the row the halting history entry was routed from as well as the current row.
	GotoRoutedFrom bool
	// GotoGuard is the recipe's told check of a goto target, run on a verdict's goto after the producer checks;
	// nil admits every target.
	GotoGuard shedengine.GotoGuard
	// Prompt holds the prompt inputs that do not vary per attempt;
	// StencilsDir is where the tackler stencil is read from.
	Prompt      TacklerPromptInput
	StencilsDir string
	// Shuttle starts, attaches to and stops the tackler.
	Shuttle AgentShuttle
	// Now is the clock.
	Now func() time.Time
}

// TacklerInput is what one call carries about the stop it judges.
type TacklerInput struct {
	// RunID is the run whose stop is judged.
	RunID string
	// EnvelopePath is the stop envelope the driver saved.
	EnvelopePath string
	// ReportPath is the driver's stop report; empty when there is none.
	ReportPath string
	// TraceCopy is the copy of the stopped step's trace.
	TraceCopy string
	// StderrPath is the stopped step's stderr capture.
	StderrPath string
}

// TacklerCall is one call over a status read at its start.
type TacklerCall struct {
	deps   TacklerDeps
	in     TacklerInput
	status shedengine.Status
}

// tacklerRefusal builds an error whose way forward is the hand-back to the run's parent.
func tacklerRefusal(format string, args ...any) error {
	return fmt.Errorf("tackler: "+format+"; %s", append(args, HandBackWayForward)...)
}

// NewTacklerCall reads the status and returns a call over it.
func NewTacklerCall(deps TacklerDeps, in TacklerInput) (*TacklerCall, error) {
	status, found, err := deps.ReadStatus()
	if err != nil {
		return nil, tacklerRefusal("status unreadable: the status file: %v", err)
	}
	if !found {
		return nil, tacklerRefusal("status unreadable: the run has no status file")
	}
	return &TacklerCall{deps: deps, in: in, status: status}, nil
}

// Settle returns the validated envelope for the call's stop.
// It reuses the newest attempt that judged this stop and was not yet handed to the parent.
// Otherwise it spawns a fresh attempt.
// It returns ErrTacklerUnavailable when the tackler is off or its spawn budget is spent.
// It returns ErrTacklerResumeReturned when the stop's attempt was applied and the run stopped at the same place.
func (c *TacklerCall) Settle() (TacklerEnvelope, error) {
	settings := c.deps.Settings
	return Judge[TacklerEnvelope]{
		Role:         TacklerRole,
		RunID:        c.in.RunID,
		Status:       c.status,
		AttemptsRoot: c.deps.TacklerDir,
		AttemptDir:   c.deps.AttemptDir,
		MarkerPath:   c.deps.MarkerPath,
		ModelChoice:  settings.ModelChoice,
		Timeout:      settings.Timeout,
		Shuttle:      c.deps.Shuttle,
		Now:          c.deps.Now,
		Closed:       c.deps.Closed,
		PausedWithin: c.deps.PausedWithin,
		WayForward:   HandBackWayForward,
		Prepare:      c.prepare,
		Spec: func(prompt, dir, engine string) shuttleengine.Spec {
			return tacklerSpec(prompt, AttemptVerdictPath(dir), c.status.CurrentProducer, engine, settings)
		},
		Gate: func(string) shuttleengine.GateSpec { return nil },
		HasVerdict: func(dir string) bool {
			_, found, err := ReadTacklerVerdict(AttemptVerdictPath(dir))
			return found || err != nil
		},
		Conclude: c.conclude,
		HandBack: c.handBack,
		AppliedAgain: func(attempt Attempt) error {
			return fmt.Errorf("%w: attempt %d was applied and the run stopped at the same place", ErrTacklerResumeReturned, attempt.Number)
		},
		StartFailed: func(attempt Attempt, err error) (TacklerEnvelope, error) {
			return c.handBack(attempt, CauseDied, fmt.Sprintf("starting the tackler failed: %v", err))
		},
	}.Settle()
}

// prepare returns the inputs and prompt of a fresh attempt whose files belong in dir, within the spawn budget.
func (c *TacklerCall) prepare(dir, engine string, used int) (Attempt, string, error) {
	maxSpawns := c.deps.Settings.MaxSpawns
	if maxSpawns == 0 {
		// The budget may be the run's own module's key rather than shed.yaml's, so the text names both.
		return Attempt{}, "", fmt.Errorf("%w: the run's tackler spawn budget is 0, which turns the tackler off; the run's own module key sets it, else %s", ErrTacklerUnavailable, configengine.KeyName(configModule, "tackler_max_spawns"))
	}
	if used >= maxSpawns {
		return Attempt{}, "", fmt.Errorf("%w: spawn budget spent: the run has used %d of its %d tackler spawns", ErrTacklerUnavailable, used, maxSpawns)
	}
	var snapshot WorktreeSnapshot
	if c.deps.Snapshot != nil {
		var err error
		snapshot, err = c.deps.Snapshot()
		if err != nil {
			return Attempt{}, "", tacklerRefusal("the worktree snapshot: %v", err)
		}
	}

	promptInput := c.deps.Prompt
	promptInput.RunID = c.in.RunID
	promptInput.Recipe = c.deps.Recipe
	promptInput.GotoRows = formatGotoRows(c.gotoRows())
	promptInput.EnvelopePath = c.in.EnvelopePath
	promptInput.ReportPath = c.in.ReportPath
	promptInput.TraceCopy = c.in.TraceCopy
	promptInput.StderrPath = c.in.StderrPath
	promptInput.VerdictPath = AttemptVerdictPath(dir)
	promptInput.CaseBriefPath = TacklerCaseBriefPath(dir)
	prompt, err := RenderTacklerPrompt(c.deps.StencilsDir, engine, promptInput)
	if err != nil {
		return Attempt{}, "", err
	}
	return Attempt{EnvelopePath: c.in.EnvelopePath, ReportPath: c.in.ReportPath, Snapshot: &snapshot}, prompt, nil
}

// conclude returns the envelope of the attempt's verdict file, once the verdict is validated.
func (c *TacklerCall) conclude(attempt Attempt) (TacklerEnvelope, error) {
	verdict, found, err := ReadTacklerVerdict(AttemptVerdictPath(attempt.Dir))
	if err != nil {
		return c.handBack(attempt, CauseUnparseable, err.Error())
	}
	if !found {
		return c.handBack(attempt, CauseMissing, "the tackler left no verdict")
	}
	envelope := TacklerEnvelope{
		Verdict:     verdict.Verdict,
		Reason:      verdict.Reason,
		Question:    verdict.Question,
		Goto:        verdict.Goto,
		Attempt:     attempt.Number,
		AttemptDir:  attempt.Dir,
		VerdictPath: AttemptVerdictPath(attempt.Dir),
	}
	switch verdict.Verdict {
	case TacklerVerdictHandBack:
		if verdict.Question == "" {
			return c.handBack(attempt, tacklerCauseQuestion, "a hand-back verdict names no question for the run's parent")
		}
	case TacklerVerdictEscalate:
		caseBrief := TacklerCaseBriefPath(attempt.Dir)
		// The brief is no declared output of the spawn, so one left in its earlier place is taken over here.
		if err := agentdirs.Adopt(caseBrief); err != nil {
			return TacklerEnvelope{}, tacklerRefusal("the case brief: %v", err)
		}
		if info, err := os.Stat(caseBrief); err != nil || info.Size() == 0 {
			return c.handBack(attempt, tacklerCauseCaseBrief, fmt.Sprintf("an escalate verdict needs a case brief at %s, and it is missing or empty", caseBrief))
		}
		envelope.CaseBriefPath = caseBrief
	case TacklerVerdictResume:
		if problem := c.resumePrecondition(verdict); problem != "" {
			return c.handBack(attempt, CausePrecondition, problem)
		}
	}
	return envelope, nil
}

// gotoRows lists the rows a resume may name: the status's current row.
// When a resume may name the halting entry's routed-from row as well, it also lists the last history entry's producer.
func (c *TacklerCall) gotoRows() []string {
	rows := []string{c.status.CurrentProducer}
	if !c.deps.GotoRoutedFrom {
		return rows
	}
	if history := c.status.History; len(history) > 0 {
		if routedFrom := history[len(history)-1].Producer; routedFrom != c.status.CurrentProducer {
			rows = append(rows, routedFrom)
		}
	}
	return rows
}

// resumePrecondition returns what stops a resume from being sound at the call's stop, or empty when nothing does.
// A goto may name only the rows the stop lists,
// and the recipe's told guard may refuse one of them;
// the guard's refusal or error text is the answer.
func (c *TacklerCall) resumePrecondition(verdict TacklerVerdict) string {
	if verdict.Goto == "" {
		if c.status.State == shedengine.StateBlocked {
			return "a resume at a blocked stop needs a goto target, and the verdict names none"
		}
		return ""
	}
	if rows := c.gotoRows(); !slices.Contains(rows, verdict.Goto) {
		return fmt.Sprintf("a tackler goto names only %s, and %q is none of them", formatGotoRows(rows), verdict.Goto)
	}
	if err := shedengine.CheckGotoTarget(c.deps.Producers, c.status, verdict.Goto, shedengine.RunCommand(c.deps.Commands, "status", c.in.RunID)); err != nil {
		return err.Error()
	}
	if c.deps.GotoGuard != nil {
		refusal, err := c.deps.GotoGuard(verdict.Goto)
		if err != nil {
			return err.Error()
		}
		return refusal
	}
	return ""
}

// formatGotoRows renders rows as backticked names joined by "or".
func formatGotoRows(rows []string) string {
	quoted := make([]string, len(rows))
	for i, row := range rows {
		quoted[i] = "`" + row + "`"
	}
	return strings.Join(quoted, " or ")
}

// handBack returns the envelope of a hand-back the call made itself.
// The question names cause, and for an API error also the error itself.
func (c *TacklerCall) handBack(attempt Attempt, cause, detail string) (TacklerEnvelope, error) {
	return TacklerEnvelope{
		Verdict:     TacklerVerdictHandBack,
		Reason:      detail,
		Question:    HandBackQuestion(TacklerRole, cause, detail),
		Cause:       cause,
		Attempt:     attempt.Number,
		AttemptDir:  attempt.Dir,
		VerdictPath: AttemptVerdictPath(attempt.Dir),
	}, nil
}
