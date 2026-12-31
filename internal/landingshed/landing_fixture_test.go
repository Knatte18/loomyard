// landing_fixture_test.go holds the fixtures the package's landing tests share.
// They are the one Deps builder, the scripted resolvers and parent pair, and the gate fixture with its Finalize.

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
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// recordingResolver is a fake resolver that records whether Resolve was called and returns a scripted result.
type recordingResolver struct {
	called bool
	result mergeresolve.Result
}

func (r *recordingResolver) Resolve(context.Context, string, string) (mergeresolve.Result, error) {
	r.called = true
	return r.result, nil
}

// commitRecorder is a fake CommitRecord seam that counts its calls and fails with err when err is set.
type commitRecorder struct {
	calls int
	err   error
}

// commit counts one CommitRecord call and returns err.
func (c *commitRecorder) commit() error {
	c.calls++
	return c.err
}

// newTestDeps returns a Deps for a Finalize test.
// It lists a base branch that requires a pull request,
// and it writes a well-formed final-summary artifact at DescriptionPath.
// Its ScratchDir and RecordsDir lie apart under t.TempDir().
// Its PullRequest.CommitRecord is a recording fake that succeeds.
// Its parent lock seams are a temporary store and tip reads that match a written merge record,
// so a landing that takes the lock finds the parent unmoved.
// Its landing commit is "landing-commit".
// A test that needs a different variant mutates the returned value.
func newTestDeps(t *testing.T) Deps {
	t.Helper()
	summaryPath := summaryparser.Path(t.TempDir())
	writeSummary(t, summaryPath, "A landing title", "A landing body.")
	scratchDir := filepath.Join(t.TempDir(), "scratch")
	recordPath := MergeRecordPath(scratchDir)
	if err := WriteMergeRecord(recordPath, MergeRecord{ParentBranch: "main", MergedTip: testParentTip}); err != nil {
		t.Fatalf("write merge record: %v", err)
	}
	recordsDir := filepath.Join(t.TempDir(), "records")
	if err := os.MkdirAll(recordsDir, 0o755); err != nil {
		t.Fatalf("create records directory: %v", err)
	}
	owner := parentlock.Owner{Slug: "me", Pair: "/p/me", RunID: "r1", PID: 222, StartTime: "t2"}
	return Deps{
		GateKey:         "finalize",
		WorktreeRoot:    t.TempDir(),
		TaskBranch:      "task-branch",
		ParentBranch:    "main",
		DescriptionPath: summaryPath,
		StencilsDir:     t.TempDir(),
		ScratchDir:      scratchDir,
		RecordsDir:      recordsDir,
		Config: Config{
			DeployBranches:     []string{"main"},
			Squash:             true,
			Conflict:           "sonnet",
			ConflictTimeoutMin: 30,
			Credit:             true,
			CreditHeading:      "Created using",
			CreditLoomYard:     "LoomYard",
			CreditEngines:      map[string]string{"claude": "Test Author <test@example.com>"},
		},
		EnginesRun: func() ([]string, error) { return []string{"claude"}, nil },
		Lock: ParentLockDeps{
			Store:    &parentlock.Store{Dir: filepath.Join(t.TempDir(), "locks"), Alive: func(int, string) bool { return true }},
			Owner:    func() (parentlock.Owner, error) { return owner, nil },
			WaitPath: parentlock.WaitRecordPath(scratchDir),
		},
		ReadParentTips: func(bool) (fabriclayout.ParentTips, error) {
			return fabriclayout.ParentTips{Local: testParentTip, Upstream: testParentTip, Relation: fabriclayout.ParentEqual}, nil
		},
		TaskHead:        func() (string, error) { return "task-head", nil },
		QueueRunID:      func() (string, error) { return "seeded-1", nil },
		BuildChain:      chainLandingAt("landing-commit"),
		MergeRecordPath: recordPath,
		PullRequest:     PullRequestDeps{CommitRecord: (&commitRecorder{}).commit},
	}
}

