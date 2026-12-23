// finalize_gate_test.go drives Finalize's landing gate and its finalize-mode merge fixer.
// It runs over the gate fixture, a fake seat runner, a fake parent merger and fake line-change reads.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// finalizeGateFixture holds a Finalize wired to the gate fixture, a fake seat runner and fake line-change reads.
type finalizeGateFixture struct {
	fz     *Finalize
	deps   Deps
	gate   *gateFixture
	seats  *fakeFixerSeats
	merger *recordingParentMerger
	// head is the task head, which each fixer turn that commits moves on.
	head string
	// entry is the row entry RowEntry answers.
	entry int
	// lineChange is what LineChange answers, and lineChangeCalls records each "from..to".
	lineChange      fabriclayout.LineChange
	lineChangeCalls []string
}

func newFinalizeGateFixture(t *testing.T) *finalizeGateFixture {
	t.Helper()
	deps := newTestDeps(t)
	stencilkit.SeedInto(t, deps.StencilsDir)
	fx := &finalizeGateFixture{
		gate:   newGateFixture(t, "finalize", "go test ./...", nil),
		seats:  &fakeFixerSeats{},
		merger: &recordingParentMerger{results: []mergeCallResult{{result: fabriclayout.MergeResult{Committed: true}}}},
		head:   "t2",
		entry:  1,
	}
	deps.Slug = "me"
	deps.KeptDir = filepath.Join(t.TempDir(), lymdirs.LymDirName, lymdirs.KeptDirName)
	deps.Config.Fixer = "claude:opus"
	deps.Config.FixerTimeoutMin = 5
	deps.Config.FinalizeFixAttempts = 2
	deps.Config.FinalizeFixMaxLines = 50
	deps.Config.FinalizeFixReviewRounds = 2
	deps.Registry = modelspec.Registry{}
	deps.FixerSeats = fx.seats
	deps.DecisionRecordPath = filepath.Join(deps.ScratchDir, "decision-record.md")
	deps.TaskRemoteTip = func() (string, error) { return "remote-1", nil }
	deps.IsTestFile = func(path string) bool { return strings.HasSuffix(path, "_test.go") }
	deps.RowEntry = func(string) (int, error) { return fx.entry, nil }
	deps.TaskHead = func() (string, error) { return fx.head, nil }
	deps.LineChange = func(from, to string) (fabriclayout.LineChange, error) {
		fx.lineChangeCalls = append(fx.lineChangeCalls, from+".."+to)
		return fx.lineChange, nil
	}
	if err := os.MkdirAll(fx.gate.paths.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeVerifyLog(t, fx.gate, gateslot.TierSummaryLine(gateslot.RunRecord{Tier: 0, ScopeForm: "all", Discovered: 1, Failed: 1, ExitCode: 1}, "/runs/a.log")+"\n")
	fx.gate.gate.recorder = &failureRecorder{head: deps.TaskHead}
	fx.deps = deps
	fx.fz = assembleFinalize(deps, &recordingResolver{result: resolved(false)}, fx.gate.gate)
	fx.fz.parentOpener = func() (parentMerger, error) { return fx.merger, nil }
	return fx
}

func (fx *finalizeGateFixture) call(t *testing.T) (shedengine.Outcome, shedengine.OutputPointer) {
	t.Helper()
	outcome, ptr, err := fx.fz.Call(context.Background())
	if err != nil {
		t.Fatalf("Call() error = %v", err)
	}
	return outcome, ptr
}

// reportPath returns the path of the report the fixer session writes for Finalize.
func (fx *finalizeGateFixture) reportPath() string {
	return filepath.Join(fx.deps.ScratchDir, finalizeName+"-fixer-report.md")
}

// turn scripts a fixer turn that writes content as its report.
// The turn also moves the task head to head, as a turn that commits does.
func (fx *finalizeGateFixture) turn(t *testing.T, content, head string) func() {
	t.Helper()
	return func() {
		if err := os.WriteFile(fx.reportPath(), []byte(content), 0o644); err != nil {
			t.Errorf("write fixer report: %v", err)
		}
		fx.head = head
	}
}

// reviewPath returns the path of the report the fix review session writes for Finalize.
func (fx *finalizeGateFixture) reviewPath() string {
	return filepath.Join(fx.deps.ScratchDir, finalizeName+"-fix-review.md")
}

// review scripts a fix review turn that writes content as its report.
func (fx *finalizeGateFixture) review(t *testing.T, content string) func() {
	t.Helper()
	return func() {
		if err := os.WriteFile(fx.reviewPath(), []byte(content), 0o644); err != nil {
			t.Errorf("write fix review report: %v", err)
		}
	}
}

const (
	approvedReview = "verdict: approved\n\n## Findings\n"
	rejectedReview = "verdict: rejected\n\n## Findings\n- f1 loosens the assertion in a_test.go\n"
)

// requireHalt asserts the call ended in a halting Stuck that names a landing-halt kind.
// Its reason opens with LandingStopPrefix and holds every fragment, and requireHalt returns the reason.
func requireHalt(t *testing.T, outcome shedengine.Outcome, ptr shedengine.OutputPointer, fragments ...string) string {
	t.Helper()
	if outcome != shedengine.Stuck || !ptr.Halt || !strings.HasPrefix(ptr.Reason, LandingStopPrefix) || ptr.HaltKind == "" {
		t.Fatalf("Call() = %q, %+v; want a halting Stuck opening with %q and naming its halt kind", outcome, ptr, LandingStopPrefix)
	}
	for _, want := range fragments {
		if !strings.Contains(ptr.Reason, want) {
			t.Errorf("reason = %q; want it to contain %q", ptr.Reason, want)
		}
	}
	return ptr.Reason
}

// requireEscalateHalt asserts the call ended in a halting Stuck.
// Its reason opens with EscalateStopPrefix and holds every fragment, and it asserts no hand-back for the orch.
func requireEscalateHalt(t *testing.T, outcome shedengine.Outcome, ptr shedengine.OutputPointer, producer string, fragments ...string) {
	t.Helper()
	if outcome != shedengine.Stuck || !ptr.Halt || !strings.HasPrefix(ptr.Reason, EscalateStopPrefix) {
		t.Fatalf("Call() = %q, %+v; want a halting Stuck opening with %q", outcome, ptr, EscalateStopPrefix)
	}
	for _, want := range fragments {
		if !strings.Contains(ptr.Reason, want) {
			t.Errorf("reason = %q; want it to contain %q", ptr.Reason, want)
		}
	}
	if HandsBack(producer, ptr.Reason) || !EscalateHalt(producer, ptr.Reason) {
		t.Errorf("HandsBack(%q) = %v, EscalateHalt = %v for %q; want false and true", producer, HandsBack(producer, ptr.Reason), EscalateHalt(producer, ptr.Reason), ptr.Reason)
	}
	if ptr.HaltKind != "" {
		t.Errorf("halt kind = %q; want none for an escalate the arbiter judges first", ptr.HaltKind)
	}
}

// scriptGate makes the n-th verify from now answer results[n], and every later one the last result.
func (fx *finalizeGateFixture) scriptGate(results ...verifytree.Result) {
	already := fx.gate.fake.verifyCalls
	fx.gate.fake.onVerify = func() {
		fx.gate.fake.result = results[min(fx.gate.fake.verifyCalls-already-1, len(results)-1)]
	}
}

// seed writes rec as the entry's attempt record.
func (fx *finalizeGateFixture) seed(t *testing.T, rec FixerAttempts) {
	t.Helper()
	if err := WriteFixerAttempts(FixerAttemptsPath(fx.deps.RecordsDir, finalizeName), rec); err != nil {
		t.Fatal(err)
	}
}

// attempts returns the attempt record for the fixture's entry and whether the file exists.
func (fx *finalizeGateFixture) attempts(t *testing.T) (FixerAttempts, bool) {
	t.Helper()
	path := FixerAttemptsPath(fx.deps.RecordsDir, finalizeName)
	if _, err := os.Stat(path); err != nil {
		return FixerAttempts{}, false
	}
	rec, err := ReadFixerAttempts(path, fx.entry)
	if err != nil {
		t.Fatalf("ReadFixerAttempts() error = %v", err)
	}
	return rec, true
}

// requireHaltNoLanding asserts that the call halted for the orch with a reason holding every fragment.
// It also asserts that the call never rerouted and that no parent-side merge ran.
func (fx *finalizeGateFixture) requireHaltNoLanding(t *testing.T, outcome shedengine.Outcome, ptr shedengine.OutputPointer, fragments ...string) {
	t.Helper()
	requireHalt(t, outcome, ptr, fragments...)
	if ptr.Reroute {
		t.Errorf("OutputPointer.Reroute = true; want Finalize never to reroute")
	}
	if len(fx.merger.calls) != 0 {
		t.Errorf("parent-side merges = %d; want none after a halt", len(fx.merger.calls))
	}
}

// reviewsInTurn scripts successive fix review sessions.
// The n-th session's first turn writes contents[n], and every later session writes the last content.
func (fx *finalizeGateFixture) reviewsInTurn(t *testing.T, contents ...string) func() {
	t.Helper()
	sessions := 0
	return func() {
		fx.review(t, contents[min(sessions, len(contents)-1)])()
		sessions++
	}
}

// sessionRoles lists the role prefix of every session the fake seat runner ran, in order.
func (fx *finalizeGateFixture) sessionRoles() string {
	roles := make([]string, 0, len(fx.seats.tables))
	for _, table := range fx.seats.tables {
		roles = append(roles, table.RolePrefix)
	}
	return strings.Join(roles, ",")
}

// stopAfterMerge makes the landing end in an error after its parent-side merge.
// The error keeps the record a Done would remove.
func (fx *finalizeGateFixture) stopAfterMerge() {
	fx.fz.deps.OwnedElsewhere = func() (string, string, bool, error) {
		return "", "", false, errors.New("owner unreadable")
	}
}

// requireLanded asserts that the call ended Done after one parent-side merge.
// It also asserts that the entry's attempt record and the landing failure record are gone.
func (fx *finalizeGateFixture) requireLanded(t *testing.T, outcome shedengine.Outcome, ptr shedengine.OutputPointer) {
	t.Helper()
	if outcome != shedengine.Done || len(fx.merger.calls) != 1 {
		t.Fatalf("Call() = %q, %+v with %d parent-side merge(s); want Done after one", outcome, ptr, len(fx.merger.calls))
	}
	if _, found := fx.attempts(t); found {
		t.Error("the attempt record outlived a Done")
	}
	if _, found, _ := verifytree.ReadLandingFailure(fx.gate.paths); found {
		t.Error("the landing failure record outlived a passing gate")
	}
}

// countingResolver counts the merges of the parent and answers each as merged.
type countingResolver struct {
	calls int
	// onMerge, when set, runs per merge with its 1-based number and reports whether the task already held the parent's tip.
	onMerge func(call int) (alreadyUpToDate bool)
}

func (r *countingResolver) Resolve(context.Context, string, string) (mergeresolve.Result, error) {
	r.calls++
	return resolved(r.onMerge != nil && r.onMerge(r.calls)), nil
}

// TestFinalize_WaitsForItsBatchOnAFirstPassOnly pins when Finalize runs the batch wait.
// A first pass waits once the run has its queue entry and before it lands.
// A run coming back from its fixer does not wait.
func TestFinalize_WaitsForItsBatchOnAFirstPassOnly(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		name          string
		fromFixer     bool
		wantSleptSome bool
	}{
		{name: "a first pass waits", wantSleptSome: true},
		{name: "a pass back from a fixer does not", fromFixer: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFinalizeGateFixture(t)
			queue := &landingqueue.Store{Dir: t.TempDir(), Branch: "main", Alive: func(int, string) bool { return true }}
			fx.fz.deps.Queue = queue
			fx.fz.deps.MemberDeps = func(string) (Deps, error) { return Deps{}, nil }
			fx.fz.deps.RecordsHead = func() (string, error) { return "records-head", nil }
			fx.fz.deps.Config.BatchMax, fx.fz.deps.Config.BatchWaitMin = 3, 10
			sleeps := 0
			now := gatherEpoch
			fx.fz.deps.Gather = GatherDeps{
				Runs: func() ([]GatherRun, error) {
					return []GatherRun{{Slug: "sib", ParentBranch: "main", Rows: gatherRows, Current: "Describe", Running: true}}, nil
				},
				Now: func() time.Time { return now },
				Sleep: func(_ context.Context, d time.Duration) error {
					sleeps++
					now = now.Add(d)
					if _, found, err := queue.Read("me"); err != nil || !found || len(fx.merger.calls) != 0 {
						t.Errorf("at a sleep: entry found %t, %v, parent-side merges %d; want an entry and no merge yet", found, err, len(fx.merger.calls))
					}
					return nil
				},
			}
			if tt.fromFixer {
				fx.seed(t, FixerAttempts{Entry: fx.entry, Baseline: "t0", Judged: fx.head})
			}

			outcome, ptr := fx.call(t)

			fx.requireLanded(t, outcome, ptr)
			if (sleeps > 0) != tt.wantSleptSome {
				t.Errorf("sleeps = %d; want some: %t", sleeps, tt.wantSleptSome)
			}
		})
	}
}

