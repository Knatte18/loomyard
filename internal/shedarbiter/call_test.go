package shedarbiter

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fakeShuttle is a scripted sheddriver.AgentShuttle: it records every call except the usage-limit wait reads.
// It runs the scripted hooks inside Wait and AttachIfLive, where the real arbiter would write its verdict.
// It runs onStart inside Start, where the real arbiter may already run its first commands.
// Every usage-limit wait read answers usageLimitWait and usageLimitWaitErr, whatever the strand and window.
type fakeShuttle struct {
	starts       []shuttleengine.Spec
	attaches     []shuttleengine.Spec
	gates        []shuttleengine.GateSpec
	stoppedGUIDs []string
	runStops     int

	onStart    func(spec shuttleengine.Spec)
	startErr   error
	runGUID    string
	onWait     func(spec shuttleengine.Spec)
	waitResult shuttleengine.Result
	waitErr    error

	attachFound  bool
	attachErr    error
	attachResult shuttleengine.Result
	onAttach     func(spec shuttleengine.Spec)

	usageLimitWait    time.Duration
	usageLimitWaitErr error
}

// EngineName names the choice's own engine, and claude for a choice naming none.
func (f *fakeShuttle) EngineName(choice shuttleengine.ModelChoice) string {
	if choice.Engine != "" {
		return choice.Engine
	}
	return "claude"
}

// wantEngines returns the engine the fixture's settings resolve to.
// It also returns the engine whose edit directive copy a prompt must lack.
func (f *callFixture) wantEngines() (engine, otherEngine string) {
	if f.settings.ModelChoice.Engine != "" {
		return f.settings.ModelChoice.Engine, "claude"
	}
	return "claude", "codex"
}

func (f *fakeShuttle) Start(spec shuttleengine.Spec, gate shuttleengine.GateSpec) (sheddriver.AgentRun, error) {
	if f.onStart != nil {
		f.onStart(spec)
	}
	if f.startErr != nil {
		return nil, f.startErr
	}
	f.starts = append(f.starts, spec)
	f.gates = append(f.gates, gate)
	return &fakeRun{fake: f, spec: spec}, nil
}

func (f *fakeShuttle) AttachIfLive(spec shuttleengine.Spec, gate shuttleengine.GateSpec) (shuttleengine.Result, bool, error) {
	f.attaches = append(f.attaches, spec)
	f.gates = append(f.gates, gate)
	if f.onAttach != nil {
		f.onAttach(spec)
	}
	return f.attachResult, f.attachFound, f.attachErr
}

func (f *fakeShuttle) StopStrand(guid string) error {
	f.stoppedGUIDs = append(f.stoppedGUIDs, guid)
	return nil
}

func (f *fakeShuttle) UsageLimitWaitWithin(_ string, _, _ time.Time) (time.Duration, error) {
	return f.usageLimitWait, f.usageLimitWaitErr
}

type fakeRun struct {
	fake *fakeShuttle
	spec shuttleengine.Spec
}

func (r *fakeRun) Wait() (shuttleengine.Result, error) {
	if r.fake.onWait != nil {
		r.fake.onWait(r.spec)
	}
	result := r.fake.waitResult
	if result.Outcome == "" {
		result.Outcome = shuttleengine.OutcomeDone
	}
	return result, r.fake.waitErr
}

func (r *fakeRun) Stop() error {
	r.fake.runStops++
	return nil
}

func (r *fakeRun) StrandGUID() string { return r.fake.runGUID }

// callFixture is one temp run directory with the call's seams over it.
type callFixture struct {
	t    *testing.T
	root string
	now  time.Time

	status          shedengine.Status
	statusMissing   bool
	statusErr       error
	stopEnvelope    string
	escalationBrief string
	escalationOpen  bool
	escalationCause shedadapters.EscalationCause
	escalationErr   error
	// escalationFacts is what the facts reader finds at the escalation; nil finds none.
	escalationFacts    *shedadapters.EscalationFacts
	escalationFactsErr error
	// autonomy is the run's autonomy level; empty reads as the reader's unset level.
	autonomy dobbyengine.AutonomyLevel
	// scopeClosed is what the scope reader answers.
	scopeClosed bool
	// slug replaces the task slug the prompt inputs carry when non-empty.
	slug            string
	circlingPending bool
	// withdrawErr is what withdrawing the circling decision fails with.
	withdrawErr      error
	settings         sheddriver.ArbiterSettings
	fake             *fakeShuttle
	envelopePath     string
	removeEnvelope   bool
	reportPath       string
	caseBriefPath    string
	interruptPolicy  map[string]string
	producerRowNames []string
	gotoGuard        shedengine.GotoGuard
	amendmentTarget  func() string
	wayForward       string
	// worktree, when set, is the worktree seam the call reads; nil leaves Deps.Worktree unset.
	worktree *fakeWorktree
	// stencilsDir, when set, is where the call reads its stencils; empty reads a seeded copy.
	stencilsDir string
	// brokered, when set, is the deps' host settlement.
	brokered func(Input) (loomengine.ArbiterEnvelope, error)
}

// fakeWorktree is a scripted worktree seam over one current snapshot and changed-path list.
// A test swaps them while the arbiter runs.
// Each read has its own error, so a test fails the spawn read or one read after the arbiter.
type fakeWorktree struct {
	current     sheddriver.WorktreeSnapshot
	changes     map[string]string
	snapshotErr error
	changesErr  error
	ancestorErr error
	logErr      error
	descends    bool
	commits     []string
	// snapshots counts the Snapshot reads.
	snapshots int
	// ancestorArgs and logArgs are the (sha, ref) and (from, to) pairs the last IsAncestor and CommitLog reads received.
	ancestorArgs, logArgs [2]string
}

func (w *fakeWorktree) seam() *WorktreeSeam {
	return &WorktreeSeam{
		Snapshot: func() (sheddriver.WorktreeSnapshot, error) {
			w.snapshots++
			return w.current, w.snapshotErr
		},
		Changes: func() (map[string]string, error) { return w.changes, w.changesErr },
		IsAncestor: func(sha, ref string) (bool, error) {
			w.ancestorArgs = [2]string{sha, ref}
			return w.descends, w.ancestorErr
		},
		CommitLog: func(from, to string) ([]string, error) {
			w.logArgs = [2]string{from, to}
			return w.commits, w.logErr
		},
	}
}

const testRun = "operator-surface"

func newCallFixture(t *testing.T, producer string, state shedengine.State) *callFixture {
	t.Helper()
	root := t.TempDir()
	f := &callFixture{
		t:    t,
		root: root,
		now:  time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC),
		status: shedengine.Status{
			CurrentProducer: producer,
			State:           state,
			History:         []shedengine.HistoryEntry{{Producer: "Plan-Write", Outcome: shedengine.Done}, {Producer: "Plan-Bouncer", Outcome: shedengine.Done}},
		},
		stopEnvelope:     `{"ok":false,"kind":"","transient":""}`,
		escalationCause:  shedadapters.EscalationCircling,
		settings:         sheddriver.ArbiterSettings{ModelChoice: shuttleengine.ModelChoice{Model: "claude-resolved", Effort: "high", Version: "v1"}, Timeout: 30 * time.Minute, MaxSpawns: 3},
		fake:             &fakeShuttle{runGUID: "guid-1"},
		interruptPolicy:  map[string]string{},
		producerRowNames: []string{"Plan-Write", "Plan-Bouncer", loomshed.NameParentAlign, loomshed.NameFinalize},
	}
	f.envelopePath = filepath.Join(root, "stop-envelope.json")
	f.reportPath = filepath.Join(root, "report.md")
	return f
}

// haltAtVerifyRow halts the run at row, with a Stuck history entry for it at 11:30.
// The history starts with a Done entry at 11:00, and the status error is reason.
func (f *callFixture) haltAtVerifyRow(row, reason string) {
	f.status.Error = reason
	f.status.History = []shedengine.HistoryEntry{
		{Producer: "Plan-Bouncer", Outcome: shedengine.Done, At: "2026-10-12T11:00:00Z"},
		{Producer: row, Outcome: shedengine.Stuck, At: "2026-10-12T11:30:00Z"},
	}
}

func (f *callFixture) arbiterDir() string { return filepath.Join(f.root, "arbiter") }
func (f *callFixture) markerPath() string { return filepath.Join(f.root, "scratch", "arbiter.json") }
func (f *callFixture) attemptDir(n int) string {
	return filepath.Join(f.arbiterDir(), "attempt-"+string(rune('0'+n)))
}

func (f *callFixture) deps() Deps {
	producers := make([]shedengine.ProducerDef, len(f.producerRowNames))
	for i, name := range f.producerRowNames {
		producers[i] = shedengine.ProducerDef{Name: name}
	}
	amendmentTarget := f.amendmentTarget
	if amendmentTarget == nil {
		amendmentTarget = func() string { return AbsentPath }
	}
	var worktree *WorktreeSeam
	if f.worktree != nil {
		worktree = f.worktree.seam()
	}
	prompt := PromptInput{
		Slug:               "operator-surface-task",
		Worktree:           f.root,
		DecisionRecordPath: filepath.Join(f.root, "decision-record.md"),
		SupportLogPath:     filepath.Join(f.root, "support-log.md"),
	}
	if f.slug != "" {
		prompt.Slug = f.slug
	}
	stencilsDir := f.stencilsDir
	if stencilsDir == "" {
		stencilsDir = seededStencils(f.t)
	}
	return Deps{
		Brokered: f.brokered,
		Worktree: worktree,
		ReadStatus: func() (shedengine.Status, bool, error) {
			if f.statusErr != nil {
				return shedengine.Status{}, false, f.statusErr
			}
			return f.status, !f.statusMissing, nil
		},
		Settings:   f.settings,
		ArbiterDir: f.arbiterDir(),
		AttemptDir: f.attemptDir,
		MarkerPath: f.markerPath(),
		Producers:  producers,
		GotoGuard:  f.gotoGuard,
		Stop: arbiterstop.Readers{
			PendingEscalation: func(string) (shedadapters.EscalationCause, string, bool, error) {
				if f.escalationErr != nil {
					return "", "", false, f.escalationErr
				}
				return f.escalationCause, f.escalationBrief, f.escalationOpen, nil
			},
			InterruptPolicy: func(producer string) string { return f.interruptPolicy[producer] },
			Autonomy:        func() dobbyengine.AutonomyLevel { return f.autonomy },
			EscalationFacts: func(string) (shedadapters.EscalationFacts, bool, error) {
				if f.escalationFactsErr != nil || f.escalationFacts == nil {
					return shedadapters.EscalationFacts{}, false, f.escalationFactsErr
				}
				return *f.escalationFacts, true, nil
			},
		},
		PendingCirclingDecision: func(string) (bool, error) { return f.circlingPending, nil },
		WithdrawCirclingDecision: func(string) error {
			if f.withdrawErr != nil {
				return f.withdrawErr
			}
			f.circlingPending = false
			return nil
		},
		ScopeClosed:        func(string) (bool, error) { return f.scopeClosed, nil },
		Prompt:             prompt,
		StencilsDir:        stencilsDir,
		AmendmentTarget:    amendmentTarget,
		Shuttle:            f.fake,
		Now:                func() time.Time { return f.now },
		RelaunchRunID:      testRun,
		HandBackWayForward: f.wayForward,
	}
}