// chainLandingAt returns a BuildChain seam that lands each link at commit.
func chainLandingAt(commit string) func(string, []fabricengine.ChainLink) (fabricengine.ChainResult, error) {
	return func(_ string, links []fabricengine.ChainLink) (fabricengine.ChainResult, error) {
		var result fabricengine.ChainResult
		for _, link := range links {
			result.Commits = append(result.Commits, fabricengine.ChainCommit{Slug: link.Slug, Commit: commit})
		}
		return result, nil
	}
}

// heldChain is a BuildChain seam over a base that holds the work of every link.
func heldChain(_ string, links []fabricengine.ChainLink) (fabricengine.ChainResult, error) {
	var result fabricengine.ChainResult
	for _, link := range links {
		result.Held = append(result.Held, link.Slug)
	}
	return result, nil
}

// testParentTip is the parent branch tip that the test Deps' merge record names and its tip reads report.
const testParentTip = "parent-tip"

// writeSummary writes a well-formed summary artifact at path.
func writeSummary(t *testing.T, path, title, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(fmt.Sprintf("# %s\n\n%s\n", title, body)), 0o644); err != nil {
		t.Fatalf("write summary.md: %v", err)
	}
}

// resolved returns the result of a merge that left no conflict.
func resolved(alreadyUpToDate bool) mergeresolve.Result {
	return mergeresolve.Result{Outcome: mergeresolve.OutcomeResolved, AlreadyUpToDate: alreadyUpToDate}
}

// scriptedResolver returns results[i] on the i-th Resolve call, clamped to the last entry.
type scriptedResolver struct {
	results []mergeresolve.Result
	calls   int
}

func (r *scriptedResolver) Resolve(context.Context, string, string) (mergeresolve.Result, error) {
	idx := r.calls
	r.calls++
	if idx >= len(r.results) {
		idx = len(r.results) - 1
	}
	return r.results[idx], nil
}

// tipRecordingResolver records the tip of every merge of the parent and answers each as merged.
type tipRecordingResolver struct {
	tips []string
	// local, when set, is the local parent branch's head, which a merge of "" brings in.
	local *string
	// merged is the parent commit the last merge brought in.
	merged string
}

func (r *tipRecordingResolver) Resolve(_ context.Context, _, tip string) (mergeresolve.Result, error) {
	r.tips = append(r.tips, tip)
	r.merged = tip
	if tip == "" && r.local != nil {
		r.merged = *r.local
	}
	return resolved(false), nil
}

// recordingParentMerger is a fake parent merger.
// Each `MoveCodeTo` call records its base and tip.
// It returns the scripted result for its turn, and the last entry once the script runs out,
// so a test can script a first-attempt failure followed by a second-attempt success.
// With no script, every call moves the parent.
type recordingParentMerger struct {
	calls   []moveCall
	results []moveResult
	// headSHA and headErr script HeadSHA's return.
	headSHA string
	headErr error
	// branchErr, when set, is CurrentBranch's error; otherwise the checkout is on "main".
	branchErr error
	// preMergeHeadSHA, when non-nil, is the parent head `HeadSHA` returns before any move.
	preMergeHeadSHA *string
	// order, when non-nil, receives "move" and "fast-forward" as those calls happen,
	// so a test can assert their order against other seams that append to the same slice.
	order *[]string
	// midMerge is what MidMerge returns.
	midMerge fabriclayout.MidMergeState
	// ffResult and ffErr script FastForwardPair's return.
	ffResult fabriclayout.FastForwardResult
	ffErr    error
	// onFastForward, when set, runs on each FastForwardPair call, so a test can move the head it fast-forwards.
	onFastForward func()
}

// moveCall is the base and tip of one `MoveCodeTo` call.
type moveCall struct {
	base, tip string
}

// moveResult is the answer scripted for one `MoveCodeTo` call.
// The zero value is a parent whose head is not the call's base.
type moveResult struct {
	moved bool
	err   error
}

// MoveCodeTo records the call and returns the answer scripted for it.
func (m *recordingParentMerger) MoveCodeTo(base, tip string) (bool, error) {
	idx := len(m.calls)
	m.calls = append(m.calls, moveCall{base: base, tip: tip})
	if m.order != nil {
		*m.order = append(*m.order, "move")
	}
	if len(m.results) == 0 {
		return true, nil
	}
	result := m.results[min(idx, len(m.results)-1)]
	return result.moved, result.err
}

