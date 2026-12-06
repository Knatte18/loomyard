// fixerrun_test.go drives the merge fixer loop over a fake seat runner.
// The tests run over the gate fixture's fake verify tree and fake seams.
// fakeFixerSeats is the shared fake the Merge-In and Finalize fixer tests drive too.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// fakeFixerSeats runs each session as scripted callbacks, one per turn.
// It then calls the table's gate closure, up to the gate's attempts.
type fakeFixerSeats struct {
	// turns scripts each turn by its index: a turn may write the report, commit, or dirty the tree;
	// it may also move the remote tip, advance the gate's clock, or release a lock record.
	// A turn past the script does nothing.
	turns []func()
	// reviewTurns scripts the turns of a fix review session the same way.
	reviewTurns []func()
	// startErr, when set, is returned by Run before any turn, as a seat that never started.
	startErr error
	// sessionTimeout makes the session end on the table's timeout without reaching the gate closure.
	sessionTimeout bool
	// For a fix review session alone: reviewTimeout ends it on the table's timeout; reviewStartErr fails it before any turn.
	reviewTimeout  bool
	reviewStartErr error
	// hangAfter, when above zero, ends the turn at that index with hangOutcome after its callback, never reaching the gate.
	hangAfter   int
	hangOutcome shuttleengine.Outcome
	// runDir is the run directory the session reports; empty reports fakeFixerRunDir.
	runDir string
	// omitSessionID and omitEngine have the session report no session id and no engine.
	omitSessionID bool
	omitEngine    bool

	// tables records every table Run was given.
	tables []seatengine.Table
	// findings records the findings of every re-prompting gate result, in order.
	findings []string
	// turnsRun counts the turns Run ran.
	turnsRun int
}

const (
	// fakeFixerRunDir is the run directory a fake session reports by default.
	// Nothing exists there, as after the cleanup that follows a done session.
	fakeFixerRunDir    = "/runs/fixer"
	fakeFixerSessionID = "sess-fixer"
	// fakeFixerSession is how a halt reason names the fake session.
	fakeFixerSession = "claude session " + fakeFixerSessionID
)

// chair returns the seat run's result for a chair session that ended with outcome.
func (f *fakeFixerSeats) chair(outcome shuttleengine.Outcome) seatengine.Result {
	runDir := f.runDir
	if runDir == "" {
		runDir = fakeFixerRunDir
	}
	chair := shuttleengine.Result{Outcome: outcome, RunDir: runDir, SessionID: fakeFixerSessionID, Engine: "claude"}
	if f.omitSessionID {
		chair.SessionID = ""
	}
	if f.omitEngine {
		chair.Engine = ""
	}
	return seatengine.Result{Chair: chair}
}