// escalateOverBudget makes the fixture's stop a pending review escalation of cause budget at autonomy level.
// The stop's decision is recorded, and the facts reader answers facts.
func (f *callFixture) escalateOverBudget(level dobbyengine.AutonomyLevel, facts shedadapters.EscalationFacts) {
	facts.Cause = shedadapters.EscalationBudget
	f.escalationOpen = true
	f.escalationCause = shedadapters.EscalationBudget
	f.circlingPending = true
	f.autonomy = level
	f.escalationFacts = &facts
}

// deferredBlockingRound returns the facts of a round that holds two open BLOCKING findings its fixer defers.
// The round has a green live gate, every input read and decision recorded for it.
func deferredBlockingRound(decision shedadapters.CirclingDecision) shedadapters.EscalationFacts {
	return shedadapters.EscalationFacts{
		Round:        2,
		Decision:     decision,
		OpenBlocking: []string{"k1", "k2"},
		Deferred: []shedadapters.DeferredFinding{
			{ID: "F1", Summary: "the gate skips a row", Reason: "needs a design change"},
			{ID: "F2", Summary: "a stale doc", Reason: "out of scope"},
		},
	}
}

// run writes the stop envelope and settles the stop, returning the verdict envelope and the call's error.
func (f *callFixture) run() (loomengine.ArbiterEnvelope, error) {
	f.t.Helper()
	if !f.removeEnvelope {
		if err := os.WriteFile(f.envelopePath, []byte(f.stopEnvelope), 0o644); err != nil {
			f.t.Fatal(err)
		}
	}
	call, err := NewCall(f.deps(), Input{RunID: testRun, EnvelopePath: f.envelopePath, ReportPath: f.reportPath, CaseBriefPath: f.caseBriefPath})
	if err != nil {
		return loomengine.ArbiterEnvelope{}, err
	}
	return call.Settle()
}

// priorAttempt writes an attempt for the fixture's current stop, with its deadline offset from now.
// The attempt was spawned one arbiter timeout before its deadline, as a real spawn records it.
func (f *callFixture) priorAttempt(number int, deadlineIn time.Duration) loomengine.ArbiterAttempt {
	f.t.Helper()
	attempt := loomengine.ArbiterAttempt{
		Number:     number,
		StopKey:    sheddriver.StopKeyOf(f.status),
		SpawnedAt:  f.now.Add(deadlineIn - f.settings.Timeout),
		Deadline:   f.now.Add(deadlineIn),
		StrandGUID: "old-guid",
	}
	if err := loomengine.WriteArbiterAttempt(f.attemptDir(number), attempt); err != nil {
		f.t.Fatal(err)
	}
	attempt.Dir = f.attemptDir(number)
	return attempt
}

func writeVerdictFile(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loomengine.ArbiterVerdictPath(dir), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	resumeVerdict = "verdict: resume\nreason: the repair is safe\nverbs:\n  - lym loom circling accept operator-surface-task\n"
	handOnVerdict = "verdict: hand-on\nreason: the design is wrong\nquestion: should the parent widen the task?\n"
)