// TestFinalize_FlakyGateFailureLands pins that a gate failure which does not repeat on a rerun lands with no fixer.
// It also pins that the landing commit lists the failure as flaky.
func TestFinalize_FlakyGateFailureLands(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fx := newFinalizeGateFixture(t)
	writeVerifyLog(t, fx.gate, failureReport("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestA:", "    a_test.go:3: got 1; want 2"))
	fx.scriptGate(verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1}, verifytree.Result{Status: verifytree.StatusPassed})

	outcome, ptr := fx.call(t)

	fx.requireLanded(t, outcome, ptr)
	if roles := fx.sessionRoles(); roles != "" {
		t.Errorf("sessions = %q; want no fixer after a failure its rerun did not repeat", roles)
	}
	if fx.gate.fake.verifyCalls != 2 {
		t.Errorf("verify calls = %d; want the gate and its one rerun", fx.gate.fake.verifyCalls)
	}
	message := fx.merger.calls[0].opts.Message
	if !strings.Contains(message, flakyHeading+"\n") || !strings.Contains(message, "\n- `tier0 example.com/m/a TestA`") {
		t.Errorf("landing message = %q; want the flaky section naming the failure", message)
	}
}

// TestNewFinalize_WiresTheGateFlakyPassesIntoTheLandingTexts pins NewFinalize's wiring of its gate's flaky sink.
// A gate failure that passes when run once more then shows in the landing texts' flaky section.
func TestNewFinalize_WiresTheGateFlakyPassesIntoTheLandingTexts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	deps := newTestDeps(t)
	openFabric := func() (*fabricengine.Fabric, error) { return &fabricengine.Fabric{}, nil }
	deps.OpenFabric, deps.OpenParentFabric = openFabric, openFabric
	deps.Shuttle = &shedfake.MergeShuttle{}
	fz, err := NewFinalize(deps)
	if err != nil {
		t.Fatalf("NewFinalize() error = %v; want nil", err)
	}
	g := newGateFixture(t, "finalize", gateLandingCall, nil)
	writeVerifyLog(t, g, failureReport("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestA:", "    a_test.go:3: got 1; want 2"))
	results := []verifytree.Result{{Status: verifytree.StatusFailed, ExitCode: 1}, {Status: verifytree.StatusPassed}}
	g.fake.onVerify = func() { g.fake.result = results[min(g.fake.verifyCalls, len(results))-1] }
	fz.gate.command, fz.gate.paths, fz.gate.dirty, fz.gate.verify = g.gate.command, g.paths, g.fake.dirty, g.fake.verify

	reason, _, _, err := fz.gate.checkResult(context.Background(), finalizeName, "main")

	if reason != "" || err != nil {
		t.Fatalf("check() = (%q, %v); want a pass after the rerun", reason, err)
	}
	_, body, message := fz.landingTexts(summaryparser.Summary{Title: "A title", Body: "A body."}, "")
	for name, text := range map[string]string{"body": body, "message": message} {
		if !strings.Contains(text, flakyHeading+"\n") || !strings.Contains(text, "\n- `tier0 example.com/m/a TestA`") {
			t.Errorf("%s = %q; want the flaky section naming the failure", name, text)
		}
	}
}

// TestFinalize_LandingTextsListFlakyFailuresOnce pins the flaky section of the landing texts.
// Both the GitHub merge's body and the landing commit's message carry it.
// A failure two passes share is listed once.
func TestFinalize_LandingTextsListFlakyFailuresOnce(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fz := &Finalize{flaky: []flakyPass{
		{failures: []string{"tier0 Ns.Tests.A", "tier0 Ns.Tests.B"}},
		{failures: []string{"tier0 Ns.Tests.A"}},
	}}

	_, body, message := fz.landingTexts(summaryparser.Summary{Title: "A title", Body: "A body."}, "")

	for name, text := range map[string]string{"body": body, "message": message} {
		if !strings.Contains(text, flakyHeading+"\n") {
			t.Errorf("%s = %q; want the flaky section", name, text)
		}
		if got := strings.Count(text, "\n- `tier0 Ns.Tests.A`"); got != 1 {
			t.Errorf("%s lists tier0 Ns.Tests.A %d times; want once", name, got)
		}
		if !strings.Contains(text, "\n- `tier0 Ns.Tests.B`") {
			t.Errorf("%s = %q; want tier0 Ns.Tests.B listed", name, text)
		}
	}
}