func (m *recordingParentMerger) HeadSHA() (string, error) {
	if len(m.calls) == 0 && m.preMergeHeadSHA != nil {
		return *m.preMergeHeadSHA, nil
	}
	return m.headSHA, m.headErr
}

func (m *recordingParentMerger) CurrentBranch() (string, error) { return "main", m.branchErr }

func (m *recordingParentMerger) CodeDivergedWayForward(branch string) (string, error) {
	return "merge origin's " + branch, nil
}

func (m *recordingParentMerger) CodePushStep() (string, error) { return "the push", nil }

func (m *recordingParentMerger) MidMerge() (fabriclayout.MidMergeState, error) {
	return m.midMerge, nil
}

func (m *recordingParentMerger) CodeDirtyPaths() (string, []string, error) { return "", nil, nil }

func (m *recordingParentMerger) FastForwardPair(fabricengine.SyncOptions) (fabriclayout.FastForwardResult, error) {
	if m.order != nil {
		*m.order = append(*m.order, "fast-forward")
	}
	if m.onFastForward != nil {
		m.onFastForward()
	}
	return m.ffResult, m.ffErr
}

// requireFinalizeReason returns the stuck reason carried on ptr, failing the test when it is empty.
func requireFinalizeReason(t *testing.T, ptr shedengine.OutputPointer) string {
	t.Helper()
	if ptr.Reason == "" {
		t.Fatal("OutputPointer.Reason is empty; want the producer's stuck reason")
	}
	return ptr.Reason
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
	// codeFiles are the texts CodeFileAt answers, each under "commit:path".
	codeFiles map[string]string
}

// newFinalizeGateFixture returns a fixture with a passing gate, a configured fixer, task head "t2", row entry 1
// and a parent pair that every landing moves.
// Each passed or failed verify writes a log whose tier line reports one failure.
func newFinalizeGateFixture(t *testing.T) *finalizeGateFixture {
	t.Helper()
	deps := newTestDeps(t)
	stencilkit.SeedInto(t, deps.StencilsDir)
	fx := &finalizeGateFixture{
		gate:   newGateFixture(t, "finalize", "go test ./...", nil),
		seats:  &fakeFixerSeats{},
		merger: &recordingParentMerger{},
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
	deps.CodeFileAt = func(commit, path string) ([]byte, bool, error) {
		text, found := fx.codeFiles[commit+":"+path]
		return []byte(text), found, nil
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

// call returns the outcome and pointer of one Finalize call, and fails the test on an error.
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
	return filepath.Join(fx.deps.ScratchDir, "merge-fixer", finalizeName+"-fixer-report.md")
}

// turn scripts a fixer turn that writes content as its report.
// The turn also moves the task head to head, as a turn that commits does.
func (fx *finalizeGateFixture) turn(t *testing.T, content, head string) func() {
	t.Helper()
	return func() {
		writeSessionReport(t, fx.reportPath(), content)
		fx.head = head
	}
}

// reviewPath returns the path of the report the fix review session writes for Finalize.
func (fx *finalizeGateFixture) reviewPath() string {
	return filepath.Join(fx.deps.ScratchDir, "fix-review", finalizeName+"-fix-review.md")
}

// writeSessionReport writes content at path as a session does, with the folder of path made as its start makes it.
func writeSessionReport(t *testing.T, path, content string) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Errorf("make the report folder: %v", err)
		return
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Errorf("write the report: %v", err)
	}
}

