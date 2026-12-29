// fixerrun_test.go drives the merge fixer loop over a fake seat runner.
// The tests run over the gate fixture's fake verify tree and fake seams.
// fakeFixerSeats is a shared fake.

package landingshed

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// fakeFixerSeats runs each session as scripted callbacks, one per turn.
// It calls the table's gate closure after each turn, at most once more than the gate's attempts.
type fakeFixerSeats struct {
	// turns scripts each turn by its index: a turn may write the report, commit, or dirty the tree;
	// it may also move the remote tip or release a lock record.
	// A turn past the script does nothing.
	turns []func()
	// reviewTurns scripts the turns of a fix review session the same way.
	reviewTurns []func()
	// sessionTimeout makes the session end on the table's timeout without reaching the gate closure.
	sessionTimeout bool
	// startErr fails any session but a fix review before any turn.
	startErr error
	// For a fix review session alone: reviewTimeout ends it on the table's timeout; reviewStartErr fails it before any turn.
	reviewTimeout  bool
	reviewStartErr error
	// hangAfter, when above zero, ends the turn at that index with hangOutcome after its callback, never reaching the gate.
	hangAfter   int
	hangOutcome shuttleengine.Outcome

	// tables records every table Run was given.
	tables []seatengine.Table
	// findings records the findings of every re-prompting gate result, in order.
	findings []string
	// turnsRun counts the turns Run ran.
	turnsRun int
}

// chair returns the seat run's result for a chair session that ended with outcome.
// Nothing exists at its run directory, as after the cleanup that follows a done session.
func (f *fakeFixerSeats) chair(outcome shuttleengine.Outcome) seatengine.Result {
	return seatengine.Result{Chair: shuttleengine.Result{Outcome: outcome, RunDir: "/runs/fixer", SessionID: "sess-fixer", Engine: "claude"}}
}

// Run runs the scripted turns until the gate passes, ends the run, or its re-prompts are spent.
func (f *fakeFixerSeats) Run(table seatengine.Table) (seatengine.Result, error) {
	f.tables = append(f.tables, table)
	isReview := table.RolePrefix == fixReviewRole
	if isReview && f.reviewStartErr != nil {
		return seatengine.Result{}, f.reviewStartErr
	}
	if !isReview && f.startErr != nil {
		return seatengine.Result{}, f.startErr
	}
	if f.sessionTimeout || (isReview && f.reviewTimeout) {
		return f.chair(shuttleengine.OutcomeTimeout), nil
	}
	turns := f.turns
	if isReview {
		turns = f.reviewTurns
	}
	entry := table.Gate[0]
	for turn := 0; turn <= entry.Attempts; turn++ {
		f.turnsRun++
		if turn < len(turns) {
			turns[turn]()
		}
		if f.hangAfter > 0 && turn == f.hangAfter {
			return f.chair(f.hangOutcome), nil
		}
		result, err := entry.Gate()
		if err != nil {
			return seatengine.Result{}, err
		}
		if result.Passed || result.Terminal {
			break
		}
		f.findings = append(f.findings, result.Findings)
	}
	return f.chair(shuttleengine.OutcomeDone), nil
}

// fixerRunFixture wires one fixer run to a gate fixture, a fake seat runner and a fake remote tip.
// The task head is an ancestor of the moved remote tip and holds no commit the remote tip moves to.
type fixerRunFixture struct {
	run       fixerRun
	gate      *gateFixture
	seats     *fakeFixerSeats
	deps      Deps
	remoteTip string
	// ancestorErr, when set, is the error the ancestry seam fails with.
	ancestorErr error
}

const (
	fixerTestRow = "Finalize"
	fixerTestCap = 2
)