// TestFinalize_GateAndFixer pins Finalize's landing gate and its finalize-mode fixer.
// It covers when the fixer spawns and how its attempts and its Baseline are kept across resumes.
// It also covers where a spent cap, an over-cap change and an escalate report lead.
func TestFinalize_GateAndFixer(t *testing.T) {
	tiergate.Require(t, 0)
	failing := verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1}
	passing := verifytree.Result{Status: verifytree.StatusPassed}
	small := fabriclayout.LineChange{Lines: 3, Paths: []string{"a/a.go"}}

	t.Run("a failing gate frees the parent lock for the fixer, and the run takes it again to merge and verify before it lands", func(t *testing.T) {
		tests := []struct {
			name  string
			gates []verifytree.Result
			// wantMerges is how many times the parent is merged into the task: per pass, once with no lock and once under it.
			wantMerges int
			// wantAttempts is the gate attempts each fixer session gets.
			wantAttempts []int
			// wantLineChanges are the ranges the fixer's change is measured over, which never span a merge of the parent.
			wantLineChanges string
		}{
			{
				name:            "a fix that verifies green after the second merge lands",
				gates:           []verifytree.Result{failing, passing},
				wantMerges:      4,
				wantAttempts:    []int{2},
				wantLineChanges: "t2..f1",
			},
			{
				name:            "a second failed verify spawns the fixer on the attempts left, measured from the merge",
				gates:           []verifytree.Result{failing, passing, failing, passing},
				wantMerges:      6,
				wantAttempts:    []int{2, 1},
				wantLineChanges: "t2..f1,f1..f2",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				g, store, _ := newGuardFixture(t)
				fx.fz.guard = g
				resolver := &countingResolver{}
				fx.fz.resolver = resolver
				fx.lineChange = small
				fx.scriptGate(tt.gates...)
				sessions := 0
				var heldDuringFix []bool
				fx.seats.turns = []func(){func() {
					_, found, err := store.Read("main")
					if err != nil {
						t.Errorf("read the lock record during the fixer's turn: %v", err)
					}
					heldDuringFix = append(heldDuringFix, found)
					sessions++
					fx.turn(t, fixedReport, fmt.Sprintf("f%d", sessions))()
				}}

				outcome, ptr := fx.call(t)

				fx.requireLanded(t, outcome, ptr)
				for i, held := range heldDuringFix {
					if held {
						t.Errorf("fixer session %d ran under the parent lock; want it freed", i+1)
					}
				}
				var attempts []int
				for _, table := range fx.seats.tables {
					attempts = append(attempts, table.Gate[0].Attempts)
				}
				if fmt.Sprint(attempts) != fmt.Sprint(tt.wantAttempts) {
					t.Errorf("fixer gate attempts = %v; want %v", attempts, tt.wantAttempts)
				}
				if resolver.calls != tt.wantMerges {
					t.Errorf("merges of the parent = %d; want %d", resolver.calls, tt.wantMerges)
				}
				if got := strings.Join(fx.lineChangeCalls, ","); got != tt.wantLineChanges {
					t.Errorf("LineChange calls = %q; want %q", got, tt.wantLineChanges)
				}
				if _, found, _ := store.Read("main"); found {
					t.Error("the parent lock outlived the landing")
				}
			})
		}
	})

	t.Run("a failing gate over a parent that has moved merges it and gates again before a fixer turn", func(t *testing.T) {
		tests := []struct {
			name  string
			gates []verifytree.Result
			// movesAt are the 1-based verifies during which the parent moves.
			movesAt []int
			// wantVerifies counts every gate of the call, the one after a fixer's turn among them.
			wantVerifies int
			wantSessions int
			wantTurns    int
			// lines is the size of each range the caps measure, over them past the fixture's cap of 50.
			lines int
			// wantReviewAt is the verify after which the one fix review runs, 0 for none.
			wantReviewAt int
		}{
			{name: "a failure the parent has fixed runs no fixer", gates: []verifytree.Result{failing, passing}, movesAt: []int{1}, wantVerifies: 2},
			{
				name:  "a parent that moves during every gate still leaves a real failure to the fixer",
				gates: []verifytree.Result{failing, failing, failing, passing}, movesAt: []int{1, 2, 3, 4},
				wantVerifies: 5, wantSessions: 1, wantTurns: 1, lines: 3,
			},
			{
				name:  "a parent that moved during the fixer's turn takes the place of its next turn",
				gates: []verifytree.Result{failing, failing, passing}, movesAt: []int{2},
				wantVerifies: 3, wantSessions: 1, wantTurns: 1, lines: 3,
			},
			{
				name:  "a change over the caps that left the gate failing is reviewed only once the merged parent passes",
				gates: []verifytree.Result{failing, failing, passing}, movesAt: []int{2},
				wantVerifies: 4, wantSessions: 2, wantTurns: 2, lines: 500, wantReviewAt: 3,
			},
			{
				name:  "two turns under the caps on either side of a merge are reviewed together",
				gates: []verifytree.Result{failing, failing, failing, passing}, movesAt: []int{2},
				wantVerifies: 5, wantSessions: 3, wantTurns: 3, lines: 30, wantReviewAt: 4,
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				g, _, _ := newGuardFixture(t)
				fx.fz.guard = g
				moves := 0
				fx.fz.deps.ReadParentTips = func(bool) (fabriclayout.ParentTips, error) {
					tip := fmt.Sprintf("p%d", moves)
					return fabriclayout.ParentTips{Local: tip, Upstream: tip, Relation: fabriclayout.ParentEqual}, nil
				}
				fx.lineChange = fabriclayout.LineChange{Lines: tt.lines, Paths: []string{"a/a.go"}}
				fx.scriptGate(tt.gates...)
				scripted := fx.gate.fake.onVerify
				fx.gate.fake.onVerify = func() {
					scripted()
					if slices.Contains(tt.movesAt, fx.gate.fake.verifyCalls) {
						moves++
					}
				}
				turns := 0
				fx.seats.turns = []func(){func() {
					turns++
					fx.turn(t, fixedReport, fmt.Sprintf("f%d", turns))()
				}}
				reviewedAt := 0
				fx.seats.reviewTurns = []func(){func() {
					reviewedAt = fx.gate.fake.verifyCalls
					fx.review(t, approvedReview)()
				}}

				outcome, ptr := fx.call(t)

				fx.requireLanded(t, outcome, ptr)
				if reviewedAt != tt.wantReviewAt {
					t.Errorf("fix review ran after verify %d; want %d, 0 being none", reviewedAt, tt.wantReviewAt)
				}
				if fx.gate.fake.verifyCalls != tt.wantVerifies {
					t.Errorf("verify calls = %d; want %d", fx.gate.fake.verifyCalls, tt.wantVerifies)
				}
				if len(fx.seats.tables) != tt.wantSessions || fx.seats.turnsRun != tt.wantTurns {
					t.Errorf("sessions = %d with %d turn(s); want %d with %d", len(fx.seats.tables), fx.seats.turnsRun, tt.wantSessions, tt.wantTurns)
				}
			})
		}
	})

	t.Run("a pass after the lock was taken again judges the fixer's change from the right baseline", func(t *testing.T) {
		tests := []struct {
			name string
			// fixerHead is the task head the fixer's turn leaves.
			fixerHead string
			// secondMergeHead is the task head after the first merge following the fixer.
			// It is a merge commit when that merge brings parent commits in.
			secondMergeHead string
			// secondMergeUpToDate makes that merge find the task already holding the parent's tip.
			secondMergeUpToDate bool
			// headBeforeSecondMerge is a task head that appears between the two passes, as a commit made while the run queued.
			headBeforeSecondMerge string
			// wantLineChanges are the ranges the fixer's change is measured over.
			wantLineChanges string
		}{
			{
				name:            "a fixer turn that commits nothing is not charged with the commits the next merge brings",
				fixerHead:       "t2",
				secondMergeHead: "m1",
			},
			{
				name:                "a no-op merge leaves the baseline where it was",
				fixerHead:           "f1",
				secondMergeUpToDate: true,
				wantLineChanges:     "t2..f1,t2..f1",
			},
			{
				name:                  "a head that moved since the change was let through leaves the baseline where it was",
				fixerHead:             "f1",
				headBeforeSecondMerge: "x1",
				wantLineChanges:       "t2..f1,t2..x1",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				g, _, _ := newGuardFixture(t)
				fx.fz.guard = g
				// Calls 1 and 2 are the first pass; call 3 merges with no lock after the fixer, and call 4 under it.
				fx.fz.resolver = &countingResolver{onMerge: func(call int) bool {
					switch call {
					case 3:
						if tt.secondMergeHead != "" {
							fx.head = tt.secondMergeHead
						}
						return tt.secondMergeUpToDate
					case 4:
						return true
					}
					return false
				}}
				if tt.headBeforeSecondMerge != "" {
					fetches := 0
					readTips := fx.fz.deps.ReadParentTips
					fx.fz.deps.ReadParentTips = func(fetch bool) (fabriclayout.ParentTips, error) {
						if fetch {
							fetches++
							// The failing gate makes the third fetch, and the fourth opens the pass after the fixer.
							if fetches == 4 {
								fx.head = tt.headBeforeSecondMerge
							}
						}
						return readTips(fetch)
					}
				}
				fx.lineChange = small
				fx.scriptGate(failing, passing)
				fx.seats.turns = []func(){fx.turn(t, fixedReport, tt.fixerHead)}

				outcome, ptr := fx.call(t)

				fx.requireLanded(t, outcome, ptr)
				if got := strings.Join(fx.lineChangeCalls, ","); got != tt.wantLineChanges {
					t.Errorf("LineChange calls = %q; want %q", got, tt.wantLineChanges)
				}
			})
		}
	})

	t.Run("a fix review over a passing gate runs with the parent lock freed, and its approval moves the baseline at the next merge", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		g, store, _ := newGuardFixture(t)
		fx.fz.guard = g
		fx.head = "f1"
		fx.lineChange = fabriclayout.LineChange{Lines: 500, Paths: []string{"a/a.go"}}
		fx.stopAfterMerge()
		fx.seed(t, FixerAttempts{Entry: 1, Spent: 1, Baseline: "t2"})
		fx.scriptGate(passing)
		var heldDuringReview []bool
		fx.seats.reviewTurns = []func(){func() {
			_, found, err := store.Read("main")
			if err != nil {
				t.Errorf("read the lock record during the fix review: %v", err)
			}
			heldDuringReview = append(heldDuringReview, found)
			fx.review(t, approvedReview)()
		}}

		if _, _, err := fx.fz.Call(context.Background()); err == nil {
			t.Fatal("Call() error = nil; want the stop after the merge")
		}

		if len(heldDuringReview) != 1 || heldDuringReview[0] {
			t.Errorf("lock held during each fix review session = %v; want one session with the lock freed", heldDuringReview)
		}
		rec, found := fx.attempts(t)
		if !found || rec.Reviewed != "f1" || rec.Judged != "f1" || rec.Baseline != "f1" {
			t.Errorf("attempt record = %+v, %v; want Reviewed and Judged f1 and the baseline moved to f1 by the next merge", rec, found)
		}
	})

	t.Run("an operator's acceptance is kept as the change let through, so a later merge moves the baseline past it", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.fz.resolver = &countingResolver{onMerge: func(call int) bool {
			// Call 3 is the second Call's first merge.
			if call == 3 {
				fx.head = "m1"
			}
			return false
		}}
		fx.head = "f1"
		fx.lineChange = fabriclayout.LineChange{Lines: 500, Paths: []string{"a/a.go"}}
		fx.stopAfterMerge()
		fx.seed(t, FixerAttempts{Entry: 1, Spent: 1, Baseline: "t2", Halt: fixerHaltReviewCapped, ReviewRounds: 2, Findings: []string{"f1 loosens the assertion"}, AcceptedHead: "f1"})
		fx.scriptGate(passing)

		if _, _, err := fx.fz.Call(context.Background()); err == nil {
			t.Fatal("first Call() error = nil; want the stop after the merge")
		}
		if rec, found := fx.attempts(t); !found || rec.Judged != "f1" {
			t.Fatalf("attempt record = %+v, %v; want Judged f1, the HEAD the operator accepted", rec, found)
		}
		fx.fz.deps.OwnedElsewhere = nil
		outcome, ptr := fx.call(t)

		if outcome != shedengine.Done {
			t.Fatalf("second Call() = %q, %+v; want Done", outcome, ptr)
		}
		if got := strings.Join(fx.lineChangeCalls, ","); got != "t2..f1" {
			t.Errorf("LineChange calls = %q; want only the first Call's t2..f1, the second measuring from the merged head", got)
		}
		if len(fx.seats.tables) != 0 {
			t.Errorf("sessions = %q; want none after the acceptance", fx.sessionRoles())
		}
	})

	t.Run("a fixer that runs in the retry after a merge-in-required error frees the lock, and the run takes it again before it lands", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		g, store, _ := newGuardFixture(t)
		fx.fz.guard = g
		resolver := &countingResolver{}
		fx.fz.resolver = resolver
		fx.merger.results = []mergeCallResult{
			{err: &fabricengine.ErrMergeInRequired{Source: "main"}},
			{result: fabriclayout.MergeResult{Committed: true}},
		}
		var heldAtRecordsCommit []bool
		fx.fz.deps.CommitParentRecords = func() error {
			_, found, _ := store.Read("main")
			heldAtRecordsCommit = append(heldAtRecordsCommit, found)
			return nil
		}
		fx.lineChange = small
		fx.scriptGate(passing, failing, passing)
		var heldDuringFix []bool
		fx.seats.turns = []func(){func() {
			_, found, err := store.Read("main")
			if err != nil {
				t.Errorf("read the lock record during the fixer's turn: %v", err)
			}
			heldDuringFix = append(heldDuringFix, found)
			fx.turn(t, fixedReport, "f1")()
		}}

		outcome, ptr := fx.call(t)

		if outcome != shedengine.Done || len(fx.merger.calls) != 2 {
			t.Fatalf("Call() = %q, %+v with %d parent-side merge(s); want Done after the refused one and the landing", outcome, ptr, len(fx.merger.calls))
		}
		if len(heldDuringFix) != 1 || heldDuringFix[0] {
			t.Errorf("lock held during each fixer session = %v; want one session with the lock freed", heldDuringFix)
		}
		if resolver.calls != 5 {
			t.Errorf("merges of the parent = %d; want 5: the first pass's two and its retry, then the two of the pass after the fixer", resolver.calls)
		}
		if fmt.Sprint(heldAtRecordsCommit) != "[true true]" {
			t.Errorf("lock held at each parent-records commit = %v; want it held in the first pass and again in the pass after the fixer", heldAtRecordsCommit)
		}
	})

	t.Run("a resumed Finalize whose attempt record shows a fixer's change let through queues at the front", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		g, store, _ := newGuardFixture(t)
		older := parentlock.Owner{Slug: "older", Pair: "/p/older", RunID: "r5", PID: 333, StartTime: "t3"}
		for _, owner := range []parentlock.Owner{guardOwnerOther, older} {
			if _, err := store.TryAcquire("main", owner); err != nil {
				t.Fatal(err)
			}
		}
		sleeps := 0
		g.sleep = func(context.Context, time.Duration) error {
			sleeps++
			if sleeps > 1 {
				return errors.New("queued behind the older ticket")
			}
			_, err := store.Release("main", guardOwnerOther)
			return err
		}
		fx.fz.guard = g
		fx.head = "f1"
		fx.lineChange = small
		fx.seed(t, FixerAttempts{Entry: 1, Spent: 1, Baseline: "t2", Judged: "f1"})
		fx.scriptGate(passing)

		outcome, ptr := fx.call(t)

		fx.requireLanded(t, outcome, ptr)
		if sleeps != 1 {
			t.Errorf("queue waits = %d; want 1: granted ahead of the older ticket when the holder released", sleeps)
		}
	})

	t.Run("a darn Finalize gates through the command its verify source answers", func(t *testing.T) {
		const treeScoped = "lym gate test --wait --tier 0 --tree-scoped"
		fx := newFinalizeGateFixture(t)
		fx.fz.gate.command = func(string) (string, error) { return treeScoped, nil }

		outcome, ptr := fx.call(t)

		fx.requireLanded(t, outcome, ptr)
		if got := strings.Join(fx.gate.fake.commands, ","); got != treeScoped {
			t.Errorf("verify commands = %q; want only %q", got, treeScoped)
		}
	})

	t.Run("a failing gate spawns the finalize fixer, and a fixed change within the caps proceeds to the landing", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.lineChange = small
		fx.scriptGate(failing, passing)
		fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}

		outcome, ptr := fx.call(t)

		fx.requireLanded(t, outcome, ptr)
		if len(fx.seats.tables) != 1 {
			t.Fatalf("fixer sessions = %d; want 1", len(fx.seats.tables))
		}
		values := fx.seats.tables[0].Values
		if values["mode"] != string(FixerModeFinalize) || values["merged_tip"] != testParentTip {
			t.Errorf("fixer table values = %v; want finalize mode over the merged tip %s", values, testParentTip)
		}
		if got := strings.Join(fx.lineChangeCalls, ","); got != "t2..f1" {
			t.Errorf("LineChange calls = %q; want t2..f1, from the HEAD before the first turn", got)
		}
	})

	t.Run("a failing gate that shows no failed run runs again under the lock with no fixer only when its call ended on its own", func(t *testing.T) {
		tests := []struct {
			name string
			log  string
			// farmFault marks the gate's result as one the farm's own state kept from a verdict.
			farmFault bool
			// wantWaits are the waits before a repeated gate call.
			wantWaits    []time.Duration
			wantSessions int
		}{
			{"the farm refused the call", `{"error":"the farm on septim takes no run of this hub","ok":false}` + "\n", false, []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute}, 0},
			{"the farm gave a run and its rerun no verdict", gateslot.FailureReportHeader + "\n", true, []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute}, 0},
			{"the gate process was killed mid-tier", "=== RUN   TestEatsAllMemory\n", false, nil, 1},
			{"the call refused the tree's scope", `{"error":"gate test: cannot list the packages","ok":false,"scope_refused":true}` + "\n", false, nil, 1},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				g, store, _ := newGuardFixture(t)
				fx.fz.guard = g
				writeVerifyLog(t, fx.gate, tt.log)
				fx.lineChange = small
				failed := failing
				failed.FarmFault = tt.farmFault
				if tt.wantWaits != nil {
					fx.scriptGate(failed, failed, failed, passing)
				} else {
					fx.scriptGate(failed, passing)
				}
				fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}
				var waits []time.Duration
				fx.fz.deps.Gather.Sleep = func(_ context.Context, wait time.Duration) error {
					waits = append(waits, wait)
					if _, found, err := store.Read("main"); err != nil || !found {
						t.Errorf("parent lock held during the wait = %v, %v; want it held", found, err)
					}
					return nil
				}

				outcome, ptr := fx.call(t)

				fx.requireLanded(t, outcome, ptr)
				if len(fx.seats.tables) != tt.wantSessions {
					t.Errorf("fixer sessions = %d; want %d", len(fx.seats.tables), tt.wantSessions)
				}
				if fmt.Sprint(waits) != fmt.Sprint(tt.wantWaits) {
					t.Errorf("waits before a repeated gate = %v; want %v", waits, tt.wantWaits)
				}
			})
		}
	})

	t.Run("a passing gate spawns nothing", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)

		outcome, ptr := fx.call(t)

		fx.requireLanded(t, outcome, ptr)
		if len(fx.seats.tables) != 0 || len(fx.lineChangeCalls) != 0 {
			t.Errorf("fixer sessions = %d, LineChange calls = %v; want none", len(fx.seats.tables), fx.lineChangeCalls)
		}
	})

	t.Run("two turns each under the line cap but past it together are over the cap, measured from the entry's baseline", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.lineChange = fabriclayout.LineChange{Lines: 60, Paths: []string{"a/a.go"}}
		fx.scriptGate(failing, failing, passing)
		fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1"), fx.turn(t, fixedReport, "f2")}
		fx.seats.reviewTurns = []func(){fx.review(t, approvedReview)}

		outcome, ptr := fx.call(t)

		fx.requireLanded(t, outcome, ptr)
		if got := strings.Join(fx.lineChangeCalls, ","); got != "t2..f2" {
			t.Errorf("LineChange calls = %q; want one over t2..f2, the entry's baseline to HEAD", got)
		}
		if got := fx.sessionRoles(); got != fixerRole+","+fixReviewRole {
			t.Errorf("sessions = %q; want the fixer's, then the fix review the over-cap change goes to", got)
		}
	})

	t.Run("an attempt record that does not decode halts naming the file and how to remove it", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		path := FixerAttemptsPath(fx.deps.RecordsDir, finalizeName)
		if err := os.WriteFile(path, []byte("{nope"), 0o644); err != nil {
			t.Fatal(err)
		}

		outcome, ptr := fx.call(t)

		requireHalt(t, outcome, ptr, path, "way forward: remove "+path, "`lym loom resume`")
		if fx.gate.fake.verifyCalls != 0 || len(fx.merger.calls) != 0 {
			t.Errorf("verify calls = %d, parent-side merges = %d; want none over an undecodable record", fx.gate.fake.verifyCalls, len(fx.merger.calls))
		}
	})

	t.Run("an entry whose last turn ended without a note is resumed with no fixer spawn", func(t *testing.T) {
		tests := []struct {
			name   string
			gate   verifytree.Result
			change fabriclayout.LineChange
			// review is the fix review's report, written when the row reaches one.
			review     string
			wantLand   bool
			wantReason []string
		}{
			{name: "a failing gate halts as a spent cap", gate: failing, wantReason: []string{"spent every attempt", "verify-", "fixer commits: t2..f1", "way forward: fix the failure on the task branch"}},
			{name: "a passing gate over a change within the caps proceeds", gate: passing, change: small, wantLand: true},
			{name: "a passing gate over a change past the caps lands on the fix review's approval", gate: passing, change: fabriclayout.LineChange{Lines: 500}, review: approvedReview, wantLand: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.head = "f1"
				fx.lineChange = tt.change
				fx.seed(t, FixerAttempts{Entry: 1, Spent: 2, Baseline: "t2", FixerHead: "f1"})
				fx.scriptGate(tt.gate)
				if tt.review != "" {
					fx.seats.reviewTurns = []func(){fx.review(t, tt.review)}
				}

				outcome, ptr := fx.call(t)

				wantSessions := ""
				if tt.review != "" {
					wantSessions = fixReviewRole
				}
				if got := fx.sessionRoles(); got != wantSessions {
					t.Fatalf("sessions = %q; want %q, with no fixer spawned", got, wantSessions)
				}
				if tt.wantLand {
					fx.requireLanded(t, outcome, ptr)
					return
				}
				fx.requireHaltNoLanding(t, outcome, ptr, tt.wantReason...)
				if rec, _ := fx.attempts(t); rec.Halt != fixerHaltSpent {
					t.Errorf("attempt record halt = %q; want %q", rec.Halt, fixerHaltSpent)
				}
			})
		}
	})

	t.Run("a spent cap halts naming the commits", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.scriptGate(failing)
		fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1"), fx.turn(t, fixedReport, "f2")}

		outcome, ptr := fx.call(t)

		fx.requireHaltNoLanding(t, outcome, ptr, "spent every attempt", "fixer commits: t2..f2", "way forward: fix the failure on the task branch", "`lym loom resume`")
		if rec, _ := fx.attempts(t); rec.Spent != 2 || rec.Halt != fixerHaltSpent || rec.FixerHead != "f2" {
			t.Errorf("attempt record = %+v; want both attempts spent, %q noted and the last turn's head f2", rec, fixerHaltSpent)
		}
	})

	t.Run("a last turn that commits and times out is still named by the resumed spent halt", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.scriptGate(failing)
		fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1"), fx.turn(t, fixedReport, "f2")}
		fx.seats.hangAfter, fx.seats.hangOutcome = 1, shuttleengine.OutcomeTimeout
		fx.call(t)

		outcome, ptr := fx.call(t)

		fx.requireHaltNoLanding(t, outcome, ptr, "spent every attempt", "fixer commits: t2..f2")
	})

	t.Run("a spent entry resumed after a parent merge names only the commits up to its fixer's last turn", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.fz.resolver = &countingResolver{onMerge: func(call int) bool {
			if call == 1 {
				fx.head = "m1"
			}
			return false
		}}
		fx.head = "f2"
		fx.seed(t, FixerAttempts{Entry: 1, Spent: 2, Baseline: "t2", FixerHead: "f2", Halt: fixerHaltSpent})
		fx.scriptGate(failing)

		outcome, ptr := fx.call(t)

		fx.requireHaltNoLanding(t, outcome, ptr, "spent every attempt", "fixer commits: t2..f2;")
		if len(fx.seats.tables) != 0 {
			t.Errorf("sessions = %q; want no fixer on spent attempts", fx.sessionRoles())
		}
	})

	t.Run("a spent entry whose fixer ended no turn names no commits", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.head = "m1"
		fx.seed(t, FixerAttempts{Entry: 1, Spent: 2, Baseline: "t2"})
		fx.scriptGate(failing)

		outcome, ptr := fx.call(t)

		fx.requireHaltNoLanding(t, outcome, ptr, "spent every attempt")
		if strings.Contains(ptr.Reason, "fixer commits") {
			t.Errorf("reason = %q; want no fixer commits clause for an entry whose fixer ended no turn", ptr.Reason)
		}
	})

	t.Run("a spent entry failing after a parent merge onto its let-through change halts naming the repaired failure and no empty commit range", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.fz.resolver = &countingResolver{onMerge: func(call int) bool {
			if call == 1 {
				fx.head = "m1"
			}
			return false
		}}
		fx.head = "f2"
		fx.seed(t, FixerAttempts{Entry: 1, Spent: 2, Baseline: "t2", Reviewed: "f2", Judged: "f2", JudgedSpent: 2})
		fx.scriptGate(failing)

		outcome, ptr := fx.call(t)

		fx.requireHaltNoLanding(t, outcome, ptr, "spent every attempt of Finalize on an earlier failure, which has since passed", "the landing gate fails again", "way forward: fix the failure on the task branch")
		if strings.Contains(ptr.Reason, "fixer commits") {
			t.Errorf("reason = %q; want no fixer commits clause over the empty range m1..m1", ptr.Reason)
		}
		if len(fx.seats.tables) != 0 {
			t.Errorf("sessions = %q; want no fixer on spent attempts", fx.sessionRoles())
		}
	})

	t.Run("a spent entry whose fixer spent turns after its let-through change halts naming the failure as still failing", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.fz.resolver = &countingResolver{onMerge: func(call int) bool {
			if call == 1 {
				fx.head = "m1"
			}
			return false
		}}
		fx.head = "f2"
		fx.seed(t, FixerAttempts{Entry: 1, Spent: 2, Baseline: "t2", Reviewed: "f2", Judged: "f2", JudgedSpent: 1})
		fx.scriptGate(failing)

		outcome, ptr := fx.call(t)

		fx.requireHaltNoLanding(t, outcome, ptr, "spent every attempt of Finalize and the landing gate still fails")
		if strings.Contains(ptr.Reason, "on an earlier failure") {
			t.Errorf("reason = %q; want no earlier failure named, since a turn ran on the current one", ptr.Reason)
		}
	})

	t.Run("a fix over the caps goes to the fix review over the fixer's commits, whatever makes it over, and each rejection goes back to the fixer until the rounds run out", func(t *testing.T) {
		tests := []struct {
			name       string
			change     fabriclayout.LineChange
			isTestFile func(path string) bool
			wantReason string
		}{
			{name: "past finalize_fix_max_lines", change: fabriclayout.LineChange{Lines: 500, Paths: []string{"a/a.go"}}, wantReason: "over the cap of 50"},
			{name: "a three-line change editing a test file under a Go matcher", change: fabriclayout.LineChange{Lines: 3, Paths: []string{"a/a_test.go"}}, wantReason: "the test file a/a_test.go"},
			{
				name: "a three-line change editing a C# test file under the darn union", change: fabriclayout.LineChange{Lines: 3, Paths: []string{"a/FooTests.cs"}},
				isTestFile: func(path string) bool {
					return strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "Tests.cs")
				},
				wantReason: "the test file a/FooTests.cs",
			},
			{name: "a small fix to any file under a none plan", change: small, isTestFile: func(string) bool { return true }, wantReason: "the test file a/a.go"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.lineChange = tt.change
				if tt.isTestFile != nil {
					fx.fz.deps.IsTestFile = tt.isTestFile
				}
				fx.scriptGate(failing, passing)
				fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}
				fx.seats.reviewTurns = []func(){fx.review(t, rejectedReview)}

				outcome, ptr := fx.call(t)

				fx.requireHaltNoLanding(t, outcome, ptr, tt.wantReason, "did not approve", "in 2 rounds", "the fix review rejected it: f1 loosens the assertion", fx.reviewPath(), "fixer commits: t2..f1", "`lym loom circling accept me`", "`lym loom resume`")
				if got, want := fx.sessionRoles(), strings.Join([]string{fixerRole, fixReviewRole, fixerRole, fixReviewRole}, ","); got != want {
					t.Fatalf("sessions = %q; want %q: the fixer, then each review with the fixer between", got, want)
				}
				review := fx.seats.tables[1]
				if review.Values["baseline"] != "t2" || review.Values["head"] != "f1" || !strings.Contains(review.Values["cap_reason"], tt.wantReason) {
					t.Errorf("fix review values = %v; want t2..f1 naming %q", review.Values, tt.wantReason)
				}
				if got := review.Values["fixer_report_path"]; got != fx.reportPath() {
					t.Errorf("fix review fixer_report_path = %q; want %q", got, fx.reportPath())
				}
				if want := time.Duration(fx.deps.Config.FixerTimeoutMin) * time.Minute; review.Timeout != want {
					t.Errorf("fix review timeout = %v; want fixer_timeout_min, %v", review.Timeout, want)
				}
				if got, want := review.Seats[0].ModelChoice, fx.seats.tables[0].Seats[0].ModelChoice; got != want {
					t.Errorf("fix review model choice = %+v; want the fixer's %+v", got, want)
				}
				first, second := fx.seats.tables[0], fx.seats.tables[2]
				if first.Values["fix_review_path"] != "" || second.Values["fix_review_path"] != fx.reviewPath() {
					t.Errorf("fixer fix_review_path = %q, then %q; want none, then the rejected review %q", first.Values["fix_review_path"], second.Values["fix_review_path"], fx.reviewPath())
				}
				if got := second.Gate[0].Attempts; got != fx.deps.Config.FinalizeFixAttempts {
					t.Errorf("findings fixer gate attempts = %d; want a fresh cap of %d", got, fx.deps.Config.FinalizeFixAttempts)
				}
				rec, _ := fx.attempts(t)
				if rec.Halt != fixerHaltReviewCapped || rec.ReviewRounds != 2 || rec.AcceptedHead != "" || len(rec.Findings) != 1 || rec.Findings[0] != "f1 loosens the assertion in a_test.go" {
					t.Errorf("attempt record = %+v; want %q noted after 2 rounds with the last review's finding open", rec, fixerHaltReviewCapped)
				}
			})
		}
	})

	t.Run("a rejection the fixer answers is judged again, and the review's approval lands it", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.lineChange = fabriclayout.LineChange{Lines: 500, Paths: []string{"a/a.go"}}
		fx.scriptGate(failing, passing)
		fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}
		fx.seats.reviewTurns = []func(){fx.reviewsInTurn(t, rejectedReview, approvedReview)}

		outcome, ptr := fx.call(t)

		fx.requireLanded(t, outcome, ptr)
		if got, want := fx.sessionRoles(), strings.Join([]string{fixerRole, fixReviewRole, fixerRole, fixReviewRole}, ","); got != want {
			t.Errorf("sessions = %q; want %q", got, want)
		}
		if ptr.Reroute {
			t.Error("OutputPointer.Reroute = true; want Finalize never to reroute")
		}
		for name, want := range map[string]string{
			finalizeName + "-e1-fix-review-1.md": rejectedReview,
			finalizeName + "-e1-fix-review-2.md": approvedReview,
		} {
			got, err := os.ReadFile(filepath.Join(fx.deps.KeptDir, lymdirs.KeptLandingFixerDirName, name))
			if err != nil || string(got) != want {
				t.Errorf("kept fix review report %s = %q, %v; want %q", name, got, err, want)
			}
		}
	})

	t.Run("the fix review's end decides where an over-cap change goes", func(t *testing.T) {
		tests := []struct {
			name string
			// review scripts the fix review's one turn, given the fixture.
			review     func(t *testing.T, fx *finalizeGateFixture) func()
			wantLand   bool
			wantReason []string
			// wantReviews is how many fix review sessions run, with no fixer between them.
			wantReviews int
			// rePrompted is the report the re-prompt's turn writes, when the first turn's report does not parse.
			rePrompted string
			// reviewTimeout makes the review session end on its timeout.
			reviewTimeout bool
			// absentReason is a fragment the halt reason must not hold.
			absentReason string
			// wantFinding is a fragment the one open finding in the attempt record must hold, when the halt is at the round cap.
			wantFinding string
		}{
			{
				name:        "an approval lands",
				review:      func(t *testing.T, fx *finalizeGateFixture) func() { return fx.review(t, approvedReview) },
				wantLand:    true,
				wantReviews: 1,
			},
			{
				name:          "a session past its timeout runs again, and the last round halts naming the timeout key",
				review:        func(*testing.T, *finalizeGateFixture) func() { return func() {} },
				reviewTimeout: true,
				wantReason:    []string{"the fix review gave no verdict", "fixer_timeout_min", "session: " + fakeFixerSession, "fixer commits: t2..f1"},
				wantReviews:   2,
			},
			{
				name:        "an unparseable report is re-prompted once, and the report that follows decides",
				review:      func(t *testing.T, fx *finalizeGateFixture) func() { return fx.review(t, "verdict: maybe\n") },
				rePrompted:  approvedReview,
				wantLand:    true,
				wantReviews: 1,
			},
			{
				name:        "a session that leaves no report runs again, and the last round halts naming the session",
				review:      func(*testing.T, *finalizeGateFixture) func() { return func() {} },
				wantReason:  []string{"the fix review gave no verdict", "session: " + fakeFixerSession, "fixer commits: t2..f1"},
				wantReviews: 2,
			},
			{
				name:        "a report with no known verdict runs again, and the last round halts naming the line",
				review:      func(t *testing.T, fx *finalizeGateFixture) func() { return fx.review(t, "verdict: maybe\n") },
				wantReason:  []string{"the fix review gave no verdict", "is no known verdict"},
				wantFinding: "the fix review gave no verdict",
				wantReviews: 2,
			},
			{
				name: "a session that dirties the tree halts naming the way forward",
				review: func(t *testing.T, fx *finalizeGateFixture) func() {
					return func() {
						fx.review(t, approvedReview)()
						fx.gate.fake.dirtyAt(fx.gate.fake.dirtyCalls, "a/a.go")
					}
				},
				wantReviews:  1,
				wantReason:   []string{"the fix review session of Finalize changed the task branch", "a/a.go", "session: " + fakeFixerSession, "way forward: restore the task branch to the fixer's commits t2..f1", "`lym loom resume`"},
				absentReason: "commit or remove them",
			},
			{
				name: "a session that commits halts naming the moved head",
				review: func(t *testing.T, fx *finalizeGateFixture) func() {
					return func() {
						fx.review(t, approvedReview)()
						fx.head = "r1"
					}
				},
				wantReviews: 1,
				wantReason:  []string{"the task head moved from f1 to r1", "way forward: restore the task branch"},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.lineChange = fabriclayout.LineChange{Lines: 3, Paths: []string{"a/a_test.go"}}
				fx.scriptGate(failing, passing)
				fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}
				fx.seats.reviewTurns = []func(){tt.review(t, fx)}
				if tt.rePrompted != "" {
					fx.seats.reviewTurns = append(fx.seats.reviewTurns, fx.review(t, tt.rePrompted))
				}
				fx.seats.reviewTimeout = tt.reviewTimeout

				outcome, ptr := fx.call(t)

				wantRoles := []string{fixerRole}
				for range tt.wantReviews {
					wantRoles = append(wantRoles, fixReviewRole)
				}
				if got, want := fx.sessionRoles(), strings.Join(wantRoles, ","); got != want {
					t.Errorf("sessions = %q; want %q", got, want)
				}
				if tt.wantLand {
					fx.requireLanded(t, outcome, ptr)
					return
				}
				fx.requireHaltNoLanding(t, outcome, ptr, tt.wantReason...)
				if tt.absentReason != "" && strings.Contains(ptr.Reason, tt.absentReason) {
					t.Errorf("reason = %q; want it without %q", ptr.Reason, tt.absentReason)
				}
				if tt.wantFinding != "" {
					rec, _ := fx.attempts(t)
					if len(rec.Findings) != 1 || !strings.Contains(rec.Findings[0], tt.wantFinding) {
						t.Errorf("attempt record Findings = %q; want one holding %q", rec.Findings, tt.wantFinding)
					}
				}
			})
		}
	})

	t.Run("an approval is kept in the attempt record as the HEAD it approved", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.lineChange = fabriclayout.LineChange{Lines: 3, Paths: []string{"a/a_test.go"}}
		fx.stopAfterMerge()
		fx.scriptGate(failing, passing)
		fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}
		fx.seats.reviewTurns = []func(){fx.review(t, approvedReview)}

		if _, _, err := fx.fz.Call(context.Background()); err == nil {
			t.Fatal("Call() error = nil; want the stop after the merge")
		}

		if len(fx.merger.calls) != 1 {
			t.Fatalf("parent-side merges = %d; want the landing to reach its merge after the approval", len(fx.merger.calls))
		}
		if rec, found := fx.attempts(t); !found || rec.Reviewed != "f1" {
			t.Errorf("attempt record = %+v, %v; want Reviewed f1, the HEAD the review approved", rec, found)
		}
	})

	t.Run("a pass at a HEAD the fix review approved lands with no second review, and at any other HEAD is reviewed again", func(t *testing.T) {
		tests := []struct {
			name     string
			reviewed string
			// review is the fix review's report, written when a review runs.
			review       string
			wantSessions int
		}{
			{name: "the approved HEAD", reviewed: "f1"},
			{name: "a HEAD that moved since the approval", reviewed: "e9", review: approvedReview, wantSessions: 1},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.head = "f1"
				fx.lineChange = fabriclayout.LineChange{Lines: 3, Paths: []string{"a/a_test.go"}}
				fx.seed(t, FixerAttempts{Entry: 1, Spent: 1, Baseline: "t2", Reviewed: tt.reviewed})
				fx.scriptGate(passing)
				if tt.review != "" {
					fx.seats.reviewTurns = []func(){fx.review(t, tt.review)}
				}

				outcome, ptr := fx.call(t)

				fx.requireLanded(t, outcome, ptr)
				if len(fx.seats.tables) != tt.wantSessions {
					t.Errorf("sessions = %d; want %d", len(fx.seats.tables), tt.wantSessions)
				}
				for _, table := range fx.seats.tables {
					if table.RolePrefix != fixReviewRole {
						t.Errorf("session role = %q; want only fix review sessions", table.RolePrefix)
					}
				}
			})
		}
	})

	t.Run("a fix review session that fails to start returns a transient error and lands nothing", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.lineChange = fabriclayout.LineChange{Lines: 3, Paths: []string{"a/a_test.go"}}
		fx.scriptGate(failing, passing)
		fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}
		fx.seats.reviewStartErr = fmt.Errorf("seat chair: %w", shuttleengine.ErrNotStarted)

		_, _, err := fx.fz.Call(context.Background())

		if err == nil || shedengine.TransientOf(err) != shedengine.TransientAgentStart {
			t.Fatalf("Call() error = %v; want one the transient mark classifies as %q", err, shedengine.TransientAgentStart)
		}
		if len(fx.merger.calls) != 0 {
			t.Errorf("parent-side merges = %d; want none after a failed start", len(fx.merger.calls))
		}
	})

	t.Run("a resume after the halt at the fix review round cap lands a change accepted at this HEAD and reviews any other afresh", func(t *testing.T) {
		tests := []struct {
			name string
			// acceptedHead is the HEAD the operator accepted the change at; empty when none was accepted.
			acceptedHead string
			// reviews are the reports successive fix review sessions write.
			reviews   []string
			wantRoles []string
		}{
			{name: "the operator's acceptance lands with no review", acceptedHead: "f1"},
			{
				name:         "an acceptance at an earlier HEAD does not cover the tree now, so the fix review runs",
				acceptedHead: "e9",
				reviews:      []string{approvedReview},
				wantRoles:    []string{fixReviewRole},
			},
			{
				name:         "an acceptance at an earlier HEAD clears the rounds, so a rejection goes back to the fixer before the cap",
				acceptedHead: "e9",
				reviews:      []string{rejectedReview, approvedReview},
				wantRoles:    []string{fixReviewRole, fixerRole, fixReviewRole},
			},
			{
				name:      "no acceptance clears the rounds, so a rejection goes back to the fixer before the cap",
				reviews:   []string{rejectedReview, approvedReview},
				wantRoles: []string{fixReviewRole, fixerRole, fixReviewRole},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.head = "f1"
				fx.lineChange = fabriclayout.LineChange{Lines: 500, Paths: []string{"a/a.go"}}
				fx.seed(t, FixerAttempts{Entry: 1, Spent: 1, Baseline: "t2", Halt: fixerHaltReviewCapped, ReviewRounds: 2, Findings: []string{"f1 loosens the assertion"}, AcceptedHead: tt.acceptedHead})
				fx.scriptGate(passing)
				fx.seats.turns = []func(){fx.turn(t, fixedReport, "f2")}
				if len(tt.reviews) > 0 {
					fx.seats.reviewTurns = []func(){fx.reviewsInTurn(t, tt.reviews...)}
				}

				outcome, ptr := fx.call(t)

				fx.requireLanded(t, outcome, ptr)
				if got, want := fx.sessionRoles(), strings.Join(tt.wantRoles, ","); got != want {
					t.Errorf("sessions = %q; want %q", got, want)
				}
			})
		}
	})

	t.Run("a fixer change made after the operator's acceptance is reviewed, whatever the caps the earlier rounds spent", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.head = "f1"
		fx.lineChange = fabriclayout.LineChange{Lines: 500, Paths: []string{"a/a.go"}}
		fx.seed(t, FixerAttempts{Entry: 1, Spent: 1, Baseline: "t2", Halt: fixerHaltReviewCapped, ReviewRounds: 2, Findings: []string{"f1 loosens the assertion"}, AcceptedHead: "f1"})
		fx.scriptGate(failing, passing)
		fx.seats.turns = []func(){fx.turn(t, fixedReport, "f2")}
		fx.seats.reviewTurns = []func(){fx.review(t, approvedReview)}

		outcome, ptr := fx.call(t)

		fx.requireLanded(t, outcome, ptr)
		if got, want := fx.sessionRoles(), fixerRole+","+fixReviewRole; got != want {
			t.Errorf("sessions = %q; want %q: the fixer's new change goes to the fix review", got, want)
		}
	})

	t.Run("a resume with a fix review's findings pending runs the fixer on them over a passing gate, and a fixed end clears them", func(t *testing.T) {
		tests := []struct {
			name string
			// reviewStartErr makes the fix review of the fixed change fail to start.
			reviewStartErr error
			wantLand       bool
		}{
			{name: "the fixed change within the caps lands", wantLand: true},
			{name: "a fix review that fails to start leaves no pending findings on disk", reviewStartErr: fmt.Errorf("seat chair: %w", shuttleengine.ErrNotStarted)},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.head = "f1"
				fx.lineChange = fabriclayout.LineChange{Lines: 500, Paths: []string{"a/a.go"}}
				if tt.wantLand {
					fx.lineChange = small
				}
				fx.seed(t, FixerAttempts{Entry: 1, Spent: 0, Baseline: "t2", FixReview: fx.reviewPath()})
				fx.scriptGate(passing)
				fx.seats.turns = []func(){fx.turn(t, fixedReport, "f2")}
				fx.seats.reviewStartErr = tt.reviewStartErr

				if tt.wantLand {
					outcome, ptr := fx.call(t)
					fx.requireLanded(t, outcome, ptr)
				} else {
					_, _, err := fx.fz.Call(context.Background())
					if err == nil {
						t.Fatal("Call() error = nil; want the review's failed start returned")
					}
					if len(fx.merger.calls) != 0 {
						t.Errorf("parent-side merges = %d; want none after a failed start", len(fx.merger.calls))
					}
				}
				if len(fx.seats.tables) == 0 || fx.seats.tables[0].RolePrefix != fixerRole {
					t.Fatalf("sessions = %q; want the fixer first", fx.sessionRoles())
				}
				if got := fx.seats.tables[0].Values["fix_review_path"]; got != fx.reviewPath() {
					t.Errorf("fixer fix_review_path = %q; want the pending review %q", got, fx.reviewPath())
				}
				if rec, found := fx.attempts(t); found && rec.FixReview != "" {
					t.Errorf("attempt record FixReview = %q; want it cleared after the fixer's fixed end", rec.FixReview)
				}
			})
		}
	})

	t.Run("a resume over a failing gate keeps the entry's baseline across an escalate", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.scriptGate(failing)
		fx.seats.turns = []func(){fx.turn(t, escalateReport, "f1")}
		outcome, ptr := fx.call(t)
		requireHalt(t, outcome, ptr, fx.reportPath(), "decision D3")

		fx.head = "h5"
		fx.lineChange = small
		fx.scriptGate(failing, passing)
		fx.seats.turns = []func(){fx.turn(t, fixedReport, "h7")}
		outcome, ptr = fx.call(t)

		fx.requireLanded(t, outcome, ptr)
		if got := strings.Join(fx.lineChangeCalls, ","); got != "t2..h7" {
			t.Errorf("LineChange calls = %q; want t2..h7, from the baseline the first run wrote and never from the HEAD the resume started at", got)
		}
	})

	t.Run("an escalate report halts naming the report, keeps the commits and spends no attempt", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.scriptGate(failing)
		fx.seats.turns = []func(){fx.turn(t, escalateReport, "f1")}

		outcome, ptr := fx.call(t)

		requireHalt(t, outcome, ptr, fx.reportPath(), "decision D3")
		if strings.Contains(ptr.Reason, "`lym loom decision add`") {
			t.Errorf("reason = %q; want no decision verb on a run that does not judge an escalate first", ptr.Reason)
		}
		if rec, _ := fx.attempts(t); rec.Spent != 0 || rec.Halt != "" {
			t.Errorf("attempt record = %+v; want no spent turn and no halt noted", rec)
		}
	})

	t.Run("an escalate report on a run that judges it first halts with the escalate prefix, no hand-back", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.fz.deps.EscalateJudgedFirst = true
		fx.scriptGate(failing)
		fx.seats.turns = []func(){fx.turn(t, escalateReport, "f1")}

		outcome, ptr := fx.call(t)

		requireEscalateHalt(t, outcome, ptr, finalizeName, fx.reportPath(), "decision D3", "`lym loom decision add`", "`lym loom decision rule --by parent`")
	})

	t.Run("a re-entry from another row starts at zero attempts while a resume keeps the spent ones", func(t *testing.T) {
		tests := []struct {
			name         string
			entry        int
			wantAttempts int
		}{
			{"re-entry", 2, 2},
			{"resume", 1, 1},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.entry = tt.entry
				fx.seed(t, FixerAttempts{Entry: 1, Spent: 1, Baseline: "t2"})
				fx.scriptGate(failing)
				fx.seats.turns = []func(){fx.turn(t, escalateReport, "t2")}

				outcome, ptr := fx.call(t)

				requireHalt(t, outcome, ptr)
				if len(fx.seats.tables) != 1 || fx.seats.tables[0].Gate[0].Attempts != tt.wantAttempts {
					t.Errorf("fixer sessions = %d; want one holding %d attempt(s)", len(fx.seats.tables), tt.wantAttempts)
				}
			})
		}
	})
}