// TestCall_SpawnPath covers the call for a stop no attempt has arbitrated yet, including the eligibility list.
// An eligible stop spawns exactly one run whose spec, attempt record, prompt and marker carry the expected values;
// the marker already holds the stop while the agent starts.
// A refused stop spawns nothing and writes no attempt directory.
func TestCall_SpawnPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name        string
		producer    string
		state       shedengine.State
		envelope    string
		setup       func(f *callFixture)
		wantBrief   bool
		wantRefusal string
		// wantSuffix is the clause the refusal must end with when non-empty.
		wantSuffix  string
		wantNoSpawn bool
		// wantPromptHas lists the fragments the spawned prompt must carry.
		wantPromptHas []string
		// keepsArbiterDir is set for the row that seeds the attempt records it is refused over.
		keepsArbiterDir bool
	}{
		{name: "producer error", producer: "Plan-Write", state: shedengine.StateFailed, envelope: `{"kind":"producer"}`},
		{name: "bootstrap error", producer: "Plan-Write", state: shedengine.StateFailed, envelope: `{"kind":"bootstrap"}`},
		{
			name: "interrupted under reinvoke", producer: "Plan-Write", state: shedengine.StateFailed, envelope: `{"kind":"interrupted"}`,
			setup: func(f *callFixture) { f.interruptPolicy["Plan-Write"] = shedverbs.InterruptPolicyReinvoke },
		},
		{name: "transient failure that failed twice", producer: "Plan-Write", state: shedengine.StateFailed, envelope: `{"kind":"busy","transient":"network"}`},
		{name: "blocked stop", producer: "Plan-Write", state: shedengine.StateBlocked},
		{
			name: "a codex model choice spawns for the codex engine", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup: func(f *callFixture) { f.settings.ModelChoice.Engine = "codex" },
		},
		{
			name: "the amendment target is read at the spawn and named in the prompt", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup: func(f *callFixture) {
				f.worktree = &fakeWorktree{current: sheddriver.WorktreeSnapshot{Head: "aaa", Branch: "task"}}
				// The spawn reads the worktree before it renders the prompt, and building the call reads none.
				f.amendmentTarget = func() string {
					if f.worktree.snapshots == 0 {
						return AbsentPath
					}
					return "Plan-Burler-Review"
				}
			},
			wantPromptHas: []string{"Plan-Burler-Review"},
		},
		{
			name: "blocked stop carrying a tackler case brief", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup: func(f *callFixture) {
				f.caseBriefPath = filepath.Join(f.root, "tackler", "attempt-1", "case-brief.md")
			},
		},
		{
			name: "Parent-Align halt", producer: loomshed.NameParentAlign, state: shedengine.StateBlocked,
			setup: func(f *callFixture) { f.haltAtVerifyRow(loomshed.NameParentAlign, "") },
		},
		{
			name: "landing halt at Finalize refused", producer: loomshed.NameFinalize, state: shedengine.StateBlocked,
			setup: func(f *callFixture) {
				f.haltAtVerifyRow(loomshed.NameFinalize, landingshed.LandingStopPrefix+"the fixer escalated; way forward: resolve it, then `lym loom resume`")
			},
			wantRefusal: "a landing halt", wantNoSpawn: true,
		},
		{
			name: "awaiting at a Bouncer row with a pending escalation", producer: "Plan-Bouncer", state: shedengine.StateAwaiting, wantBrief: true,
			setup: func(f *callFixture) {
				f.escalationOpen = true
				f.escalationBrief = filepath.Join(f.root, "round-2-escalation.md")
			},
			// An unset level reads off, and a stop that is no budget escalation has no budget facts.
			wantPromptHas: []string{"autonomy level is `off`", "## Budget facts\n\nnone\n"},
		},
		{
			name: "awaiting at a hard-cap escalation", producer: "Plan-Bouncer", state: shedengine.StateAwaiting, wantBrief: true,
			setup: func(f *callFixture) {
				f.escalationOpen = true
				f.escalationCause = shedadapters.EscalationHardCap
				f.escalationBrief = filepath.Join(f.root, "round-2-escalation.md")
			},
		},
		{
			name: "awaiting at a budget escalation under level halts names the level and both options open", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			setup: func(f *callFixture) {
				f.escalateOverBudget(dobbyengine.AutonomyHalts, deferredBlockingRound(""))
			},
			wantPromptHas: []string{"autonomy level is `halts`", "- Accept: open.", "- Continue: open.", "- Open BLOCKING ledger entries: k1, k2."},
		},
		{
			name: "awaiting at a budget escalation under level off names the level and the accept closed", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			setup: func(f *callFixture) {
				f.escalateOverBudget(dobbyengine.AutonomyOff, deferredBlockingRound(""))
			},
			wantPromptHas: []string{"autonomy level is `off`", "- Accept: closed.", "- Continue: open."},
		},
		{
			name: "awaiting at a budget escalation whose facts do not read names an unread input", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			setup: func(f *callFixture) {
				f.escalateOverBudget(dobbyengine.AutonomyHalts, deferredBlockingRound(""))
				f.escalationFactsErr = errors.New("ledger torn")
			},
			wantPromptHas: []string{"the escalation's facts could not be read: ledger torn", "- Accept: closed.", "- Continue: closed."},
		},
		{
			name: "awaiting at a budget escalation whose extra round was granted and continue recorded says so", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			setup: func(f *callFixture) {
				f.escalateOverBudget(dobbyengine.AutonomyFull, shedadapters.EscalationFacts{Round: 4, Decision: shedadapters.CirclingContinue, AtHardCap: true, AwaitsOperator: true, OpenBlocking: []string{"k1"}, GrantRound: 4})
			},
			wantPromptHas: []string{"granted at round 4, this round, and its continue is recorded"},
		},
		{
			name: "awaiting with an unreadable escalation record refused", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			setup: func(f *callFixture) {
				f.escalationErr = fmt.Errorf("record: %w", shedadapters.ErrEscalationMalformed)
			},
			wantRefusal: "unreadable", wantNoSpawn: true,
		},
		{name: "busy refused", producer: "Plan-Write", state: shedengine.StateFailed, envelope: `{"kind":"busy"}`, wantRefusal: "an error of kind \"busy\"", wantNoSpawn: true},
		{name: "ownership refused", producer: "Plan-Write", state: shedengine.StateFailed, envelope: `{"kind":"ownership"}`, wantRefusal: "an error of kind \"ownership\"", wantNoSpawn: true},
		{name: "unseeded refused", producer: "Plan-Write", state: shedengine.StateFailed, envelope: `{"kind":"unseeded"}`, wantRefusal: "an error of kind \"unseeded\"", wantNoSpawn: true},
		{name: "error envelope with no kind refused", producer: "Plan-Write", state: shedengine.StateFailed, wantRefusal: "carries no kind", wantNoSpawn: true},
		{
			name: "interrupted under handback refused", producer: "Plan-Write", state: shedengine.StateFailed, envelope: `{"kind":"interrupted"}`,
			setup:       func(f *callFixture) { f.interruptPolicy["Plan-Write"] = shedverbs.InterruptPolicyHandback },
			wantRefusal: "whose policy hands back", wantNoSpawn: true,
		},
		{name: "awaiting with a parent notice but no escalation refused", producer: loomshed.NameFinalize, state: shedengine.StateAwaiting, wantRefusal: "no pending review escalation", wantNoSpawn: true},
		{name: "paused refused", producer: "Plan-Write", state: shedengine.StatePaused, wantRefusal: "a paused run is not a halted stop", wantNoSpawn: true},
		{name: "done refused", producer: "Plan-Write", state: shedengine.StateDone, wantRefusal: "a done run is not a halted stop", wantNoSpawn: true},
		{name: "running refused", producer: "Plan-Write", state: shedengine.StateRunning, wantRefusal: "a running run is not a halted stop", wantNoSpawn: true},
		{name: "invalid state refused", producer: "Plan-Write", state: "bogus", wantRefusal: "not a halted stop", wantNoSpawn: true},
		{
			name: "missing status file refused", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup:       func(f *callFixture) { f.statusMissing = true },
			wantRefusal: "status or envelope unreadable", wantNoSpawn: true,
		},
		{
			name: "status that does not parse refused", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup:       func(f *callFixture) { f.statusErr = errors.New("invalid character") },
			wantRefusal: "status or envelope unreadable", wantNoSpawn: true,
		},
		{
			name: "unreadable envelope path refused", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup:       func(f *callFixture) { f.removeEnvelope = true },
			wantRefusal: "status or envelope unreadable", wantNoSpawn: true,
		},
		{
			name: "budget of 0 refused", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup:       func(f *callFixture) { f.settings.MaxSpawns = 0 },
			wantRefusal: "arbiter: off", wantNoSpawn: true,
		},
		{
			name: "a refusal ends with the deps' way forward", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup: func(f *callFixture) {
				f.settings.MaxSpawns = 0
				f.wayForward = "way forward: read the stop with `lym batten status`"
			},
			wantRefusal: "arbiter: off", wantSuffix: "way forward: read the stop with `lym batten status`", wantNoSpawn: true,
		},
		{
			name: "spent budget refused, counted from the attempt records on disk", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup: func(f *callFixture) {
				f.settings.MaxSpawns = 1
				other := loomengine.ArbiterAttempt{Number: 1, StopKey: sheddriver.StopKey{CurrentProducer: "Plan-Bouncer", HistoryLength: 1, State: "awaiting"}}
				if err := loomengine.WriteArbiterAttempt(f.attemptDir(1), other); err != nil {
					t.Fatal(err)
				}
			},
			wantRefusal: "spawn budget spent", wantNoSpawn: true, keepsArbiterDir: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newCallFixture(t, tt.producer, tt.state)
			if tt.envelope != "" {
				f.stopEnvelope = tt.envelope
			}
			if tt.setup != nil {
				tt.setup(f)
			}
			var captured struct {
				markerAtStart      loomengine.ArbiterMarker
				markerAtStartFound bool
				marker             loomengine.ArbiterMarker
				attempt            loomengine.ArbiterAttempt
				prompt             string
			}
			f.fake.onStart = func(shuttleengine.Spec) {
				captured.markerAtStart, captured.markerAtStartFound, _ = loomengine.ReadArbiterMarker(f.markerPath())
			}
			f.fake.onWait = func(spec shuttleengine.Spec) {
				captured.marker, _, _ = loomengine.ReadArbiterMarker(f.markerPath())
				captured.attempt, _ = loomengine.ReadArbiterAttempt(f.attemptDir(1))
				data, _ := os.ReadFile(loomengine.ArbiterPromptPath(f.attemptDir(1)))
				captured.prompt = string(data)
				writeVerdictFile(t, f.attemptDir(1), handOnVerdict)
			}

			_, err := f.run()

			if tt.wantNoSpawn {
				if err == nil {
					t.Fatalf("Settle() error = nil; want a refusal containing %q", tt.wantRefusal)
				}
				message := err.Error()
				if !strings.Contains(message, tt.wantRefusal) || !strings.Contains(message, "way forward:") {
					t.Errorf("refusal = %q; want it to contain %q and a way forward", message, tt.wantRefusal)
				}
				if tt.wantSuffix != "" && !strings.HasSuffix(message, tt.wantSuffix) {
					t.Errorf("refusal = %q; want it to end with %q", message, tt.wantSuffix)
				}
				if len(f.fake.starts) != 0 {
					t.Errorf("starts = %d; want none", len(f.fake.starts))
				}
				if _, err := os.Stat(f.attemptDir(1)); !tt.keepsArbiterDir && !errors.Is(err, os.ErrNotExist) {
					t.Errorf("attempt directory exists after a refusal (stat error %v); want none", err)
				}
				if _, err := os.Stat(f.attemptDir(2)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("a second attempt directory exists after a refusal (stat error %v); want none", err)
				}
				return
			}

			if err != nil {
				t.Fatalf("Settle() error = %v; want nil", err)
			}
			if len(f.fake.starts) != 1 {
				t.Fatalf("starts = %d; want exactly one", len(f.fake.starts))
			}
			spec := f.fake.starts[0]
			verdictPath := loomengine.ArbiterVerdictPath(f.attemptDir(1))
			if spec.Role != loomengine.ArbiterRole || !reflect.DeepEqual(spec.OutputFiles, []string{verdictPath}) || spec.Model != "claude-resolved" || spec.Timeout != 30*time.Minute {
				t.Errorf("spec = role %q, outputs %v, model %q, timeout %v; want the arbiter role over %q, the resolved model and 30m", spec.Role, spec.OutputFiles, spec.Model, spec.Timeout, verdictPath)
			}
			wantEngine, otherEngine := f.wantEngines()
			if spec.PromptEngine != wantEngine {
				t.Errorf("spec.PromptEngine = %q; want %q, the engine the model choice resolves to", spec.PromptEngine, wantEngine)
			}
			stencilkit.RequireEditDirectiveOf(t, seededStencils(t), spec.Prompt, wantEngine, otherEngine)
			if captured.prompt != spec.Prompt || !strings.Contains(spec.Prompt, verdictPath) || !strings.Contains(spec.Prompt, f.envelopePath) {
				t.Errorf("prompt.md does not equal the spec prompt, or the prompt lacks the verdict and envelope paths")
			}
			for _, want := range tt.wantPromptHas {
				if !strings.Contains(spec.Prompt, want) {
					t.Errorf("prompt lacks %q", want)
				}
			}
			if tt.wantBrief && !strings.Contains(spec.Prompt, f.escalationBrief) {
				t.Errorf("prompt lacks the escalation brief %q", f.escalationBrief)
			}
			if !tt.wantBrief && !strings.Contains(spec.Prompt, "escalation brief `none`") {
				t.Errorf("prompt reads a brief at a stop with no escalation; want none")
			}
			if f.caseBriefPath != "" && !strings.Contains(spec.Prompt, f.caseBriefPath) {
				t.Errorf("prompt lacks the case brief %q", f.caseBriefPath)
			}
			if f.caseBriefPath == "" && !strings.Contains(spec.Prompt, "case brief `none`") {
				t.Errorf("prompt reads a case brief at a stop given none; want none")
			}
			wantAttempt := loomengine.ArbiterAttempt{
				Number: 1, StopKey: sheddriver.StopKeyOf(f.status), SpawnedAt: f.now, Deadline: f.now.Add(30 * time.Minute),
				StrandGUID: "guid-1", EnvelopePath: f.envelopePath, ReportPath: f.reportPath, CaseBriefPath: f.caseBriefPath, Dir: f.attemptDir(1),
			}
			if f.worktree != nil {
				wantAttempt.Snapshot = &f.worktree.current
			}
			if !reflect.DeepEqual(captured.attempt, wantAttempt) {
				t.Errorf("attempt.json = %+v; want %+v", captured.attempt, wantAttempt)
			}
			if want := (loomengine.ArbiterMarker{Attempt: 1, Deadline: f.now.Add(30 * time.Minute)}); !captured.markerAtStartFound || captured.markerAtStart != want {
				t.Errorf("marker while the agent starts = %+v (found %v); want %+v", captured.markerAtStart, captured.markerAtStartFound, want)
			}
			if want := (loomengine.ArbiterMarker{Attempt: 1, StrandGUID: "guid-1", Deadline: f.now.Add(30 * time.Minute)}); captured.marker != want {
				t.Errorf("marker = %+v; want %+v", captured.marker, want)
			}
			if _, found, _ := loomengine.ReadArbiterMarker(f.markerPath()); found {
				t.Error("marker still present after the call finished; want it removed")
			}
		})
	}

	t.Run("brokered call answers the host's envelope, spawns nothing and files no note", func(t *testing.T) {
		t.Parallel()
		f := newCallFixture(t, "Plan-Bouncer", shedengine.StateAwaiting)
		f.escalateOverBudget(dobbyengine.AutonomyHalts, deferredBlockingRound(shedadapters.CirclingAccept))
		f.scopeClosed = true
		want := loomengine.ArbiterEnvelope{Verdict: "hand-on", Reason: "the host settled it", Attempt: 2}
		var settled Input
		f.brokered = func(in Input) (loomengine.ArbiterEnvelope, error) {
			settled = in
			return want, nil
		}
		if err := os.WriteFile(f.envelopePath, []byte(f.stopEnvelope), 0o644); err != nil {
			t.Fatal(err)
		}
		call, err := NewCall(f.deps(), Input{RunID: testRun, EnvelopePath: f.envelopePath})
		if err != nil {
			t.Fatal(err)
		}

		got, err := call.Settle()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Settle() = %+v, %v; want %+v, nil", got, err, want)
		}
		if wantInput := (Input{RunID: testRun, EnvelopePath: f.envelopePath}); settled != wantInput {
			t.Errorf("the host settlement was told %+v; want %+v", settled, wantInput)
		}
		if len(f.fake.starts) != 0 || len(f.fake.attaches) != 0 {
			t.Errorf("starts = %d, attaches = %d; want none of either", len(f.fake.starts), len(f.fake.attaches))
		}
		if note, err := call.DeferredNote(); note != nil || err != nil {
			t.Errorf("DeferredNote() = %+v, %v; want no note and no error", note, err)
		}
		notes, err := call.SettleRulings([]loomengine.ArbiterRuling{{Finding: "F1", Call: "in scope"}})
		if len(notes) != 0 || err != nil {
			t.Errorf("SettleRulings() = %+v, %v; want no note and no error", notes, err)
		}
	})
}

// TestCall_StartFailureReleasesTheHold covers a call whose agent does not start:
// it fails naming the start, and no in-flight marker is left to hold the stop until the attempt's deadline.
func TestCall_StartFailureReleasesTheHold(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	f := newCallFixture(t, "Plan-Write", shedengine.StateBlocked)
	f.fake.startErr = errors.New("reed refused the strand")

	_, err := f.run()

	if err == nil || !strings.Contains(err.Error(), "start the arbiter agent: reed refused the strand") {
		t.Fatalf("Settle() error = %v; want the failed start named", err)
	}
	if _, found, readErr := loomengine.ReadArbiterMarker(f.markerPath()); found || readErr != nil {
		t.Errorf("marker after the failed start: found %v, read error %v; want none", found, readErr)
	}
}