// review scripts a fix review turn that writes content as its report.
func (fx *finalizeGateFixture) review(t *testing.T, content string) func() {
	t.Helper()
	return func() {
		writeSessionReport(t, fx.reviewPath(), content)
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

// fakeVerifyTree scripts both verifytree seams and records every call made through them.
type fakeVerifyTree struct {
	dirtyCalls  int
	dirtyScript [][]string
	dirtyErr    error

	verifyCalls int
	result      verifytree.Result
	verifyErr   error
	onVerify    func()

	// commands records every verify call in order.
	commands []string
	// writeLog, when set, makes each passed or failed call write `verify-<call>.log` to the verify directory.
	writeLog func(path string)
}

// dirtyAt scripts the dirty paths the i-th (zero-based) clean-tree check reports.
// Every other check reports a clean tree.
func (f *fakeVerifyTree) dirtyAt(i int, paths ...string) {
	for len(f.dirtyScript) <= i {
		f.dirtyScript = append(f.dirtyScript, nil)
	}
	f.dirtyScript[i] = paths
}

// dirty counts one clean-tree check and returns dirtyErr when set, otherwise the paths scripted for that check.
func (f *fakeVerifyTree) dirty(string) ([]string, error) {
	i := f.dirtyCalls
	f.dirtyCalls++
	if f.dirtyErr != nil {
		return nil, f.dirtyErr
	}
	if i < len(f.dirtyScript) {
		return f.dirtyScript[i], nil
	}
	return nil, nil
}

// verify records one verify call, runs a set onVerify and returns result and verifyErr.
// With writeLog set, a passed or failed result names the log written for it.
func (f *fakeVerifyTree) verify(_ context.Context, p verifytree.Paths, _ verifytree.Site, command string) (verifytree.Result, error) {
	f.verifyCalls++
	f.commands = append(f.commands, command)
	if f.onVerify != nil {
		f.onVerify()
	}
	result := f.result
	if f.writeLog != nil && (result.Status == verifytree.StatusPassed || result.Status == verifytree.StatusFailed) {
		result.Log = filepath.Join(p.Dir, fmt.Sprintf("verify-%d.log", f.verifyCalls))
		f.writeLog(result.Log)
	}
	return result, f.verifyErr
}

// gateFixture holds a gate for the row of gateKey, built over t.TempDir() paths with fake verifytree seams.
type gateFixture struct {
	gate  verifyGate
	fake  *fakeVerifyTree
	paths verifytree.Paths
}

// newGateFixture returns a fixture whose gate, for the row of gateKey, runs command and whose fake verify passes.
// A non-nil closureErr is the error the gate's command read returns.
func newGateFixture(t *testing.T, gateKey, command string, closureErr error) *gateFixture {
	t.Helper()
	root := t.TempDir()
	f := &gateFixture{
		fake:  &fakeVerifyTree{result: verifytree.Result{Status: verifytree.StatusPassed}},
		paths: verifytree.NewPaths(root, filepath.Join(root, "verify")),
	}
	f.gate = verifyGate{
		key:     gateKey,
		command: func(string) (string, error) { return command, closureErr },
		tiers:   fixedGateTiers,
		paths:   f.paths,
		dirty:   f.fake.dirty,
		verify:  f.fake.verify,
		now:     func() time.Time { return gateMarkStart },
	}
	return f
}

// gateLandingCall is the call a fixture renders for its gate, standing in for a configured one.
const gateLandingCall = "lym gate test --wait --tier 0 --tier 1 --all"

// fixedGateTierLists holds the tier list for each fixture gate; one gate's highest tier differs from its first.
var fixedGateTierLists = map[string][]int{"finalize": {0, 1}, "weave": {0}}

// fixedGateTiers returns a copy of the tier list for a named gate.
func fixedGateTiers(gate string) ([]int, error) {
	list, ok := fixedGateTierLists[gate]
	if !ok {
		return nil, fmt.Errorf("no fixed tier list for gate %q", gate)
	}
	return slices.Clone(list), nil
}

// gateMarkStart is the fixed instant the fixture's gate reads as now.
var gateMarkStart = time.Date(2026, 10, 3, 9, 15, 0, 0, time.UTC)

// writeVerifyLog makes each fake verify, passed or failed, write its log to the path it is given.
// It also names that path on the result.
func writeVerifyLog(t *testing.T, gate *gateFixture, log string) {
	t.Helper()
	gate.fake.writeLog = func(path string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(path, []byte(log), 0o644); err != nil {
			t.Error(err)
		}
	}
}