// newFixerRunFixture returns a fixture over a fresh gate fixture, with a fake seat runner that has no scripted turns.
func newFixerRunFixture(t *testing.T) *fixerRunFixture {
	t.Helper()
	fx := &fixerRunFixture{
		gate:      newGateFixture(t, "finalize", "go test ./...", nil),
		seats:     &fakeFixerSeats{},
		remoteTip: "remote-1",
	}
	scratch := t.TempDir()
	stencilsDir := t.TempDir()
	stencilkit.SeedInto(t, stencilsDir)
	writeVerifyLog(t, fx.gate, "FAIL\n")
	fx.deps = Deps{
		GateKey:            "finalize",
		ScratchDir:         scratch,
		RecordsDir:         t.TempDir(),
		StencilsDir:        stencilsDir,
		DecisionRecordPath: filepath.Join(scratch, "decision-record.md"),
		MergeRecordPath:    MergeRecordPath(scratch),
		TaskBranch:         "task-branch",
		ParentBranch:       "main",
		Slug:               "my-slug",
		Config:             Config{Fixer: "claude:opus", FixerTimeoutMin: 5},
		Registry:           modelspec.Registry{},
		FixerSeats:         fx.seats,
		TaskRemoteTip:      func() (string, error) { return fx.remoteTip, nil },
		TaskHead:           func() (string, error) { return "head-1", nil },
		IsAncestor:         func(sha, _ string) (bool, error) { return sha == "head-1", fx.ancestorErr },
	}
	fx.run = newFixerRun(fx.deps, fixerTestRow, fx.gate.gate)
	return fx
}

// reportFixed returns a turn that writes a report saying fixed.
func (fx *fixerRunFixture) reportFixed(t *testing.T) func() {
	return func() {
		if err := os.WriteFile(filepath.Join(fx.deps.ScratchDir, fixerTestRow+"-fixer-report.md"), []byte(fixedReport), 0o644); err != nil {
			t.Errorf("write fixer report: %v", err)
		}
	}
}

// execute runs the fixture's fixer run in finalize mode from the attempt record rec, under the tests' turn cap.
func (fx *fixerRunFixture) execute(rec FixerAttempts) (fixerOutcome, FixerAttempts, error) {
	return fx.run.run(context.Background(), FixerModeFinalize, rec, fixerTestCap, "merged")
}

const (
	fixedReport    = "verdict: fixed\n\n## Parent changes\n\n## Fixes\n- c1 fixed the failing test\n"
	escalateReport = "verdict: escalate\n\n## Parent changes\n\n## Fixes\n\n## Conflict\nThe parent renamed X against decision D3.\n"
)