// TestCall_RenderFailureSpendsNoSpawn covers a call whose prompt does not render:
// it records no attempt, so the next call at the same stop spawns a fresh arbiter within a budget of one.
func TestCall_RenderFailureSpendsNoSpawn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	f := newCallFixture(t, "Plan-Write", shedengine.StateBlocked)
	f.settings.MaxSpawns = 1
	f.stencilsDir = t.TempDir()

	if _, err := f.run(); err == nil {
		t.Fatal("Settle() over an empty stencils directory error = nil; want the render's error")
	}

	if _, err := os.Stat(f.attemptDir(1)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("attempt directory after the render failure: stat error %v; want none", err)
	}
	if len(f.fake.starts) != 0 {
		t.Errorf("starts after the render failure = %d; want none", len(f.fake.starts))
	}
	f.stencilsDir = ""
	f.fake.onWait = func(shuttleengine.Spec) { writeVerdictFile(t, f.attemptDir(1), handOnVerdict) }
	envelope, err := f.run()
	if err != nil {
		t.Fatalf("second Settle() error = %v; want nil", err)
	}
	if len(f.fake.starts) != 1 || envelope.Attempt != 1 {
		t.Errorf("second call starts, attempt = %d, %d; want one fresh spawn as attempt 1", len(f.fake.starts), envelope.Attempt)
	}
}

// TestCall_Rerun covers the call for a stop an attempt already arbitrated:
// it spawns nothing and returns or awaits that attempt's verdict.
func TestCall_Rerun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name            string
		setup           func(f *callFixture, attempt loomengine.ArbiterAttempt)
		deadlineIn      time.Duration
		wantStarts      int
		wantAttaches    int
		wantStopped     []string
		wantVerdict     string
		wantCause       string
		wantRefusal     string
		wantAttachAfter time.Duration
		// usageLimitWait is how long the attempt's run waited at a usage limit.
		usageLimitWait time.Duration
		// wantExtendedDeadline, when non-zero, is the deadline from now that the attempt record carries at the attach.
		wantExtendedDeadline time.Duration
		// wantExtendedMarker expects the in-flight marker to carry that deadline at the attach.
		wantExtendedMarker bool
	}{
		{
			name: "a live attempt is attached without starting", deadlineIn: 20 * time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				marker := loomengine.ArbiterMarker{Attempt: 1, StrandGUID: "old-guid", Deadline: attempt.Deadline}
				if err := loomengine.WriteArbiterMarker(f.markerPath(), marker); err != nil {
					t.Fatal(err)
				}
				f.fake.attachFound = true
				f.fake.onAttach = func(shuttleengine.Spec) { writeVerdictFile(t, attempt.Dir, handOnVerdict) }
			},
			wantAttaches: 1, wantAttachAfter: 20 * time.Minute, wantVerdict: loomengine.ArbiterVerdictHandOn,
		},
		{
			name: "a marker past its deadline stops the strand without attaching", deadlineIn: -time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				marker := loomengine.ArbiterMarker{Attempt: 1, StrandGUID: "old-guid", Deadline: attempt.Deadline}
				if err := loomengine.WriteArbiterMarker(f.markerPath(), marker); err != nil {
					t.Fatal(err)
				}
			},
			wantStopped: []string{"old-guid"}, wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseTimeout,
		},
		{
			name: "a marker past its deadline whose run waited at a usage limit attaches for the extended remainder", deadlineIn: -time.Minute,
			usageLimitWait: 5 * time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				marker := loomengine.ArbiterMarker{Attempt: 1, StrandGUID: "old-guid", Deadline: attempt.Deadline}
				if err := loomengine.WriteArbiterMarker(f.markerPath(), marker); err != nil {
					t.Fatal(err)
				}
				f.fake.attachFound = true
				f.fake.onAttach = func(shuttleengine.Spec) { writeVerdictFile(t, attempt.Dir, handOnVerdict) }
			},
			wantAttaches: 1, wantAttachAfter: 4 * time.Minute, wantExtendedDeadline: 4 * time.Minute, wantExtendedMarker: true,
			wantVerdict: loomengine.ArbiterVerdictHandOn,
		},
		{
			name: "an attempt with no marker past its deadline whose run waited at a usage limit attaches for the extended remainder", deadlineIn: -time.Minute,
			usageLimitWait: 5 * time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				f.fake.attachFound = true
				f.fake.onAttach = func(shuttleengine.Spec) { writeVerdictFile(t, attempt.Dir, handOnVerdict) }
			},
			wantAttaches: 1, wantAttachAfter: 4 * time.Minute, wantExtendedDeadline: 4 * time.Minute,
			wantVerdict: loomengine.ArbiterVerdictHandOn,
		},
		{
			name: "a strandless marker past its deadline whose run waited at a usage limit is extended with the attempt", deadlineIn: -time.Minute,
			usageLimitWait: 5 * time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				marker := loomengine.ArbiterMarker{Attempt: 1, Deadline: attempt.Deadline}
				if err := loomengine.WriteArbiterMarker(f.markerPath(), marker); err != nil {
					t.Fatal(err)
				}
				f.fake.attachFound = true
				f.fake.onAttach = func(shuttleengine.Spec) { writeVerdictFile(t, attempt.Dir, handOnVerdict) }
			},
			wantAttaches: 1, wantAttachAfter: 4 * time.Minute, wantExtendedDeadline: 4 * time.Minute, wantExtendedMarker: true,
			wantVerdict: loomengine.ArbiterVerdictHandOn,
		},
		{
			name: "an attach error stops the strand and reads died", deadlineIn: 20 * time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				marker := loomengine.ArbiterMarker{Attempt: 1, StrandGUID: "old-guid", Deadline: attempt.Deadline}
				if err := loomengine.WriteArbiterMarker(f.markerPath(), marker); err != nil {
					t.Fatal(err)
				}
				f.fake.attachErr = errors.New("reed unreachable")
			},
			wantAttaches: 1, wantAttachAfter: 20 * time.Minute, wantStopped: []string{"old-guid"}, wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseDied,
		},
		{
			name: "a marked attempt with no live strand reads died", deadlineIn: 20 * time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				marker := loomengine.ArbiterMarker{Attempt: 1, StrandGUID: "old-guid", Deadline: attempt.Deadline}
				if err := loomengine.WriteArbiterMarker(f.markerPath(), marker); err != nil {
					t.Fatal(err)
				}
			},
			wantAttaches: 1, wantAttachAfter: 20 * time.Minute, wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseDied,
		},
		{
			name: "an attempt with no marker whose strand is live attaches and waits", deadlineIn: 5 * time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				f.fake.attachFound = true
				f.fake.onAttach = func(shuttleengine.Spec) { writeVerdictFile(t, attempt.Dir, handOnVerdict) }
			},
			wantAttaches: 1, wantAttachAfter: 5 * time.Minute, wantVerdict: loomengine.ArbiterVerdictHandOn,
		},
		{
			name: "a live attempt is attached under the codex engine", deadlineIn: 5 * time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				f.settings.ModelChoice.Engine = "codex"
				f.fake.attachFound = true
				f.fake.onAttach = func(shuttleengine.Spec) { writeVerdictFile(t, attempt.Dir, handOnVerdict) }
			},
			wantAttaches: 1, wantAttachAfter: 5 * time.Minute, wantVerdict: loomengine.ArbiterVerdictHandOn,
		},
		{
			name: "an attempt with no marker, no live strand and no verdict reads missing", deadlineIn: 5 * time.Minute,
			setup:        func(f *callFixture, attempt loomengine.ArbiterAttempt) {},
			wantAttaches: 1, wantAttachAfter: 5 * time.Minute, wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseMissing,
		},
		{
			name: "an attempt past its deadline with no marker reads missing without attaching", deadlineIn: -time.Minute,
			setup:       func(f *callFixture, attempt loomengine.ArbiterAttempt) {},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseMissing,
		},
		{
			name: "a finished unapplied verdict returns without starting", deadlineIn: -time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				writeVerdictFile(t, attempt.Dir, handOnVerdict)
			},
			wantVerdict: loomengine.ArbiterVerdictHandOn,
		},
		{
			name: "an overridden attempt hands on as overridden over its arbiter's resume", deadlineIn: -time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				writeVerdictFile(t, attempt.Dir, resumeVerdict)
				if err := loomengine.MarkArbiterOverridden(attempt.Dir); err != nil {
					t.Fatal(err)
				}
			},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseOverridden,
		},
		{
			name: "an overridden attempt whose strand is live stops it without attaching", deadlineIn: 20 * time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				marker := loomengine.ArbiterMarker{Attempt: 1, StrandGUID: "old-guid", Deadline: attempt.Deadline}
				if err := loomengine.WriteArbiterMarker(f.markerPath(), marker); err != nil {
					t.Fatal(err)
				}
				if err := loomengine.MarkArbiterOverridden(attempt.Dir); err != nil {
					t.Fatal(err)
				}
				f.fake.attachFound = true
			},
			wantStopped: []string{"old-guid"}, wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseOverridden,
		},
		{
			name: "an applied resume is refused", deadlineIn: -time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				writeVerdictFile(t, attempt.Dir, resumeVerdict)
				if err := loomengine.MarkArbiterApplied(attempt.Dir); err != nil {
					t.Fatal(err)
				}
			},
			wantRefusal: "an applied resume left the stop key unchanged",
		},
		{
			name: "an attempt for another stop key does not match", deadlineIn: 20 * time.Minute,
			setup: func(f *callFixture, attempt loomengine.ArbiterAttempt) {
				attempt.StopKey.HistoryLength++
				if err := loomengine.WriteArbiterAttempt(attempt.Dir, attempt); err != nil {
					t.Fatal(err)
				}
				f.fake.onWait = func(shuttleengine.Spec) { writeVerdictFile(t, f.attemptDir(2), handOnVerdict) }
			},
			wantStarts: 1, wantVerdict: loomengine.ArbiterVerdictHandOn,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newCallFixture(t, "Plan-Write", shedengine.StateBlocked)
			attempt := f.priorAttempt(1, tt.deadlineIn)
			f.fake.usageLimitWait = tt.usageLimitWait
			tt.setup(f, attempt)
			var attachedAttempt loomengine.ArbiterAttempt
			var attachedMarker loomengine.ArbiterMarker
			var markerFoundAtAttach bool
			scriptedOnAttach := f.fake.onAttach
			f.fake.onAttach = func(spec shuttleengine.Spec) {
				attachedAttempt, _ = loomengine.ReadArbiterAttempt(attempt.Dir)
				attachedMarker, markerFoundAtAttach, _ = loomengine.ReadArbiterMarker(f.markerPath())
				if scriptedOnAttach != nil {
					scriptedOnAttach(spec)
				}
			}

			envelope, err := f.run()

			if tt.wantRefusal != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantRefusal) || !strings.Contains(err.Error(), "way forward:") {
					t.Fatalf("Settle() error = %v; want a refusal containing %q and a way forward", err, tt.wantRefusal)
				}
			} else {
				if err != nil {
					t.Fatalf("Settle() error = %v; want nil", err)
				}
				if envelope.Verdict != tt.wantVerdict || envelope.Cause != tt.wantCause {
					t.Errorf("verdict, cause = %q, %q; want %q, %q", envelope.Verdict, envelope.Cause, tt.wantVerdict, tt.wantCause)
				}
			}
			if len(f.fake.starts) != tt.wantStarts {
				t.Errorf("starts = %d; want %d", len(f.fake.starts), tt.wantStarts)
			}
			if len(f.fake.attaches) != tt.wantAttaches {
				t.Fatalf("attaches = %d; want %d", len(f.fake.attaches), tt.wantAttaches)
			}
			if tt.wantAttaches > 0 && f.fake.attaches[0].Timeout != tt.wantAttachAfter {
				t.Errorf("attach timeout = %v; want the time left to the deadline, %v", f.fake.attaches[0].Timeout, tt.wantAttachAfter)
			}
			if wantEngine, _ := f.wantEngines(); tt.wantAttaches > 0 && f.fake.attaches[0].PromptEngine != wantEngine {
				t.Errorf("attach PromptEngine = %q; want %q, the engine the model choice resolves to", f.fake.attaches[0].PromptEngine, wantEngine)
			}
			if tt.wantExtendedDeadline != 0 {
				if want := f.now.Add(tt.wantExtendedDeadline); !attachedAttempt.Deadline.Equal(want) {
					t.Errorf("attempt deadline at the attach = %v; want the extended %v", attachedAttempt.Deadline, want)
				}
			}
			if tt.wantExtendedMarker {
				want := f.now.Add(tt.wantExtendedDeadline)
				if !markerFoundAtAttach || !attachedMarker.Deadline.Equal(want) {
					t.Errorf("marker at the attach = %+v, found %v; want it to carry the extended deadline %v", attachedMarker, markerFoundAtAttach, want)
				}
			}
			if !reflect.DeepEqual(f.fake.stoppedGUIDs, tt.wantStopped) {
				t.Errorf("stopped strands = %v; want %v", f.fake.stoppedGUIDs, tt.wantStopped)
			}
		})
	}
}