// TestFinalize_ChangeTrustsNarrowing pins which landings may narrow their gate.
// The change is read from the merge base kept before the merge-in to the task head,
// and the gate config's rule judges it, here under the go scoper.
// A beam's landing and a change that cannot be read never narrow.
func TestFinalize_ChangeTrustsNarrowing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name       string
		mergeBase  string
		beam       bool
		changed    []string
		changedErr error
		want       bool
	}{
		{name: "GoFilesAndDocs", mergeBase: "base-1", changed: []string{"docs/a.md", "internal/a/a.go"}, want: true},
		{name: "BeamLanding", mergeBase: "base-1", beam: true, changed: []string{"internal/a/a.go"}},
		{name: "UnreadableChange", mergeBase: "base-1", changedErr: errors.New("git failed")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := newTestDeps(t)
			var asked []string
			deps.ChangedPaths = func(from, to string) ([]string, error) {
				asked = append(asked, from+".."+to)
				return tt.changed, tt.changedErr
			}
			deps.GateNarrowingTrusted = func(paths []string) (bool, error) {
				return gateslot.Config{Scoper: "go", Languages: langtable.Shipped()}.NarrowingTrusted(paths), nil
			}
			if tt.beam {
				deps.PullRequest.BeamRecord = func() (BeamPullRequest, bool, error) { return BeamPullRequest{}, true, nil }
			}
			fz := &Finalize{deps: deps, mergeInBase: tt.mergeBase}

			if got := fz.changeTrustsNarrowing(); got != tt.want {
				t.Errorf("changeTrustsNarrowing() = %t; want %t", got, tt.want)
			}
			if tt.want && strings.Join(asked, ",") != "base-1..task-head" {
				t.Errorf("ChangedPaths calls = %q; want the diff from the kept merge base to the task head", asked)
			}
		})
	}
}