func TestFixerRun_Outcomes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failing := verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1}
	tests := []struct {
		name string
		// spent is how many attempts the entry has spent before the run.
		spent int
		// setup scripts the session, given a turn that reports the failure as fixed.
		setup     func(fx *fixerRunFixture, fixed func())
		wantEnd   fixerEnd
		wantSpent int
		wantTurns int
	}{
		{
			name: "a gate that still fails after the last turn",
			setup: func(fx *fixerRunFixture, fixed func()) {
				fx.gate.fake.result = failing
				fx.seats.turns = []func(){fixed, fixed}
			},
			wantEnd: fixerEndSpent, wantSpent: fixerTestCap, wantTurns: 2,
		},
		{
			name:    "a session that outruns its bound without returning to the gate",
			setup:   func(fx *fixerRunFixture, _ func()) { fx.seats.sessionTimeout = true },
			wantEnd: fixerEndTimeout, wantSpent: 1,
		},
		{
			name: "a later turn that hangs after a failing gate",
			setup: func(fx *fixerRunFixture, fixed func()) {
				fx.gate.fake.result = failing
				fx.seats.turns = []func(){fixed}
				fx.seats.hangAfter, fx.seats.hangOutcome = 1, shuttleengine.OutcomeTimeout
			},
			wantEnd: fixerEndTimeout, wantSpent: fixerTestCap, wantTurns: 2,
		},
		{
			name: "a later turn that dies after a failing gate",
			setup: func(fx *fixerRunFixture, fixed func()) {
				fx.gate.fake.result = failing
				fx.seats.turns = []func(){fixed}
				fx.seats.hangAfter, fx.seats.hangOutcome = 1, shuttleengine.OutcomeDone
			},
			wantEnd: fixerEndNoReport, wantSpent: fixerTestCap, wantTurns: 2,
		},
		{
			name:    "a turn that writes no report over an earlier session's",
			setup:   func(_ *fixerRunFixture, fixed func()) { fixed() },
			wantEnd: fixerEndNoReport, wantSpent: 1, wantTurns: 1,
		},
		{
			name:  "a dirty tree after the last turn left",
			spent: fixerTestCap - 1,
			setup: func(fx *fixerRunFixture, fixed func()) {
				fx.gate.fake.dirtyAt(0, "a.go")
				fx.seats.turns = []func(){fixed}
			},
			wantEnd: fixerEndDirty, wantSpent: fixerTestCap, wantTurns: 1,
		},
		{
			name: "a gate whose runner crashed after a turn",
			setup: func(fx *fixerRunFixture, fixed func()) {
				fx.gate.fake.result = verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 134, Cause: gateslot.CauseRunnerCrash}
				fx.seats.turns = []func(){fixed, fixed}
			},
			wantEnd: fixerEndGateHalt, wantSpent: 1, wantTurns: 1,
		},
		{
			name: "a remote tip that moved during the session to a commit the task head lacks",
			setup: func(fx *fixerRunFixture, fixed func()) {
				fx.seats.turns = []func(){func() { fixed(); fx.remoteTip = "remote-2" }}
			},
			wantEnd: fixerEndPushed, wantSpent: 1, wantTurns: 1,
		},
		{
			name: "a remote ref deleted during the session",
			setup: func(fx *fixerRunFixture, fixed func()) {
				fx.seats.turns = []func(){func() { fixed(); fx.remoteTip = "" }}
			},
			wantEnd: fixerEndPushed, wantSpent: 1, wantTurns: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFixerRunFixture(t)
			tt.setup(fx, fx.reportFixed(t))

			outcome, rec, err := fx.execute(FixerAttempts{Entry: 1, Spent: tt.spent})

			if err != nil {
				t.Fatalf("run() error = %v; want nil", err)
			}
			if outcome.end != tt.wantEnd || rec.Spent != tt.wantSpent || fx.seats.turnsRun != tt.wantTurns {
				t.Errorf("run() end = %q with %d spent over %d turn(s); want %q with %d over %d",
					outcome.end, rec.Spent, fx.seats.turnsRun, tt.wantEnd, tt.wantSpent, tt.wantTurns)
			}
			onDisk, err := ReadFixerAttempts(FixerAttemptsPath(fx.deps.RecordsDir, fixerTestRow), 1)
			if err != nil || !reflect.DeepEqual(onDisk, rec) {
				t.Errorf("attempt record on disk = %+v, %v; want the returned %+v", onDisk, err, rec)
			}
			if reason := outcome.haltReason(fixerTestRow, false); !strings.HasPrefix(reason, LandingStopPrefix) {
				t.Errorf("haltReason() = %q; want the prefix %q", reason, LandingStopPrefix)
			}
		})
	}

	t.Run("a failing ancestry query over a moved remote tip is returned as an error", func(t *testing.T) {
		t.Parallel()
		fx := newFixerRunFixture(t)
		fx.ancestorErr = errors.New("ancestry query broke")
		fixed := fx.reportFixed(t)
		fx.seats.turns = []func(){func() { fixed(); fx.remoteTip = "remote-2" }}

		if _, _, err := fx.execute(FixerAttempts{Entry: 1}); !errors.Is(err, fx.ancestorErr) {
			t.Errorf("run() error = %v; want it to wrap %v", err, fx.ancestorErr)
		}
	})
}