// TestVerdictGate covers the gate the arbiter's started and attached runs carry:
// it fails a verdict file that does not read, such as a verbs item whose ": " makes it a map;
// it passes an absent file and one written in block scalars.
func TestVerdictGate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const title = `--title "D6 refined: card 9's scope"`
	unquotedVerbs := "verdict: resume\nreason: the accept is recorded\nverbs:\n  - lym loom decision add operator-surface-task " + title + "\n"
	blockVerbs := "verdict: resume\nreason: |-\n  the accept is recorded: card 9 stands\nverbs:\n  - |-\n    lym loom decision add operator-surface-task " + title + "\n"

	paths := []struct {
		name  string
		setup func(f *callFixture)
	}{
		{name: "Start", setup: func(f *callFixture) {}},
		{name: "Attach", setup: func(f *callFixture) {
			f.priorAttempt(1, 20*time.Minute)
			f.fake.attachFound = true
		}},
	}
	files := []struct {
		name         string
		verdict      string
		wantPassed   bool
		wantFindings []string
	}{
		{name: "absent verdict passes", wantPassed: true},
		{name: "unquoted verbs item with a colon fails", verdict: unquotedVerbs, wantFindings: []string{"cannot unmarshal !!map into string", "block scalar"}},
		{name: "block scalar verdict passes", verdict: blockVerbs, wantPassed: true},
	}
	for _, path := range paths {
		t.Run(path.name, func(t *testing.T) {
			t.Parallel()
			f := newCallFixture(t, "Plan-Write", shedengine.StateBlocked)
			path.setup(f)

			_, _ = f.run()

			if len(f.fake.gates) != 1 || len(f.fake.gates[0]) != 1 {
				t.Fatalf("gates = %v; want one run carrying one entry", f.fake.gates)
			}
			entry := f.fake.gates[0][0]
			if entry.Attempts == 0 || !entry.PassOnCap {
				t.Errorf("gate entry attempts, pass-on-cap = %d, %v; want a re-prompt budget that lets the run through once spent", entry.Attempts, entry.PassOnCap)
			}
			verdictPath := loomengine.ArbiterVerdictPath(f.attemptDir(1))
			for _, file := range files {
				if err := os.Remove(verdictPath); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				if file.verdict != "" {
					writeVerdictFile(t, f.attemptDir(1), file.verdict)
				}
				result, err := entry.Gate()
				if err != nil {
					t.Fatalf("%s: gate error = %v; want nil", file.name, err)
				}
				if result.Passed != file.wantPassed {
					t.Errorf("%s: gate passed = %v, findings %q; want %v", file.name, result.Passed, result.Findings, file.wantPassed)
				}
				for _, want := range append(file.wantFindings, verdictPath) {
					if !file.wantPassed && !strings.Contains(result.Findings, want) {
						t.Errorf("%s: findings = %q; want them to contain %q", file.name, result.Findings, want)
					}
				}
			}
		})
	}
}

// TestCall_Edits covers an arbiter that may edit.
// The call snapshots the worktree at spawn and reads the commits the arbiter made since.
// It hands on a resume over a worktree the run may not go on from.
// With no worktree seam the arbiter is told it edits nothing and its attempt records no snapshot.
func TestCall_Edits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const commit = "bbb1234 fix the gate"
	const gotoVerdict = "verdict: resume\nreason: fixed the gate\ngoto: Plan-Write\n"
	spawn := sheddriver.WorktreeSnapshot{Head: "aaa", Branch: "task"}
	moved := sheddriver.WorktreeSnapshot{Head: "bbb", Branch: "task"}

	tests := []struct {
		name string
		// noSeam leaves Deps.Worktree unset.
		noSeam bool
		// snapshotErr is what the seam's spawn read fails with.
		snapshotErr error
		// spawnChanges is the uncommitted paths and their content hashes at spawn; afterChanges is those the arbiter leaves.
		spawnChanges, afterChanges map[string]string
		// spawnChangesErr is what the seam's spawn read of the uncommitted paths fails with.
		spawnChangesErr error
		// after is the worktree the arbiter leaves; descends and commits answer the commit reads.
		after      sheddriver.WorktreeSnapshot
		descends   bool
		commits    []string
		verdict    string
		waitResult shuttleengine.Result
		// afterSnapshotErr, afterChangesErr, ancestorErr and logErr are what each read fails with after the arbiter.
		afterSnapshotErr, afterChangesErr, ancestorErr, logErr error
		// viaSeam also settles the stop through Seam's Judge, whose outcome must carry the envelope's commits.
		viaSeam bool

		wantRefusal  string
		wantVerdict  string
		wantCause    string
		wantCommits  []string
		wantReason   string
		wantQuestion []string
		wantPrompt   string
	}{
		{
			name: "a resume with no commit carries none", after: spawn, verdict: resumeVerdict,
			wantVerdict: loomengine.ArbiterVerdictResume, wantPrompt: "## Your one fix",
		},
		{
			name: "a resume after commits with a goto lists them", after: moved, descends: true, commits: []string{commit}, verdict: gotoVerdict,
			viaSeam:     true,
			wantVerdict: loomengine.ArbiterVerdictResume, wantCommits: []string{commit},
		},
		{
			name: "a resume after commits with no goto hands on naming them", after: moved, descends: true, commits: []string{commit}, verdict: resumeVerdict,
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition, wantCommits: []string{commit},
			wantReason: "needs a goto target", wantQuestion: []string{commit, "keep or revert"},
		},
		{
			name: "an agent's hand-on after commits keeps its question and names them", after: moved, descends: true, commits: []string{commit}, verdict: handOnVerdict,
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCommits: []string{commit},
			wantReason: "the design is wrong", wantQuestion: []string{"should the parent widen the task?", commit},
		},
		{
			name: "a resume over uncommitted changes hands on", after: sheddriver.WorktreeSnapshot{Head: "aaa", Branch: "task", Dirty: map[string]string{"/wt/a.go": "hash"}}, verdict: gotoVerdict,
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition, wantReason: "uncommitted changes",
		},
		{
			name: "a resume over a new untracked file hands on", after: spawn, afterChanges: map[string]string{"new.go": "h1"}, verdict: gotoVerdict,
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition, wantReason: "uncommitted changes",
		},
		{
			name: "a resume leaving an untracked file it found untouched goes on", after: spawn, verdict: resumeVerdict,
			spawnChanges: map[string]string{"b.go": "h2", "a.go": "h1"}, afterChanges: map[string]string{"a.go": "h1", "b.go": "h2"},
			wantVerdict: loomengine.ArbiterVerdictResume,
		},
		{
			name: "a resume over an untracked file it found and edited hands on", after: spawn, verdict: gotoVerdict,
			spawnChanges: map[string]string{"a.go": "h1"}, afterChanges: map[string]string{"a.go": "h2"},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition, wantReason: "uncommitted changes",
		},
		{
			name: "a resume over uncommitted changes after commits hands on and lists the commits", descends: true, commits: []string{commit},
			after:   sheddriver.WorktreeSnapshot{Head: "bbb", Branch: "task", Dirty: map[string]string{"/wt/a.go": "hash"}},
			verdict: gotoVerdict, wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition,
			wantCommits: []string{commit}, wantReason: "uncommitted changes", wantQuestion: []string{commit},
		},
		{
			name:  "an agent's hand-on over uncommitted changes gains the worktree note",
			after: sheddriver.WorktreeSnapshot{Head: "aaa", Branch: "task", Dirty: map[string]string{"/wt/a.go": "hash"}}, verdict: handOnVerdict,
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantReason: "the design is wrong",
			wantQuestion: []string{"should the parent widen the task?", "Check the worktree first", "uncommitted changes"},
		},
		{
			name: "a resume after a worktree that cannot be read hands on", after: spawn, afterSnapshotErr: errors.New("HEAD is detached"), verdict: gotoVerdict,
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition, wantReason: "could not be read after the arbiter",
		},
		{
			name: "a resume after uncommitted paths that cannot be read hands on", after: spawn, afterChangesErr: errors.New("index locked"), verdict: gotoVerdict,
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition, wantReason: "uncommitted paths could not be read",
		},
		{
			name: "a resume after a failed ancestry read hands on naming the move", after: moved, ancestorErr: errors.New("bad object"), verdict: gotoVerdict,
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition,
			wantReason: "HEAD moved from aaa to bbb and the arbiter's commits could not be read",
		},
		{
			name: "a resume after a failed commit log read hands on naming the move", after: moved, descends: true, logErr: errors.New("bad object"), verdict: gotoVerdict,
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition,
			wantReason: "HEAD moved from aaa to bbb and the arbiter's commits could not be read", wantQuestion: []string{"HEAD moved from aaa to bbb"},
		},
		{
			name: "a resume after a branch switch hands on", after: sheddriver.WorktreeSnapshot{Head: "aaa", Branch: "other"}, verdict: gotoVerdict,
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition, wantReason: "left branch",
		},
		{
			name: "a resume over rewritten history hands on", after: moved, descends: false, verdict: gotoVerdict,
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition, wantReason: "rewrote the branch's history",
		},
		{
			name: "a timeout after commits hands on naming them", after: moved, descends: true, commits: []string{commit},
			waitResult:  shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseTimeout, wantCommits: []string{commit}, wantQuestion: []string{commit},
		},
		{
			name: "a worktree that cannot be read at spawn refuses and spawns nothing", snapshotErr: errors.New("index locked"),
			wantRefusal: "the worktree could not be read before the spawn",
		},
		{
			name: "uncommitted paths that cannot be read at spawn refuse and spawn nothing", spawnChangesErr: errors.New("index locked"),
			wantRefusal: "the worktree's uncommitted paths could not be read before the spawn",
		},
		{
			name: "no worktree seam tells the arbiter it edits nothing", noSeam: true, verdict: resumeVerdict,
			wantVerdict: loomengine.ArbiterVerdictResume, wantPrompt: "## No fix of your own",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newCallFixture(t, loomshed.NameParentAlign, shedengine.StateFailed)
			f.stopEnvelope = `{"kind":"producer"}`
			worktree := &fakeWorktree{
				current: spawn, changes: tt.spawnChanges, changesErr: tt.spawnChangesErr, snapshotErr: tt.snapshotErr,
				descends: tt.descends, commits: tt.commits, ancestorErr: tt.ancestorErr, logErr: tt.logErr,
			}
			if !tt.noSeam {
				f.worktree = worktree
			}
			f.fake.waitResult = tt.waitResult
			f.fake.onWait = func(shuttleengine.Spec) {
				worktree.current = tt.after
				worktree.changes = tt.afterChanges
				worktree.snapshotErr = tt.afterSnapshotErr
				worktree.changesErr = tt.afterChangesErr
				if tt.verdict != "" {
					writeVerdictFile(t, f.attemptDir(1), tt.verdict)
				}
			}

			envelope, err := f.run()

			if tt.wantRefusal != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantRefusal) || !strings.Contains(err.Error(), "way forward:") {
					t.Fatalf("Settle() error = %v; want a refusal containing %q and a way forward", err, tt.wantRefusal)
				}
				if len(f.fake.starts) != 0 {
					t.Errorf("starts = %d; want none", len(f.fake.starts))
				}
				return
			}
			if err != nil {
				t.Fatalf("Settle() error = %v; want nil", err)
			}
			if envelope.Verdict != tt.wantVerdict || envelope.Cause != tt.wantCause {
				t.Errorf("verdict, cause = %q, %q; want %q, %q", envelope.Verdict, envelope.Cause, tt.wantVerdict, tt.wantCause)
			}
			if !slices.Equal(envelope.Commits, tt.wantCommits) {
				t.Errorf("commits = %q; want %q", envelope.Commits, tt.wantCommits)
			}
			if !strings.Contains(envelope.Reason, tt.wantReason) {
				t.Errorf("reason = %q; want it to contain %q", envelope.Reason, tt.wantReason)
			}
			for _, want := range tt.wantQuestion {
				if !strings.Contains(envelope.Question, want) {
					t.Errorf("question = %q; want it to contain %q", envelope.Question, want)
				}
			}
			if len(f.fake.starts) != 1 || !strings.Contains(f.fake.starts[0].Prompt, tt.wantPrompt) {
				t.Errorf("the spawned prompt lacks %q", tt.wantPrompt)
			}
			saved, _, err := loomengine.ReadArbiterEnvelope(loomengine.ArbiterEnvelopePath(f.attemptDir(1)))
			if err != nil || !slices.Equal(saved.Commits, tt.wantCommits) {
				t.Errorf("envelope.json commits = %q, err %v; want %q", saved.Commits, err, tt.wantCommits)
			}
			if tt.viaSeam {
				// The attempt is settled, so the second call returns its envelope without spawning.
				outcome, err := Seam(f.deps(), testRun, func(string) bool { return false }).Judge(sheddriver.ArbiterRequest{EnvelopePath: f.envelopePath, ReportPath: f.reportPath, CaseBriefPath: f.caseBriefPath})
				if err != nil || !slices.Equal(outcome.Commits, tt.wantCommits) {
					t.Errorf("Judge commits = %q, err %v; want %q", outcome.Commits, err, tt.wantCommits)
				}
			}
			attempt, err := loomengine.ReadArbiterAttempt(f.attemptDir(1))
			if err != nil {
				t.Fatalf("ReadArbiterAttempt: %v", err)
			}
			switch {
			case tt.noSeam && attempt.Snapshot != nil:
				t.Errorf("attempt snapshot = %+v; want none with no worktree seam", attempt.Snapshot)
			case !tt.noSeam && (attempt.Snapshot == nil || !attempt.Snapshot.Equal(spawn)):
				t.Errorf("attempt snapshot = %+v; want the worktree at spawn, %+v", attempt.Snapshot, spawn)
			}
			if !maps.Equal(attempt.Changes, tt.spawnChanges) {
				t.Errorf("attempt changes = %q; want the uncommitted paths at spawn, %q", attempt.Changes, tt.spawnChanges)
			}
			if tt.after.Head == moved.Head {
				wantPair := [2]string{spawn.Head, moved.Head}
				if worktree.ancestorArgs != wantPair {
					t.Errorf("IsAncestor(sha, ref) = %q; want the spawn HEAD and the current HEAD, %q", worktree.ancestorArgs, wantPair)
				}
				if tt.descends && tt.ancestorErr == nil && worktree.logArgs != wantPair {
					t.Errorf("CommitLog(from, to) = %q; want the spawn HEAD and the current HEAD, %q", worktree.logArgs, wantPair)
				}
			}
		})
	}
}