// Run runs the scripted turns until the gate passes, ends the run, or its re-prompts are spent.
func (f *fakeFixerSeats) Run(table seatengine.Table) (seatengine.Result, error) {
	f.tables = append(f.tables, table)
	if f.startErr != nil {
		return seatengine.Result{}, f.startErr
	}
	isReview := table.RolePrefix == fixReviewRole
	if isReview && f.reviewStartErr != nil {
		return seatengine.Result{}, f.reviewStartErr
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

// fixerRunFixture wires one fixer run to a gate fixture, a fake seat runner, a fake clock and a fake remote tip.
// head is the task head a turn may move by committing.
// ancestors holds each "sha..ref" pair the ancestry seam answers true for; any other pair answers false.
// ancestorErr and headErr, when set, are the errors the ancestry seam and the task head seam fail with.
type fixerRunFixture struct {
	run         fixerRun
	gate        *gateFixture
	seats       *fakeFixerSeats
	deps        Deps
	clock       time.Time
	remoteTip   string
	head        string
	ancestors   map[string]bool
	ancestorErr error
	headErr     error
	// reportWrites counts the calls of writeReport.
	reportWrites int
}

const (
	fixerTestRow   = "Parent-Align"
	fixerTestCap   = 2
	fixerTestLimit = 5 * time.Minute
)

func newFixerRunFixture(t *testing.T) *fixerRunFixture {
	t.Helper()
	fx := &fixerRunFixture{
		gate:      newGateFixture(t, "parent-align", "go test ./...", nil),
		seats:     &fakeFixerSeats{},
		clock:     gateMarkStart,
		remoteTip: "remote-1",
		head:      "head-1",
	}
	scratch := t.TempDir()
	stencilsDir := t.TempDir()
	stencilkit.SeedInto(t, stencilsDir)
	if err := os.MkdirAll(fx.gate.paths.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fx.gate.gate.now = func() time.Time { return fx.clock }
	fx.gate.gate.recorder = &failureRecorder{head: func() (string, error) { return "head-1", nil }}
	fx.gate.fake.writeLog = func(path string) {
		if err := os.WriteFile(path, []byte("FAIL\n"), 0o644); err != nil {
			t.Errorf("write verify log: %v", err)
		}
	}
	fx.deps = Deps{
		GateKey:            "parent-align",
		ScratchDir:         scratch,
		RecordsDir:         t.TempDir(),
		KeptDir:            filepath.Join(t.TempDir(), lymdirs.LymDirName, lymdirs.KeptDirName),
		StencilsDir:        stencilsDir,
		DecisionRecordPath: filepath.Join(scratch, "decision-record.md"),
		MergeRecordPath:    MergeRecordPath(scratch),
		TaskBranch:         "task-branch",
		ParentBranch:       "main",
		Slug:               "my-slug",
		Config:             Config{Fixer: "claude:opus", FixerTimeoutMin: int(fixerTestLimit / time.Minute)},
		Registry:           modelspec.Registry{},
		FixerSeats:         fx.seats,
		TaskRemoteTip:      func() (string, error) { return fx.remoteTip, nil },
		TaskHead:           func() (string, error) { return fx.head, fx.headErr },
		IsAncestor:         func(sha, ref string) (bool, error) { return fx.ancestors[sha+".."+ref], fx.ancestorErr },
	}
	fx.run = newFixerRun(fx.deps, fixerTestRow, fx.gate.gate)
	return fx
}

func (fx *fixerRunFixture) reportPath() string {
	return filepath.Join(fx.deps.ScratchDir, fixerTestRow+"-fixer-report.md")
}

// writeReport writes the fixer's report and gives it a modification time later than any earlier write's.
// A real turn's rewrite has one, so the copy step never mistakes a rewrite for an untouched report.
func (fx *fixerRunFixture) writeReport(t *testing.T, content string) {
	t.Helper()
	if err := os.WriteFile(fx.reportPath(), []byte(content), 0o644); err != nil {
		t.Fatalf("write fixer report: %v", err)
	}
	fx.reportWrites++
	stamp := gateMarkStart.Add(time.Duration(fx.reportWrites) * time.Second)
	if err := os.Chtimes(fx.reportPath(), stamp, stamp); err != nil {
		t.Fatalf("stamp fixer report: %v", err)
	}
}

// keptNames returns the names of the files in the landing fixer subdirectory of the fixture's kept directory, sorted.
func (fx *fixerRunFixture) keptNames(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(fx.deps.KeptDir, lymdirs.KeptLandingFixerDirName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("read the landing fixer directory: %v", err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func (fx *fixerRunFixture) execute(t *testing.T, rec FixerAttempts) (fixerOutcome, FixerAttempts, error) {
	t.Helper()
	return fx.run.run(context.Background(), FixerModeParentAlign, rec, fixerTestCap, [2]string{"aligned", "merged"})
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
		name         string
		start        FixerAttempts
		setup        func(t *testing.T, fx *fixerRunFixture)
		wantEnd      fixerEnd
		wantSpent    int
		wantTurns    int
		wantFindings []string
		wantReason   []string
		avoidReason  []string
		// wantKept is the names the landing fixer subdirectory of the kept directory holds after the run.
		wantKept []string
		// keepRunDir has the session report a run directory that exists, which the reason must then name;
		// otherwise the reported run directory is absent and the reason must not name one.
		keepRunDir bool
	}{
		{
			name: "fixed over a passing gate with an unmoved remote tip",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.seats.turns = []func(){func() { fx.writeReport(t, fixedReport) }}
			},
			wantEnd: fixerEndFixed, wantSpent: 1, wantTurns: 1,
		},
		{
			name: "escalate spends no attempt",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.seats.turns = []func(){func() { fx.writeReport(t, escalateReport) }}
			},
			wantEnd: fixerEndEscalate, wantSpent: 0, wantTurns: 1,
			wantReason:  []string{LandingStopPrefix, "settle the conflict on the task branch", "decision D3", "`lym loom resume`"},
			avoidReason: []string{"`lym loom decision add`"},
		},
		{
			name: "a failing gate re-prompts, and the last turn's failure is spent",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.gate.fake.result = failing
				report := func() { fx.writeReport(t, fixedReport) }
				fx.seats.turns = []func(){report, report}
			},
			wantEnd: fixerEndSpent, wantSpent: fixerTestCap, wantTurns: 2,
			wantReason: []string{LandingStopPrefix, "verify-", "`lym loom resume`"},
			wantKept:   []string{"Parent-Align-e1-fixer-1.md", "Parent-Align-e1-fixer-2.md"},
		},
		{
			name: "a spent end names the last verify's log, not a failure record the gate could not rewrite, and says the call ran no test",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.gate.fake.result = failing
				fx.run.gate.tiers = func(string) ([]int, error) {
					return nil, errors.New(`config key "gate.gates.code-burler-fix": scope "own"`)
				}
				stale := verifytree.LandingFailure{Kind: verifytree.FailureKind("parent-align"), LogPath: "/stale/verify-13.log"}
				if err := verifytree.WriteLandingFailure(fx.gate.paths, stale); err != nil {
					t.Fatal(err)
				}
				report := func() { fx.writeReport(t, fixedReport) }
				fx.seats.turns = []func(){report, report}
			},
			wantEnd: fixerEndSpent, wantSpent: fixerTestCap, wantTurns: 2,
			wantReason:  []string{LandingStopPrefix, "failed before it ran any test; log: ", "verify-2.log; way forward: read the log for why the gate call ran no test"},
			avoidReason: []string{"verify-13.log", "fix the failure on the task branch"},
		},
		{
			name: "a spent end whose log holds only a failure report keeps the fix-on-the-task-branch way forward",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.gate.fake.result = failing
				fx.gate.fake.writeLog = func(path string) {
					report := gateslot.FailureReportHeader + "\nlint comments (exit 1), log /runs/a.log:\n    a.go:3: bad comment\n"
					if err := os.WriteFile(path, []byte(report), 0o644); err != nil {
						t.Errorf("write verify log: %v", err)
					}
				}
				report := func() { fx.writeReport(t, fixedReport) }
				fx.seats.turns = []func(){report, report}
			},
			wantEnd: fixerEndSpent, wantSpent: fixerTestCap, wantTurns: 2,
			wantReason:  []string{LandingStopPrefix, "the landing gate still fails; log: ", "way forward: fix the failure on the task branch"},
			avoidReason: []string{"ran no test", "ran any test"},
		},
		{
			name:  "a resumed record with one turn left runs exactly one turn",
			start: FixerAttempts{Entry: 1, Spent: fixerTestCap - 1},
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.gate.fake.result = failing
				fx.seats.turns = []func(){func() { fx.writeReport(t, fixedReport) }, func() { fx.writeReport(t, fixedReport) }}
			},
			wantEnd: fixerEndSpent, wantSpent: fixerTestCap, wantTurns: 1,
		},
		{
			name: "a session that outruns its bound without returning to the gate is the timeout end, its turn spent",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.seats.sessionTimeout = true
			},
			wantEnd: fixerEndTimeout, wantSpent: 1,
			wantReason: []string{LandingStopPrefix, "session: " + fakeFixerSession + ", run dir ", "`lym loom resume`"},
			keepRunDir: true,
		},
		{
			name: "a session with no session id and no surviving run dir is named as none recorded",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.seats.sessionTimeout = true
				fx.seats.omitSessionID = true
			},
			wantEnd: fixerEndTimeout, wantSpent: 1,
			wantReason: []string{"session: none recorded;"},
		},
		{
			name: "a session with no engine is named by its session id alone",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.seats.sessionTimeout = true
				fx.seats.omitEngine = true
			},
			wantEnd: fixerEndTimeout, wantSpent: 1,
			wantReason: []string{"session: session " + fakeFixerSessionID + ";"},
		},
		{
			name: "a later turn that hangs after a failing gate is the timeout end, not fixed",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.gate.fake.result = failing
				fx.seats.turns = []func(){func() { fx.writeReport(t, fixedReport) }}
				fx.seats.hangAfter = 1
				fx.seats.hangOutcome = shuttleengine.OutcomeTimeout
			},
			wantEnd: fixerEndTimeout, wantSpent: fixerTestCap, wantTurns: 2,
			wantReason: []string{LandingStopPrefix, fakeFixerSession, "`lym loom resume`"},
		},
		{
			name: "a later turn that dies after a failing gate is the no-report end, not fixed",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.gate.fake.result = failing
				fx.seats.turns = []func(){func() { fx.writeReport(t, fixedReport) }}
				fx.seats.hangAfter = 1
				fx.seats.hangOutcome = shuttleengine.OutcomeDone
			},
			wantEnd: fixerEndNoReport, wantSpent: fixerTestCap, wantTurns: 2,
			wantReason: []string{LandingStopPrefix, fakeFixerSession, "`lym loom resume`"},
		},
		{
			name: "a turn that returns past fixer_timeout_min is the timeout end",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.seats.turns = []func(){func() {
					fx.writeReport(t, fixedReport)
					fx.clock = fx.clock.Add(fixerTestLimit + time.Second)
				}}
			},
			wantEnd: fixerEndTimeout, wantSpent: 1, wantTurns: 1,
		},
		{
			name: "a stale report is archived, so a turn that writes none is the no-report end",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.writeReport(t, fixedReport)
			},
			wantEnd: fixerEndNoReport, wantSpent: 1, wantTurns: 1,
			wantReason: []string{LandingStopPrefix, fakeFixerSession, "`lym loom resume`"},
		},
		{
			name: "an unparseable report is the no-report end",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.seats.turns = []func(){func() { fx.writeReport(t, "no verdict here\n") }}
			},
			wantEnd: fixerEndNoReport, wantSpent: 1, wantTurns: 1,
		},
		{
			name: "a dirty tree with a turn left re-prompts naming the paths, and a clean next turn is fixed",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.gate.fake.dirtyAt(0, ".scratch-task.txt")
				report := func() { fx.writeReport(t, fixedReport) }
				fx.seats.turns = []func(){report, report}
			},
			wantEnd: fixerEndFixed, wantSpent: fixerTestCap, wantTurns: 2,
			wantFindings: []string{".scratch-task.txt", "delete the rest"},
		},
		{
			name:  "a dirty tree after the last turn left is the dirty end",
			start: FixerAttempts{Entry: 1, Spent: fixerTestCap - 1},
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.gate.fake.dirtyAt(0, "a.go")
				fx.seats.turns = []func(){func() { fx.writeReport(t, fixedReport) }}
			},
			wantEnd: fixerEndDirty, wantSpent: fixerTestCap, wantTurns: 1,
			wantReason:  []string{LandingStopPrefix, "after its last turn: a.go;", fakeFixerSession, "commit or remove them on the task branch", "`lym loom resume`"},
			avoidReason: []string{"without a usable turn"},
		},
		{
			name: "a gate whose runner crashed after a turn is the unjudged end, never re-prompted",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.gate.fake.result = verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 134, RunnerCrash: true, Detail: "gate test runner crashed with no failing test: tier1 (exit 134, SIGABRT)"}
				report := func() { fx.writeReport(t, fixedReport) }
				fx.seats.turns = []func(){report, report}
			},
			wantEnd: fixerEndGateHalt, wantSpent: 1, wantTurns: 1,
			wantReason: []string{LandingStopPrefix, "test runner crashed", "tier1 (exit 134, SIGABRT)", "`lym loom resume`"},
		},
		{
			name: "a gate whose only failures are over their time budget after a turn is the gate-halt end, never re-prompted",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.gate.fake.result = verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1, BudgetFindings: "example.com/m/slow"}
				report := func() { fx.writeReport(t, fixedReport) }
				fx.seats.turns = []func(){report, report}
			},
			wantEnd: fixerEndGateHalt, wantSpent: 1, wantTurns: 1,
			wantReason: []string{LandingStopPrefix, "over their time budget: example.com/m/slow", "cut each named package's tests"},
		},
		{
			name: "a remote tip that moved during the session to a commit the task head lacks is the pushed end",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.seats.turns = []func(){func() {
					fx.writeReport(t, fixedReport)
					fx.head = "f1"
					fx.remoteTip = "remote-2"
				}}
			},
			wantEnd: fixerEndPushed, wantSpent: 1, wantTurns: 1,
			wantReason: []string{
				LandingStopPrefix,
				"the remote ref origin/task-branch moved during the fixer session of Parent-Align to remote-2",
				"the task head f1 lacks after the session",
				fakeFixerSession,
				"check the commits f1..remote-2 are the task's",
				"`lym loom resume`",
			},
			avoidReason: []string{"pushed"},
		},
		{
			name: "a remote tip that moved during the session to the fixer's own commit is no push",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.ancestors = map[string]bool{"f1..f1": true}
				fx.seats.turns = []func(){func() {
					fx.writeReport(t, fixedReport)
					fx.head = "f1"
					fx.remoteTip = "f1"
				}}
			},
			wantEnd: fixerEndFixed, wantSpent: 1, wantTurns: 1,
		},
		{
			name: "a remote tip that moved during the session to the start head under the fixer's commit is no push",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.ancestors = map[string]bool{"head-1..f1": true}
				fx.seats.turns = []func(){func() {
					fx.writeReport(t, fixedReport)
					fx.head = "f1"
					fx.remoteTip = "head-1"
				}}
			},
			wantEnd: fixerEndFixed, wantSpent: 1, wantTurns: 1,
		},
		{
			name: "a remote tip that moved back to an ancestor of the start head is no push",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.ancestors = map[string]bool{"older..head-1": true}
				fx.seats.turns = []func(){func() {
					fx.writeReport(t, fixedReport)
					fx.remoteTip = "older"
				}}
			},
			wantEnd: fixerEndFixed, wantSpent: 1, wantTurns: 1,
		},
		{
			name: "a remote ref deleted during the session is the pushed end",
			setup: func(t *testing.T, fx *fixerRunFixture) {
				fx.seats.turns = []func(){func() {
					fx.writeReport(t, fixedReport)
					fx.remoteTip = ""
				}}
			},
			wantEnd: fixerEndPushed, wantSpent: 1, wantTurns: 1,
			wantReason: []string{LandingStopPrefix, "the remote ref origin/task-branch was deleted during the fixer session of Parent-Align", fakeFixerSession, "`lym loom resume`"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFixerRunFixture(t)
			start := tt.start
			if start.Entry == 0 {
				start = FixerAttempts{Entry: 1}
			}
			if tt.keepRunDir {
				fx.seats.runDir = t.TempDir()
			}
			tt.setup(t, fx)

			outcome, rec, err := fx.execute(t, start)
			if err != nil {
				t.Fatalf("run() error = %v; want nil", err)
			}
			if outcome.end != tt.wantEnd {
				t.Errorf("run() end = %q; want %q", outcome.end, tt.wantEnd)
			}
			if rec.Spent != tt.wantSpent {
				t.Errorf("run() record Spent = %d; want %d", rec.Spent, tt.wantSpent)
			}
			onDisk, err := ReadFixerAttempts(FixerAttemptsPath(fx.deps.RecordsDir, fixerTestRow), start.Entry)
			if err != nil || !reflect.DeepEqual(onDisk, rec) {
				t.Errorf("attempt record on disk = %+v, %v; want the returned %+v", onDisk, err, rec)
			}
			if tt.wantTurns != 0 && fx.seats.turnsRun != tt.wantTurns {
				t.Errorf("turns run = %d; want %d", fx.seats.turnsRun, tt.wantTurns)
			}
			if outcome.reportPath != fx.reportPath() {
				t.Errorf("run() report path = %q; want %q", outcome.reportPath, fx.reportPath())
			}
			if tt.wantKept != nil {
				if got := fx.keptNames(t); !reflect.DeepEqual(got, tt.wantKept) {
					t.Errorf("kept landing reports = %v; want %v", got, tt.wantKept)
				}
			}
			for _, want := range tt.wantFindings {
				if found := strings.Join(fx.seats.findings, "\n"); !strings.Contains(found, want) {
					t.Errorf("re-prompt findings = %q; want them to contain %q", found, want)
				}
			}
			reason := outcome.haltReason(fixerTestRow, false)
			judged := outcome.haltReason(fixerTestRow, true)
			if tt.wantEnd == fixerEndFixed {
				if reason != "" || judged != "" {
					t.Errorf("haltReason() = %q, %q for a fixed run; want none", reason, judged)
				}
				return
			}
			if named := strings.Contains(reason, "run dir "+fx.seats.runDir); tt.keepRunDir != named {
				t.Errorf("haltReason() = %q; naming the run dir %q = %v; want %v", reason, fx.seats.runDir, named, tt.keepRunDir)
			}
			if !tt.keepRunDir && strings.Contains(reason, fakeFixerRunDir) {
				t.Errorf("haltReason() = %q; want it to omit the removed run dir %q", reason, fakeFixerRunDir)
			}
			for _, avoid := range tt.avoidReason {
				if strings.Contains(reason, avoid) {
					t.Errorf("haltReason() = %q; want it to omit %q", reason, avoid)
				}
			}
			if tt.wantEnd != fixerEndEscalate {
				if judged != reason {
					t.Errorf("haltReason(judged first) = %q; want the unjudged reason %q", judged, reason)
				}
			} else {
				if !strings.HasPrefix(judged, EscalateStopPrefix) {
					t.Errorf("haltReason(judged first) = %q; want the prefix %q", judged, EscalateStopPrefix)
				}
				for _, want := range []string{outcome.reportPath, fixerTestRow, "decision D3", "`lym loom decision add`", "`lym loom resume`", "`lym loom decision rule --by parent`"} {
					if !strings.Contains(judged, want) {
						t.Errorf("haltReason(judged first) = %q; want it to contain %q", judged, want)
					}
				}
			}
			for _, want := range tt.wantReason {
				if !strings.Contains(reason, want) {
					t.Errorf("haltReason() = %q; want it to contain %q", reason, want)
				}
			}
			if !strings.HasPrefix(reason, LandingStopPrefix) || !strings.Contains(reason, "way forward: ") {
				t.Errorf("haltReason() = %q; want the prefix %q and a way forward", reason, LandingStopPrefix)
			}
		})
	}

	t.Run("a given-back turn and a removed attempt record never renumber or overwrite a kept report", func(t *testing.T) {
		t.Parallel()
		fx := newFixerRunFixture(t)
		second := fixedReport + "- c2 second run\n"
		third := fixedReport + "- c3 third run\n"
		for _, content := range []string{escalateReport, second, third} {
			fx.seats.turns = []func(){func() { fx.writeReport(t, content) }}
			if content == second {
				if err := RemoveFixerAttempts(FixerAttemptsPath(fx.deps.RecordsDir, fixerTestRow)); err != nil {
					t.Fatalf("RemoveFixerAttempts() error = %v; want nil", err)
				}
			}
			if _, _, err := fx.execute(t, FixerAttempts{Entry: 1}); err != nil {
				t.Fatalf("run() error = %v; want nil", err)
			}
		}

		want := map[string]string{
			"Parent-Align-e1-fixer-1.md": escalateReport,
			"Parent-Align-e1-fixer-2.md": second,
			"Parent-Align-e1-fixer-3.md": third,
		}
		if got := fx.keptNames(t); len(got) != len(want) {
			t.Errorf("kept landing reports = %v; want the names %v", got, want)
		}
		for name, content := range want {
			got, err := os.ReadFile(filepath.Join(fx.deps.KeptDir, lymdirs.KeptLandingFixerDirName, name))
			if err != nil || string(got) != content {
				t.Errorf("kept report %s = %q, %v; want %q", name, got, err, content)
			}
		}
	})

	t.Run("the table's gate holds the turns left and its timeout bounds all of them", func(t *testing.T) {
		t.Parallel()
		fx := newFixerRunFixture(t)
		fx.seats.turns = []func(){func() { fx.writeReport(t, fixedReport) }}

		if _, _, err := fx.execute(t, FixerAttempts{Entry: 1, Spent: 1}); err != nil {
			t.Fatalf("run() error = %v; want nil", err)
		}
		table := fx.seats.tables[0]
		if table.Gate[0].Name != "landing" || table.Gate[0].Attempts != 1 {
			t.Errorf("gate entry = %q with %d attempts; want landing with 1", table.Gate[0].Name, table.Gate[0].Attempts)
		}
		if table.Timeout != fixerTestLimit {
			t.Errorf("table timeout = %v; want %v for the one turn left", table.Timeout, fixerTestLimit)
		}
		if table.Values["aligned_tip"] != "aligned" || table.Values["merged_tip"] != "merged" {
			t.Errorf("table tips = %q, %q; want aligned, merged", table.Values["aligned_tip"], table.Values["merged_tip"])
		}
	})

	t.Run("a failing ancestry query over a moved remote tip is returned as an error", func(t *testing.T) {
		t.Parallel()
		fx := newFixerRunFixture(t)
		fx.ancestorErr = errors.New("ancestry query broke")
		fx.seats.turns = []func(){func() {
			fx.writeReport(t, fixedReport)
			fx.remoteTip = "remote-2"
		}}

		_, _, err := fx.execute(t, FixerAttempts{Entry: 1})
		if !errors.Is(err, fx.ancestorErr) || !strings.Contains(err.Error(), "whether the task head holds") {
			t.Errorf("run() error = %v; want it to wrap %v and say what the query tested", err, fx.ancestorErr)
		}
	})

	t.Run("a failing task head read over a moved remote tip is returned as an error", func(t *testing.T) {
		t.Parallel()
		fx := newFixerRunFixture(t)
		fx.headErr = errors.New("head read broke")
		fx.seats.turns = []func(){func() {
			fx.writeReport(t, fixedReport)
			fx.remoteTip = "remote-2"
		}}

		_, rec, err := fx.execute(t, FixerAttempts{Entry: 1})
		if !errors.Is(err, fx.headErr) || !strings.Contains(err.Error(), "read the task head") {
			t.Errorf("run() error = %v; want it to wrap %v and say the task head read failed", err, fx.headErr)
		}
		if rec.Spent != 1 {
			t.Errorf("run() record Spent = %d; want the turn kept spent", rec.Spent)
		}
		onDisk, readErr := ReadFixerAttempts(FixerAttemptsPath(fx.deps.RecordsDir, fixerTestRow), 1)
		if readErr != nil || !reflect.DeepEqual(onDisk, rec) {
			t.Errorf("attempt record on disk = %+v, %v; want the returned %+v", onDisk, readErr, rec)
		}
	})

	t.Run("a failed start leaves the record as it was and returns a transient error", func(t *testing.T) {
		t.Parallel()
		fx := newFixerRunFixture(t)
		fx.seats.startErr = fmt.Errorf("seat chair: %w", shuttleengine.ErrNotStarted)
		start := FixerAttempts{Entry: 1, Spent: 1, Baseline: "b0"}

		outcome, rec, err := fx.execute(t, start)
		if err == nil || shedengine.TransientOf(err) != shedengine.TransientAgentStart {
			t.Fatalf("run() error = %v; want one the transient mark classifies as %q", err, shedengine.TransientAgentStart)
		}
		if !reflect.DeepEqual(rec, start) || !reflect.DeepEqual(outcome, fixerOutcome{}) {
			t.Errorf("run() = %+v, %+v; want the record as it was and no outcome", outcome, rec)
		}
		onDisk, readErr := ReadFixerAttempts(FixerAttemptsPath(fx.deps.RecordsDir, fixerTestRow), 1)
		if readErr != nil || !reflect.DeepEqual(onDisk, start) {
			t.Errorf("attempt record on disk = %+v, %v; want %+v", onDisk, readErr, start)
		}
	})

	t.Run("a start that ended on the setup screen leaves the record as it was and returns an unmarked error", func(t *testing.T) {
		t.Parallel()
		fx := newFixerRunFixture(t)
		fx.seats.startErr = fmt.Errorf("seat chair: %w", errors.Join(shuttleengine.ErrNotStarted, shuttleengine.ErrSetupScreen))
		start := FixerAttempts{Entry: 1, Spent: 1, Baseline: "b0"}

		_, rec, err := fx.execute(t, start)
		if !errors.Is(err, shuttleengine.ErrSetupScreen) || shedengine.TransientOf(err) != "" {
			t.Fatalf("run() error = %v; want an unmarked error matching ErrSetupScreen", err)
		}
		if !reflect.DeepEqual(rec, start) {
			t.Errorf("run() record = %+v; want it as it was, %+v", rec, start)
		}
	})

	t.Run("an error that is no failed start keeps the turn spent", func(t *testing.T) {
		t.Parallel()
		fx := newFixerRunFixture(t)
		fx.seats.startErr = errors.New("seat engine broke")

		_, rec, err := fx.execute(t, FixerAttempts{Entry: 1})
		if err == nil || shedengine.TransientOf(err) != "" {
			t.Fatalf("run() error = %v; want an unmarked error", err)
		}
		if rec.Spent != 1 {
			t.Errorf("run() record Spent = %d; want the turn kept spent", rec.Spent)
		}
	})
}