// TestSeam_JudgeDeferredNote covers the board note the seam's Judge outcome carries.
// An accepted budget round with open BLOCKING findings at a closed scope carries a note.
// The note's slug fits the board's limit.
// Every other settle carries no note.
func TestSeam_JudgeDeferredNote(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const boardSlugLimit = 32
	tests := []struct {
		name        string
		level       dobbyengine.AutonomyLevel
		facts       shedadapters.EscalationFacts
		scopeClosed bool
		// slug replaces the fixture's task slug when non-empty.
		slug       string
		wantResume bool
		wantNote   bool
	}{
		{
			name: "an accept at a closed scope with open BLOCKING findings leaves a note", level: dobbyengine.AutonomyHalts,
			facts: deferredBlockingRound(shedadapters.CirclingAccept), scopeClosed: true, wantResume: true, wantNote: true,
		},
		{
			name: "a task slug past the board's limit still yields a slug within it", level: dobbyengine.AutonomyHalts,
			facts: deferredBlockingRound(shedadapters.CirclingAccept), scopeClosed: true, slug: "a-very-long-task-slug-that-overflows-the-limit",
			wantResume: true, wantNote: true,
		},
		{
			name: "an accept at an open scope leaves no note", level: dobbyengine.AutonomyHalts,
			facts: deferredBlockingRound(shedadapters.CirclingAccept), wantResume: true,
		},
		{
			name: "an accept with no open BLOCKING finding leaves no note", level: dobbyengine.AutonomyHalts,
			facts: shedadapters.EscalationFacts{Round: 3, Decision: shedadapters.CirclingAccept}, scopeClosed: true, wantResume: true,
		},
		{
			name: "a continue at a closed scope leaves no note", level: dobbyengine.AutonomyHalts,
			facts: deferredBlockingRound(shedadapters.CirclingContinue), scopeClosed: true, wantResume: true,
		},
		{
			name: "an accept the rules close is handed on and leaves no note", level: dobbyengine.AutonomyOff,
			facts: deferredBlockingRound(shedadapters.CirclingAccept), scopeClosed: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newCallFixture(t, "Plan-Bouncer", shedengine.StateAwaiting)
			f.escalateOverBudget(tt.level, tt.facts)
			f.scopeClosed = tt.scopeClosed
			f.slug = tt.slug
			f.fake.onWait = func(shuttleengine.Spec) { writeVerdictFile(t, f.attemptDir(1), resumeVerdict) }
			if err := os.WriteFile(f.envelopePath, []byte(f.stopEnvelope), 0o644); err != nil {
				t.Fatal(err)
			}
			seam := Seam(f.deps(), testRun, func(string) bool { return false })

			outcome, err := seam.Judge(sheddriver.ArbiterRequest{EnvelopePath: f.envelopePath, ReportPath: f.reportPath, CaseBriefPath: f.caseBriefPath})

			if err != nil {
				t.Fatalf("Judge() error = %v; want nil", err)
			}
			if outcome.Resume != tt.wantResume {
				t.Errorf("Judge() resume = %v; want %v", outcome.Resume, tt.wantResume)
			}
			if !tt.wantNote {
				if len(outcome.Notes) != 0 {
					t.Errorf("Judge() notes = %+v; want none", outcome.Notes)
				}
				return
			}
			if len(outcome.Notes) != 1 {
				t.Fatalf("Judge() notes = %+v; want the deferred-findings note alone", outcome.Notes)
			}
			note := outcome.Notes[0]
			if note.Slug == "" || len(note.Slug) > boardSlugLimit {
				t.Errorf("note slug = %q; want 1 to %d characters", note.Slug, boardSlugLimit)
			}
			for _, want := range []string{"k1, k2", "F1", "needs a design change", "F2", "out of scope"} {
				if !strings.Contains(note.Body, want) {
					t.Errorf("note body = %q; want it to contain %q", note.Body, want)
				}
			}
			// The attempt is settled, so the second call returns its envelope without spawning.
			again, err := seam.Judge(sheddriver.ArbiterRequest{EnvelopePath: f.envelopePath, ReportPath: f.reportPath, CaseBriefPath: f.caseBriefPath})
			if err != nil || len(again.Notes) != 1 || again.Notes[0].Slug != note.Slug {
				t.Errorf("second Judge() notes = %+v, err %v; want the slug %q again", again.Notes, err, note.Slug)
			}
			if len(f.fake.starts) != 1 {
				t.Errorf("starts = %d; want the one spawn", len(f.fake.starts))
			}
		})
	}
}

// TestSeam_JudgeRulings covers the arbiter's own rulings at a review escalation.
// Where the settlement table gives them at the run's level, a resume that closed the segment records each ruling.
// It carries one note per ruling's follow-up, in the task's project with the follow-up's labels.
// A second call records the same rulings and yields the same slug.
// Where the table does not, the call hands the same resume on and records nothing.
func TestSeam_JudgeRulings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const boardSlugLimit = 32
	// rulingVerdict is a resume that ruled D1, with a follow-up, and D2; it closed the segment with the circling verb args.
	rulingVerdict := func(args string) string {
		return "verdict: resume\nreason: the record leaves D1 open, and keeping the guard stays within the entry's goal\n" +
			"verbs:\n  - lym loom circling " + args + "\n" +
			"rulings:\n  - finding: D1\n    call: keep the guard the diff adds\n" +
			"    follow_up:\n      title: Set the hub key\n      body: The guard reads a hub key no hub sets yet.\n      labels: [config]\n" +
			"  - finding: D2\n    call: drop the retry\n"
	}
	decisionRound := func(decision shedadapters.CirclingDecision) shedadapters.EscalationFacts {
		return shedadapters.EscalationFacts{Round: 2, Cause: shedadapters.EscalationDecision, Decision: decision}
	}
	tests := []struct {
		name    string
		level   dobbyengine.AutonomyLevel
		facts   shedadapters.EscalationFacts
		verdict string
		// scopeOpen leaves the task's scope open, where the default is a closed one.
		scopeOpen bool
		// wantCause is the cause of a hand-on the call makes itself, empty for a resume.
		wantCause string
		// wantReason is the text a hand-on's reason must contain.
		wantReason string
	}{
		{
			name: "at full a ruling that leaves no fixer work closes the segment with an accept", level: dobbyengine.AutonomyFull,
			facts: decisionRound(shedadapters.CirclingAccept), verdict: rulingVerdict("accept operator-surface-task"),
		},
		{
			name: "at full a ruling that leaves fixer work closes the segment with an in-scope continue", level: dobbyengine.AutonomyFull,
			facts: decisionRound(shedadapters.CirclingContinue), verdict: rulingVerdict("continue operator-surface-task --in-scope D1"),
		},
		{
			name: "at halts the same ruling hands on", level: dobbyengine.AutonomyHalts,
			facts: decisionRound(shedadapters.CirclingAccept), verdict: rulingVerdict("accept operator-surface-task"), wantCause: sheddriver.CausePrecondition,
			wantReason: "verdict for an arbiter's ruling at autonomy level `halts` is none",
		},
		{
			name: "at full the same ruling with the task's scope still open hands on", level: dobbyengine.AutonomyFull,
			facts: decisionRound(shedadapters.CirclingAccept), verdict: rulingVerdict("accept operator-surface-task"), scopeOpen: true,
			wantCause: sheddriver.CausePrecondition, wantReason: "the task's scope is still open",
		},
		{
			name: "at full a ruling at a hard-cap escalation holding no grant hands on", level: dobbyengine.AutonomyFull,
			facts:   shedadapters.EscalationFacts{Round: 2, Cause: shedadapters.EscalationHardCap, Decision: shedadapters.CirclingAccept},
			verdict: rulingVerdict("accept operator-surface-task"), wantCause: sheddriver.CausePrecondition, wantReason: "the escalation's cause is hard-cap with no extra round granted",
		},
		{
			name: "at full a budget escalation at the hard cap whose segment holds a grant continues below the raised cap", level: dobbyengine.AutonomyFull,
			facts: shedadapters.EscalationFacts{
				Round: 4, Cause: shedadapters.EscalationBudget, Decision: shedadapters.CirclingContinue,
				AtHardCap: true, AwaitsOperator: true, OpenBlocking: []string{"k1"}, ContinueSpent: true, GrantRound: 4,
			},
			verdict: rulingVerdict("continue operator-surface-task --extra-round --in-scope D1"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newCallFixture(t, "Code-Bouncer", shedengine.StateAwaiting)
			f.producerRowNames = append(f.producerRowNames, "Code-Bouncer")
			f.escalationOpen, f.escalationCause, f.circlingPending = true, tt.facts.Cause, true
			f.autonomy, f.escalationFacts = tt.level, &tt.facts
			f.scopeClosed = !tt.scopeOpen
			f.fake.onWait = func(shuttleengine.Spec) { writeVerdictFile(t, f.attemptDir(1), tt.verdict) }
			if err := os.WriteFile(f.envelopePath, []byte(f.stopEnvelope), 0o644); err != nil {
				t.Fatal(err)
			}
			deps := f.deps()
			var recorded []discussionparser.Ruling
			deps.RecordRulings = func(rulings []discussionparser.Ruling) error {
				recorded = append(recorded, rulings...)
				return nil
			}
			seam := Seam(deps, testRun, func(string) bool { return true })

			outcome, err := seam.Judge(sheddriver.ArbiterRequest{EnvelopePath: f.envelopePath, ReportPath: f.reportPath, CaseBriefPath: f.caseBriefPath})

			if err != nil {
				t.Fatalf("Judge() error = %v; want nil", err)
			}
			if tt.wantCause != "" {
				if outcome.Resume || outcome.Cause != tt.wantCause || len(outcome.Notes) != 0 || len(recorded) != 0 {
					t.Errorf("Judge() resume, cause, notes, recorded = %v, %q, %+v, %+v; want a %s hand-on with no note and no ruling", outcome.Resume, outcome.Cause, outcome.Notes, recorded, tt.wantCause)
				}
				if !strings.Contains(outcome.Reason, tt.wantReason) {
					t.Errorf("Judge() reason = %q; want it to contain %q", outcome.Reason, tt.wantReason)
				}
				return
			}
			if !outcome.Resume || outcome.Cause != "" {
				t.Fatalf("Judge() resume, cause = %v, %q; want the arbiter's own resume", outcome.Resume, outcome.Cause)
			}
			saved, _, err := loomengine.ReadArbiterEnvelope(loomengine.ArbiterEnvelopePath(f.attemptDir(1)))
			if wantRelaunch := "lym shed step " + testRun + " --until-stop --arbiter-attempt 1"; err != nil || saved.Relaunch != wantRelaunch {
				t.Errorf("envelope.json relaunch = %q, %v; want %q", saved.Relaunch, err, wantRelaunch)
			}
			if len(outcome.Notes) != 1 {
				t.Fatalf("Judge() notes = %+v; want the one note of D1's follow-up", outcome.Notes)
			}
			note := outcome.Notes[0]
			if note.Title != "Set the hub key" || note.Label != followUpNoteLabel || !slices.Equal(note.Labels, []string{"config"}) || !note.InTaskProject {
				t.Errorf("note title, label, labels, in task project = %q, %q, %q, %v; want %q, %q, [config], true", note.Title, note.Label, note.Labels, note.InTaskProject, "Set the hub key", followUpNoteLabel)
			}
			if note.Slug == "" || len(note.Slug) > boardSlugLimit {
				t.Errorf("note slug = %q; want 1 to %d characters", note.Slug, boardSlugLimit)
			}
			for _, want := range []string{"The guard reads a hub key no hub sets yet.", "The arbiter of run " + testRun, fmt.Sprintf("finding D1 of round %d at Code-Bouncer", tt.facts.Round)} {
				if !strings.Contains(note.Body, want) {
					t.Errorf("note body = %q; want it to contain %q", note.Body, want)
				}
			}
			where := fmt.Sprintf("round %d at Code-Bouncer of run %s", tt.facts.Round, testRun)
			if len(recorded) != 2 {
				t.Fatalf("recorded rulings = %+v; want the two rulings", recorded)
			}
			for i, want := range []discussionparser.Ruling{
				{By: "arbiter", Date: f.now, Finding: "D1", Where: where, Call: "keep the guard the diff adds", FollowUp: note.Slug + " (Set the hub key)"},
				{By: "arbiter", Date: f.now, Finding: "D2", Where: where, Call: "drop the retry"},
			} {
				got := recorded[i]
				want.ID = got.ID
				if got != want || !strings.HasPrefix(got.ID, fmt.Sprintf("arbiter-r%d-", tt.facts.Round)) {
					t.Errorf("recorded ruling %d = %+v; want %+v with an ID opening arbiter-r%d-", i, got, want, tt.facts.Round)
				}
			}
			if recorded[0].ID == recorded[1].ID {
				t.Errorf("ruling IDs = %q and %q; want one distinct ID for each ruling", recorded[0].ID, recorded[1].ID)
			}
			// A relaunched arbiter's call over the same attempt records the same rulings and rewrites the same note.
			again, err := seam.Judge(sheddriver.ArbiterRequest{EnvelopePath: f.envelopePath, ReportPath: f.reportPath, CaseBriefPath: f.caseBriefPath})
			if err != nil || len(again.Notes) != 1 || again.Notes[0].Slug != note.Slug {
				t.Errorf("second Judge() notes = %+v, err %v; want the slug %q again", again.Notes, err, note.Slug)
			}
			if len(recorded) != 4 || recorded[2] != recorded[0] || recorded[3] != recorded[1] {
				t.Errorf("rulings recorded by the second Judge() = %+v; want the first call's two again", recorded[2:])
			}
		})
	}
}

// TestCall_VerdictOutcomes covers how a spawned arbiter's end becomes the settled envelope.
func TestCall_VerdictOutcomes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		producer     string
		state        shedengine.State
		verdict      string
		waitResult   shuttleengine.Result
		setup        func(f *callFixture)
		wantVerdict  string
		wantCause    string
		wantGoto     string
		wantRelaunch string
		wantRunStops int
		// wantAttachTimeouts is the timeout of each attach the call makes after the wait ends.
		wantAttachTimeouts []time.Duration
		// wantReason is a substring of the settled reason, and wantQuestion of its question, each asserted when non-empty.
		wantReason   string
		wantQuestion string
		// wantError is set for a run the call refuses after the arbiter started.
		wantError bool
		// wantWithdrawn expects the recorded circling decision gone, where the setup left one pending.
		wantWithdrawn bool
	}{
		{
			name: "a marker that cannot be written stops the started arbiter and refuses", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup: func(f *callFixture) {
				// The marker turns unwritable during the start, so the write recording the started strand is the one that fails.
				f.fake.onStart = func(shuttleengine.Spec) {
					if err := errors.Join(os.Remove(f.markerPath()), os.Mkdir(f.markerPath(), 0o755)); err != nil {
						t.Error(err)
					}
				}
			},
			wantError: true, wantRunStops: 1,
		},
		{
			name: "a valid resume carries its relaunch line", producer: "Plan-Write", state: shedengine.StateFailed,
			verdict: resumeVerdict, setup: func(f *callFixture) { f.stopEnvelope = `{"kind":"producer"}` },
			wantVerdict:  loomengine.ArbiterVerdictResume,
			wantRelaunch: "lym shed step " + testRun + " --until-stop --arbiter-attempt 1",
		},
		{
			name: "a resume at a blocked stop with a goto target", producer: loomshed.NameParentAlign, state: shedengine.StateBlocked,
			verdict:     "verdict: resume\nreason: go back\ngoto: Plan-Write\n",
			wantVerdict: loomengine.ArbiterVerdictResume, wantGoto: "Plan-Write",
			wantRelaunch: "lym shed step " + testRun + " --until-stop --arbiter-attempt 1",
		},
		{
			name: "a resume at an escalation with its decision recorded", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			verdict: resumeVerdict,
			setup: func(f *callFixture) {
				f.escalationOpen = true
				f.circlingPending = true
			},
			wantVerdict:  loomengine.ArbiterVerdictResume,
			wantRelaunch: "lym shed step " + testRun + " --until-stop --arbiter-attempt 1",
		},
		{
			name: "a resume recording an accept the rules close under level off hands on as a precondition", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			verdict: resumeVerdict,
			setup: func(f *callFixture) {
				f.escalateOverBudget(dobbyengine.AutonomyOff, deferredBlockingRound(shedadapters.CirclingAccept))
			},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition,
			wantReason: "the accept recorded for round 2 is one the budget rules close", wantQuestion: "decision was withdrawn", wantWithdrawn: true,
		},
		{
			name: "the arbiter's own hand-on over an accept the rules close withdraws it", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			verdict: handOnVerdict,
			setup: func(f *callFixture) {
				f.escalateOverBudget(dobbyengine.AutonomyOff, deferredBlockingRound(shedadapters.CirclingAccept))
			},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantQuestion: "decision was withdrawn", wantWithdrawn: true,
		},
		{
			name: "a timeout over an accept the rules close withdraws it", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			waitResult: shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout},
			setup: func(f *callFixture) {
				f.escalateOverBudget(dobbyengine.AutonomyOff, deferredBlockingRound(shedadapters.CirclingAccept))
			},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseTimeout, wantRunStops: 1, wantWithdrawn: true,
		},
		{
			name: "an overridden attempt's hand-on keeps a decision the rules close", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			setup: func(f *callFixture) {
				f.escalateOverBudget(dobbyengine.AutonomyOff, deferredBlockingRound(shedadapters.CirclingAccept))
				f.fake.onStart = func(shuttleengine.Spec) {
					if err := loomengine.MarkArbiterOverridden(f.attemptDir(1)); err != nil {
						t.Error(err)
					}
				}
			},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseOverridden, wantRunStops: 1,
			wantQuestion: "resume the run on your recorded decision",
		},
		{
			name: "a closed decision that cannot be withdrawn is named in the question", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			verdict: resumeVerdict,
			setup: func(f *callFixture) {
				f.escalateOverBudget(dobbyengine.AutonomyOff, deferredBlockingRound(shedadapters.CirclingAccept))
				f.withdrawErr = errors.New("read-only directory")
			},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition, wantQuestion: "could not be withdrawn (read-only directory)",
		},
		{
			name: "a resume recording a continue after a spent continue hands on as a precondition", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			verdict: resumeVerdict,
			setup: func(f *callFixture) {
				facts := deferredBlockingRound(shedadapters.CirclingContinue)
				facts.ContinueSpent = true
				f.escalateOverBudget(dobbyengine.AutonomyHalts, facts)
			},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition,
			wantReason: "the continue recorded for round 2 is one the budget rules close", wantWithdrawn: true,
		},
		{
			name: "a resume recording an accept under level halts over deferred open BLOCKING findings goes on", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			verdict: resumeVerdict,
			setup: func(f *callFixture) {
				f.escalateOverBudget(dobbyengine.AutonomyHalts, deferredBlockingRound(shedadapters.CirclingAccept))
			},
			wantVerdict:  loomengine.ArbiterVerdictResume,
			wantRelaunch: "lym shed step " + testRun + " --until-stop --arbiter-attempt 1",
		},
		{
			name: "a resume at a budget escalation whose facts do not read hands on as a precondition", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			verdict: resumeVerdict,
			setup: func(f *callFixture) {
				f.escalateOverBudget(dobbyengine.AutonomyHalts, deferredBlockingRound(shedadapters.CirclingAccept))
				f.escalationFactsErr = errors.New("ledger torn")
			},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition,
			wantReason: "the escalation's facts could not be read: ledger torn",
		},
		{
			name: "a hand-on carries its question", producer: "Plan-Write", state: shedengine.StateBlocked,
			verdict: handOnVerdict, wantVerdict: loomengine.ArbiterVerdictHandOn,
		},
		{
			name: "no verdict file reads missing", producer: "Plan-Write", state: shedengine.StateBlocked,
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseMissing,
		},
		{
			name: "an unparseable verdict reads unparseable", producer: "Plan-Write", state: shedengine.StateBlocked,
			verdict: "verdict: [", wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseUnparseable,
		},
		{
			name: "a resume at an escalation with no pending decision", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			verdict: resumeVerdict, setup: func(f *callFixture) { f.escalationOpen = true },
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition,
		},
		{
			name: "a resume at a blocked stop with no goto target", producer: "Plan-Write", state: shedengine.StateBlocked,
			verdict: resumeVerdict, wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition,
		},
		{
			name: "a resume naming a goto target past the current row", producer: "Plan-Write", state: shedengine.StateBlocked,
			verdict:     "verdict: resume\nreason: skip ahead\ngoto: Finalize\n",
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition,
		},
		{
			name: "a resume naming a goto target the guard refuses", producer: loomshed.NameParentAlign, state: shedengine.StateBlocked,
			verdict: "verdict: resume\nreason: go back\ngoto: Plan-Write\n",
			setup: func(f *callFixture) {
				f.gotoGuard = func(string) (string, error) { return "the Plan-Review verdict is settled", nil }
			},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CausePrecondition,
			wantReason: "the Plan-Review verdict is settled",
		},
		{
			name: "a timeout stops the run and reads hand-on", producer: "Plan-Write", state: shedengine.StateBlocked,
			waitResult:  shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseTimeout, wantRunStops: 1,
		},
		{
			name: "a timeout after a usage-limit wait attaches again for the remainder and concludes from that attach", producer: "Plan-Write", state: shedengine.StateBlocked,
			waitResult: shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout},
			setup: func(f *callFixture) {
				f.fake.usageLimitWait = 10 * time.Minute
				f.fake.attachFound = true
				f.fake.onAttach = func(shuttleengine.Spec) { writeVerdictFile(t, f.attemptDir(1), handOnVerdict) }
			},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantAttachTimeouts: []time.Duration{40 * time.Minute},
		},
		{
			name: "a timeout after a usage-limit wait whose attach finds no live arbiter reads missing", producer: "Plan-Write", state: shedengine.StateBlocked,
			waitResult:  shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout},
			setup:       func(f *callFixture) { f.fake.usageLimitWait = 10 * time.Minute },
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseMissing, wantAttachTimeouts: []time.Duration{40 * time.Minute},
		},
		{
			name: "a timeout whose usage-limit wait cannot be read stops the run and reads timeout", producer: "Plan-Write", state: shedengine.StateBlocked,
			waitResult: shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout},
			setup: func(f *callFixture) {
				f.fake.usageLimitWait = 10 * time.Minute
				f.fake.usageLimitWaitErr = errors.New("reed unreachable")
			},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseTimeout, wantRunStops: 1,
		},
		{
			name: "a died run stops and reads hand-on", producer: "Plan-Write", state: shedengine.StateBlocked,
			waitResult:  shuttleengine.Result{Outcome: shuttleengine.OutcomeDied},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseDied, wantRunStops: 1,
		},
		{
			name: "a run ended on an API error stops and reads hand-on naming the error", producer: "Plan-Write", state: shedengine.StateBlocked,
			waitResult:  shuttleengine.Result{Outcome: shuttleengine.OutcomeAPIError, APIError: "server_error"},
			wantVerdict: loomengine.ArbiterVerdictHandOn, wantCause: sheddriver.CauseAPIError, wantRunStops: 1,
			wantReason: "server_error", wantQuestion: "server_error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newCallFixture(t, tt.producer, tt.state)
			if tt.setup != nil {
				tt.setup(f)
			}
			f.fake.waitResult = tt.waitResult
			f.fake.onWait = func(shuttleengine.Spec) {
				if tt.verdict != "" {
					writeVerdictFile(t, f.attemptDir(1), tt.verdict)
				}
			}
			recorded := f.circlingPending

			envelope, err := f.run()

			if withdrawn := recorded && !f.circlingPending; withdrawn != tt.wantWithdrawn {
				t.Errorf("circling decision withdrawn = %v; want %v", withdrawn, tt.wantWithdrawn)
			}
			if tt.wantError {
				if err == nil {
					t.Fatalf("Settle() error = nil, envelope %+v; want an error", envelope)
				}
				if f.fake.runStops != tt.wantRunStops {
					t.Errorf("run stops = %d; want %d", f.fake.runStops, tt.wantRunStops)
				}
				return
			}
			if err != nil {
				t.Fatalf("Settle() error = %v; want nil", err)
			}
			if envelope.Verdict != tt.wantVerdict || envelope.Cause != tt.wantCause || envelope.Goto != tt.wantGoto {
				t.Errorf("verdict, cause, goto = %q, %q, %q; want %q, %q, %q", envelope.Verdict, envelope.Cause, envelope.Goto, tt.wantVerdict, tt.wantCause, tt.wantGoto)
			}
			if !strings.Contains(envelope.Reason, tt.wantReason) {
				t.Errorf("reason = %q; want it to contain %q", envelope.Reason, tt.wantReason)
			}
			if !strings.Contains(envelope.Question, tt.wantQuestion) {
				t.Errorf("question = %q; want it to contain %q", envelope.Question, tt.wantQuestion)
			}
			if envelope.Relaunch != tt.wantRelaunch {
				t.Errorf("relaunch = %q; want %q", envelope.Relaunch, tt.wantRelaunch)
			}
			if envelope.Attempt != 1 || envelope.AttemptDir != f.attemptDir(1) || envelope.VerdictPath != loomengine.ArbiterVerdictPath(f.attemptDir(1)) {
				t.Errorf("attempt, attempt_dir, verdict_path = %v, %v, %v; want 1 and the attempt's paths", envelope.Attempt, envelope.AttemptDir, envelope.VerdictPath)
			}
			if tt.wantVerdict == loomengine.ArbiterVerdictHandOn && envelope.Question == "" {
				t.Error("hand-on question is empty; want the question for the parent")
			}
			if f.fake.runStops != tt.wantRunStops {
				t.Errorf("run stops = %d; want %d", f.fake.runStops, tt.wantRunStops)
			}
			var attachTimeouts []time.Duration
			for _, spec := range f.fake.attaches {
				attachTimeouts = append(attachTimeouts, spec.Timeout)
			}
			if !slices.Equal(attachTimeouts, tt.wantAttachTimeouts) {
				t.Errorf("attach timeouts = %v; want %v", attachTimeouts, tt.wantAttachTimeouts)
			}
			saved, found, err := loomengine.ReadArbiterEnvelope(loomengine.ArbiterEnvelopePath(f.attemptDir(1)))
			if err != nil || !found || saved.Verdict != tt.wantVerdict || saved.Cause != tt.wantCause || saved.Relaunch != tt.wantRelaunch {
				t.Errorf("envelope.json = %+v, found %v, err %v; want the settled verdict, cause and relaunch", saved, found, err)
			}
			if tt.wantWithdrawn {
				// A decision recorded after the attempt settled is the parent's, and a second call leaves it.
				f.circlingPending = true
				if _, err := f.run(); err != nil || !f.circlingPending {
					t.Errorf("second Settle() error = %v, decision pending = %v; want nil and the later decision kept", err, f.circlingPending)
				}
			}
		})
	}
}
