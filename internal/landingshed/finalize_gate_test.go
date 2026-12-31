// finalize_gate_test.go drives Finalize's landing gate and its finalize-mode merge fixer.

package landingshed

import (
	"context"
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
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

func TestFinalize_GateAndFixer(t *testing.T) {
	tiergate.Require(t, 0)
	failing := verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1}
	passing := verifytree.Result{Status: verifytree.StatusPassed}
	small := fabriclayout.LineChange{Lines: 3, Paths: []string{"a/a.go"}}
	overCap := fabriclayout.LineChange{Lines: 500, Paths: []string{"a/a.go"}}
	testFileEdit := fabriclayout.LineChange{Lines: 3, Paths: []string{"a/a_test.go"}}

	t.Run("a fixed tree is gated again under the lock, and a second failure gets the attempts left", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.fz.guard = newParentGuard(fx.deps)
		fx.lineChange = small
		fx.scriptGate(failing, passing, failing, passing)
		sessions := 0
		fx.seats.turns = []func(){func() {
			sessions++
			fx.turn(t, fixedReport, fmt.Sprintf("f%d", sessions))()
		}}

		outcome, ptr := fx.call(t)

		fx.requireLanded(t, outcome, ptr)
		var attempts []int
		for _, table := range fx.seats.tables {
			attempts = append(attempts, table.Gate[0].Attempts)
		}
		if fmt.Sprint(attempts) != "[2 1]" {
			t.Errorf("fixer gate attempts = %v; want [2 1]", attempts)
		}
		if got := strings.Join(fx.lineChangeCalls, ","); got != "t2..f1,f1..f2" {
			t.Errorf("LineChange calls = %q; want each fixer's own change, t2..f1,f1..f2", got)
		}
	})

	t.Run("a fixer's change on either side of a merge of the moved parent is reviewed whole once the gate passes", func(t *testing.T) {
		tests := []struct {
			name  string
			gates []verifytree.Result
			// lines is the size of each range the caps measure, against the fixture's cap of 50.
			lines int
			// wantReviewAt is the verify after which the one fix review runs.
			wantReviewAt int
		}{
			{"one turn over the caps that left the gate failing", []verifytree.Result{failing, failing, passing}, 500, 3},
			{"two turns under the caps", []verifytree.Result{failing, failing, failing, passing}, 30, 4},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.fz.guard = newParentGuard(fx.deps)
				tip := "p0"
				fx.fz.deps.ReadParentTips = func(bool) (fabriclayout.ParentTips, error) {
					return fabriclayout.ParentTips{Local: tip, Upstream: tip, Relation: fabriclayout.ParentEqual}, nil
				}
				fx.lineChange = fabriclayout.LineChange{Lines: tt.lines, Paths: []string{"a/a.go"}}
				fx.scriptGate(tt.gates...)
				scripted := fx.gate.fake.onVerify
				fx.gate.fake.onVerify = func() {
					scripted()
					if fx.gate.fake.verifyCalls == 2 {
						tip = "p1"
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
				fx.fz.guard = newParentGuard(fx.deps)
				// Calls 1 and 2 are the first pass;
				// call 3 merges with no lock after the fixer, and call 4 under it.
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
							// The failing gate makes the third fetch,
							// and the fourth opens the pass after the fixer.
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

	t.Run("an approval is recorded at the HEAD it judged and moves the baseline at the next merge", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.fz.guard = newParentGuard(fx.deps)
		fx.head = "f1"
		fx.lineChange = overCap
		fx.stopAfterMerge()
		fx.seed(t, FixerAttempts{Entry: 1, Spent: 1, Baseline: "t2"})
		fx.scriptGate(passing)
		fx.seats.reviewTurns = []func(){fx.review(t, approvedReview)}

		if _, _, err := fx.fz.Call(context.Background()); err == nil {
			t.Fatal("Call() error = nil; want the stop after the merge")
		}

		rec, found := fx.attempts(t)
		if !found || rec.Reviewed != "f1" || rec.Judged != "f1" || rec.Baseline != "f1" {
			t.Errorf("attempt record = %+v, %v; want Reviewed and Judged f1 and the baseline moved to f1 by the next merge", rec, found)
		}
	})

	t.Run("a gate call that shows no failed run lands nothing until a call under the lock judges the tree", func(t *testing.T) {
		tests := []struct {
			name         string
			log          string
			gates        []verifytree.Result
			wantWaited   time.Duration
			wantSessions int
		}{
			{"the farm refused the call", `{"error":"the farm on septim takes no run of this hub","ok":false}` + "\n", []verifytree.Result{failing, failing, passing}, 6 * time.Minute, 0},
			{"the gate process was killed mid-tier", "=== RUN   TestEatsAllMemory\n", []verifytree.Result{failing, passing}, 0, 1},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.fz.guard = newParentGuard(fx.deps)
				writeVerifyLog(t, fx.gate, tt.log)
				fx.lineChange = small
				fx.scriptGate(tt.gates...)
				fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}
				var waited time.Duration
				fx.fz.deps.Gather.Sleep = func(_ context.Context, d time.Duration) error {
					waited += d
					if _, found, err := fx.deps.Lock.Store.Read("main"); err != nil || !found {
						t.Errorf("parent lock held during the wait = %v, %v; want it held", found, err)
					}
					return nil
				}

				outcome, ptr := fx.call(t)

				fx.requireLanded(t, outcome, ptr)
				if waited != tt.wantWaited || len(fx.seats.tables) != tt.wantSessions {
					t.Errorf("waited = %s, fixer sessions = %d; want %s and %d", waited, len(fx.seats.tables), tt.wantWaited, tt.wantSessions)
				}
			})
		}
	})

	t.Run("a run's failure goes to the fixer only when the parent does not fail every one of its tests", func(t *testing.T) {
		failureA := []string{"  example.com/m/a TestA:", "    a_test.go:3: got 1; want 2"}
		failureB := []string{"  example.com/m/a TestB:", "    a_test.go:9: got 1; want 2"}
		both := slices.Concat(failureA, failureB)
		tier0 := func(lines ...[]string) []string {
			return slices.Concat(append([][]string{{"tier0 (exit 1), log /runs/a.log:"}}, lines...)...)
		}
		tierTwo := []string{"tier2 (exit 1), log /runs/c.log:", "  example.com/m/c TestC:", "    c_test.go:3: got 1; want 2"}
		subtestA := []string{"  example.com/m/a TestA/a:", "    a_test.go:3: got 1; want 2"}
		subtestB := []string{"  example.com/m/a TestA/b:", "    a_test.go:9: got 1; want 2"}
		twoTiers := slices.Concat(tier0(failureA), tierTwo)
		budgetTierOne := []string{"tier1 (exit 1), log /runs/b.log:", "  gate test: budget finding: example.com/m/b took too long"}
		tests := []struct {
			name string
			// first and rerun are what the gate's first run and its rerun of the failed tests report.
			first, rerun []string
			// onParent is what the failed tests report on the parent's tip.
			// onParentTierTwo is what those of tier2 report there.
			// An empty one is a pass.
			onParent, onParentTierTwo []string
			// parentUnjudged makes the runs on the parent's tip end with no verdict from the farm.
			parentUnjudged bool
			// wantHalt is the kind of the halt, empty for a run that lands after its fixer.
			wantHalt string
			// wantNamed are fragments of the halt's reason.
			wantNamed []string
		}{
			{name: "the parent fails them all", first: tier0(both), rerun: tier0(both), onParent: tier0(both),
				wantHalt: "parent-fails", wantNamed: []string{"example.com/m/a TestA", "example.com/m/a TestB"}},
			{name: "the parent fails only one of them", first: tier0(both), rerun: tier0(both), onParent: tier0(failureA)},
			{name: "the parent passes them", first: tier0(both), rerun: tier0(both)},
			{name: "the parent passes the test of a tier the rerun did not reach", first: twoTiers, rerun: tier0(failureA), onParent: tier0(failureA)},
			{name: "the parent fails the test of each tier, past a tier over its budget", first: slices.Concat(tier0(failureA), budgetTierOne, tierTwo), rerun: tier0(failureA),
				onParent: tier0(failureA), onParentTierTwo: tierTwo, wantHalt: "parent-fails", wantNamed: []string{"example.com/m/a TestA", "example.com/m/c TestC"}},
			{name: "a test the rerun passed is not asked of the parent", first: tier0(both), rerun: tier0(failureA), onParent: tier0(failureA),
				wantHalt: "parent-fails", wantNamed: []string{"example.com/m/a TestA"}},
			{name: "the parent fails another subtest", first: tier0(subtestB), rerun: tier0(subtestB), onParent: tier0(subtestA)},
			{name: "the run on the parent gets no verdict", first: tier0(both), rerun: tier0(both), parentUnjudged: true,
				wantHalt: "no-failing-run", wantNamed: []string{"`lym loom resume`"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.lineChange = small
				fx.fz.deps.VerifyCommand = func(string) (string, error) { return "go test ./...", nil }
				fx.fz.deps.VerifyDir = fx.gate.paths.Dir
				// checkedOut is the detached commit in the task worktree, empty on the task branch.
				checkedOut := ""
				var checkouts []string
				fx.fz.deps.Detach = DetachDeps{
					WriteMarker:  func() error { return nil },
					RemoveMarker: func() error { return nil },
					Checkout: func(commit string) error {
						checkedOut = commit
						checkouts = append(checkouts, commit)
						return nil
					},
					Discard: func() ([]string, error) { return nil, nil },
					Restore: func() error { checkedOut = ""; return nil },
				}
				var report []string
				gateRuns := 0
				fx.gate.fake.onVerify = func() {
					switch {
					case checkedOut != "" && strings.Contains(fx.gate.fake.commands[len(fx.gate.fake.commands)-1], "--tier 2"):
						report = tt.onParentTierTwo
					case checkedOut != "":
						report = tt.onParent
					case fx.head == "t2":
						gateRuns++
						report = tt.rerun
						if gateRuns == 1 {
							report = tt.first
						}
					default:
						report = nil
					}
					fx.gate.fake.result = passing
					if len(report) > 0 {
						fx.gate.fake.result = failing
					}
					if checkedOut != "" && tt.parentUnjudged {
						fx.gate.fake.result = verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1, Cause: gateslot.CauseFarmFault}
					}
				}
				fx.gate.fake.writeLog = func(path string) {
					if err := os.WriteFile(path, []byte(failureReport(report...)), 0o644); err != nil {
						t.Error(err)
					}
				}
				fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}

				outcome, ptr := fx.call(t)

				if len(checkouts) != 1 || checkouts[0] != testParentTip || checkedOut != "" {
					t.Errorf("commits checked out = %q, left at %q; want the parent's tip once and the task branch back", checkouts, checkedOut)
				}
				if tt.wantHalt == "" {
					fx.requireLanded(t, outcome, ptr)
					if got := fx.sessionRoles(); got != fixerRole {
						t.Errorf("sessions = %q; want one fixer", got)
					}
					return
				}
				fx.requireHaltNoLanding(t, outcome, ptr, append([]string{`parent branch "main"`}, tt.wantNamed...)...)
				if ptr.HaltKind != tt.wantHalt || TransientHalt(ptr.HaltKind) != tt.parentUnjudged || len(fx.seats.tables) != 0 {
					t.Errorf("halt kind = %q, sessions = %q; want the kind %q and no fixer", ptr.HaltKind, fx.sessionRoles(), tt.wantHalt)
				}
				if failure, found, err := verifytree.ReadLandingFailure(fx.gate.paths); err != nil || found {
					t.Errorf("landing failure record = %+v, %v, %v; want none left on the run", failure, found, err)
				}
			})
		}
	})

	t.Run("two turns each under the line cap but past it together are over the cap, measured from the entry's baseline", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.lineChange = fabriclayout.LineChange{Lines: 60, Paths: []string{"a/a.go"}}
		fx.scriptGate(failing, failing, passing)
		secondReport := fixedReport + "- b/b.go: waits for the reader,\n  since the test failed now and then\n"
		fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1"), fx.turn(t, secondReport, "f2")}
		fx.seats.reviewTurns = []func(){fx.review(t, approvedReview)}
		var message string
		fx.fz.deps.BuildChain = func(base string, links []fabricengine.ChainLink) (fabricengine.ChainResult, error) {
			message = links[0].Message
			return fx.deps.BuildChain(base, links)
		}

		outcome, ptr := fx.call(t)

		fx.requireLanded(t, outcome, ptr)
		wantFixes := "\n\n- c1 fixed the failing test\n- b/b.go: waits for the reader, since the test failed now and then\n\nCreated using"
		if !strings.Contains(message, wantFixes) {
			t.Errorf("landing message = %q; want it to list each turn's fixes once, as %q", message, wantFixes)
		}
		if got := strings.Join(fx.lineChangeCalls, ","); got != "t2..f2" {
			t.Errorf("LineChange calls = %q; want one over t2..f2, the entry's baseline to HEAD", got)
		}
		if got := fx.sessionRoles(); got != fixerRole+","+fixReviewRole {
			t.Errorf("sessions = %q; want the fixer's, then the fix review the over-cap change goes to", got)
		}
	})

	t.Run("an attempt record that does not decode halts before the gate", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		path := FixerAttemptsPath(fx.deps.RecordsDir, finalizeName)
		if err := os.WriteFile(path, []byte("{nope"), 0o644); err != nil {
			t.Fatal(err)
		}

		outcome, ptr := fx.call(t)

		fx.requireHaltNoLanding(t, outcome, ptr, path)
	})

	t.Run("a spent cap halts, and a resume over the failing gate halts again with no fixer", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.scriptGate(failing)
		fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1"), fx.turn(t, fixedReport, "f2")}

		for range 2 {
			outcome, ptr := fx.call(t)

			fx.requireHaltNoLanding(t, outcome, ptr)
			if rec, _ := fx.attempts(t); rec.Spent != 2 || rec.Halt != fixerHaltSpent || rec.FixerHead != "f2" {
				t.Errorf("attempt record = %+v; want both attempts spent, %q noted and the last turn's head f2", rec, fixerHaltSpent)
			}
		}
		if len(fx.seats.tables) != 1 {
			t.Errorf("sessions = %q; want the first call's fixer alone", fx.sessionRoles())
		}
	})

	t.Run("a fix over the caps goes to the fix review, and each rejection goes back to the fixer until the rounds run out", func(t *testing.T) {
		tests := []struct {
			name   string
			change fabriclayout.LineChange
			// codeFiles are the changed files' texts, each under "commit:path".
			codeFiles map[string]string
		}{
			{"past finalize_fix_max_lines", overCap, nil},
			{"a small change editing a test file", testFileEdit, nil},
			{
				"a small change loosening an assertion in a source file's test module",
				fabriclayout.LineChange{Lines: 2, Paths: []string{"src/lib.rs"}, AddedLines: []string{"        assert!(add(1, 2) > 0);"}},
				map[string]string{
					"t2:src/lib.rs": "#[cfg(test)]\nmod tests {\n    #[test]\n    fn adds() {\n        assert_eq!(add(1, 2), 3);\n    }\n}\n",
					"f1:src/lib.rs": "#[cfg(test)]\nmod tests {\n    #[test]\n    fn adds() {\n        assert!(add(1, 2) > 0);\n    }\n}\n",
				},
			},
			{
				"a small change removing a source file's test module",
				fabriclayout.LineChange{Lines: 2, Paths: []string{"src/lib.rs"}},
				map[string]string{"t2:src/lib.rs": "fn f() {}\n#[cfg(test)]\nmod tests {}\n", "f1:src/lib.rs": "fn f() {}\n"},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.lineChange, fx.codeFiles = tt.change, tt.codeFiles
				fx.scriptGate(failing, passing)
				fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}
				fx.seats.reviewTurns = []func(){fx.review(t, rejectedReview)}

				outcome, ptr := fx.call(t)

				fx.requireHaltNoLanding(t, outcome, ptr)
				if got, want := fx.sessionRoles(), strings.Join([]string{fixerRole, fixReviewRole, fixerRole, fixReviewRole}, ","); got != want {
					t.Fatalf("sessions = %q; want %q: the fixer, then each review with the fixer between", got, want)
				}
				if review := fx.seats.tables[1]; review.Values["baseline"] != "t2" || review.Values["head"] != "f1" {
					t.Errorf("fix review values = %v; want the fixer's commits t2..f1", review.Values)
				}
				if got := fx.seats.tables[2].Values["fix_review_path"]; got != fx.reviewPath() {
					t.Errorf("second fixer's fix_review_path = %q; want the rejected review %q", got, fx.reviewPath())
				}
				rec, _ := fx.attempts(t)
				if rec.Halt != fixerHaltReviewCapped || rec.ReviewRounds != 2 || rec.AcceptedHead != "" || len(rec.Findings) != 1 || rec.Findings[0] != "f1 loosens the assertion in a_test.go" {
					t.Errorf("attempt record = %+v; want %q noted after 2 rounds with the last review's finding open", rec, fixerHaltReviewCapped)
				}
				entries, err := os.ReadDir(filepath.Join(fx.deps.KeptDir, lymdirs.KeptLandingFixerDirName))
				if err != nil {
					t.Fatalf("read the kept landing reports: %v", err)
				}
				var kept []string
				for _, entry := range entries {
					kept = append(kept, entry.Name())
				}
				want := "Finalize-e1-fix-review-1.md,Finalize-e1-fix-review-2.md,Finalize-e1-fixer-1.md,Finalize-e1-fixer-2.md"
				if got := strings.Join(kept, ","); got != want {
					t.Errorf("kept landing reports = %q; want %q", got, want)
				}
			})
		}
	})

	t.Run("a fix review that ends with no approval of the tree lands nothing", func(t *testing.T) {
		tests := []struct {
			name string
			// report is what the review's turn writes;
			// empty writes none.
			report string
			// after, when set, runs once the report is written.
			after         func(fx *finalizeGateFixture)
			reviewTimeout bool
			// wantReviews is how many fix review sessions run, with no fixer between them.
			wantReviews int
		}{
			{name: "a session past its timeout", reviewTimeout: true, wantReviews: 2},
			{name: "a session that leaves no report", wantReviews: 2},
			{name: "a report with no known verdict", report: "verdict: maybe\n", wantReviews: 2},
			{name: "an approving session that dirties the tree", report: approvedReview, wantReviews: 1, after: func(fx *finalizeGateFixture) {
				fx.gate.fake.dirtyAt(fx.gate.fake.dirtyCalls, "a/a.go")
			}},
			{name: "an approving session that commits", report: approvedReview, wantReviews: 1, after: func(fx *finalizeGateFixture) { fx.head = "r1" }},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.lineChange = testFileEdit
				fx.scriptGate(failing, passing)
				fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}
				fx.seats.reviewTimeout = tt.reviewTimeout
				fx.seats.reviewTurns = []func(){func() {
					if tt.report != "" {
						fx.review(t, tt.report)()
					}
					if tt.after != nil {
						tt.after(fx)
					}
				}}

				outcome, ptr := fx.call(t)

				fx.requireHaltNoLanding(t, outcome, ptr)
				if got, want := fx.sessionRoles(), fixerRole+strings.Repeat(","+fixReviewRole, tt.wantReviews); got != want {
					t.Errorf("sessions = %q; want %q", got, want)
				}
			})
		}
	})

	t.Run("a session that fails to start returns a transient error and lands nothing", func(t *testing.T) {
		notStarted := fmt.Errorf("seat chair: %w", shuttleengine.ErrNotStarted)
		tests := []struct {
			name                     string
			startErr, reviewStartErr error
		}{
			{name: "the fix review", reviewStartErr: notStarted},
			{name: "the fixer", startErr: notStarted},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.lineChange = testFileEdit
				fx.scriptGate(failing, passing)
				fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}
				fx.seats.startErr, fx.seats.reviewStartErr = tt.startErr, tt.reviewStartErr

				_, _, err := fx.fz.Call(context.Background())

				if shedengine.TransientOf(err) != shedengine.TransientAgentStart {
					t.Fatalf("Call() error = %v; want one the transient mark classifies as %q", err, shedengine.TransientAgentStart)
				}
				if len(fx.merger.calls) != 0 {
					t.Errorf("parent-side merges = %d; want none after a failed start", len(fx.merger.calls))
				}
				if tt.startErr != nil {
					if rec, found := fx.attempts(t); !found || rec.Spent != 0 {
						t.Errorf("attempt record = %+v, %v; want the failed start's charge taken back", rec, found)
					}
				}
			})
		}
	})

	t.Run("a resume lands an over-cap change unreviewed only at the HEAD the fix review approved or the operator accepted", func(t *testing.T) {
		capped := FixerAttempts{Entry: 1, Spent: 1, Baseline: "t2", Halt: fixerHaltReviewCapped, ReviewRounds: 2, Findings: []string{"f1 loosens the assertion"}}
		acceptedAt := func(head string) FixerAttempts {
			rec := capped
			rec.AcceptedHead = head
			return rec
		}
		acceptedWithCarried := acceptedAt("f1")
		acceptedWithCarried.Baseline, acceptedWithCarried.Carried = "m0", []CommitRange{{From: "t2", To: "f0"}}
		tests := []struct {
			name string
			rec  FixerAttempts
			// mergeHead is the merge commit the resume's merge of a moved parent leaves; empty when the parent has not moved.
			mergeHead string
			// dirtyAfterMerge halts a first call on a dirty tree once it has merged, and the next call lands.
			dirtyAfterMerge bool
			// dirtyAfterVerify halts a first call on a dirty tree once its gate passed;
			// the parent moves after that halt, and the next call lands.
			dirtyAfterVerify bool
			// committedAfterHalt is the head a commit made after that halt leaves; empty when none is made.
			committedAfterHalt string
			gates              []verifytree.Result
			// reviews are the reports successive fix review sessions write.
			reviews   []string
			wantRoles []string
			// wantLineChanges are the ranges the fixer's change is measured over.
			wantLineChanges string
		}{
			{
				name: "approved at this HEAD", rec: FixerAttempts{Entry: 1, Spent: 1, Baseline: "t2", Reviewed: "f1"}, gates: []verifytree.Result{passing},
				wantLineChanges: "t2..f1",
			},
			{
				name: "approved at an earlier HEAD", rec: FixerAttempts{Entry: 1, Spent: 1, Baseline: "t2", Reviewed: "e9"}, gates: []verifytree.Result{passing},
				reviews: []string{approvedReview}, wantRoles: []string{fixReviewRole}, wantLineChanges: "t2..f1",
			},
			{name: "accepted at this HEAD", rec: acceptedAt("f1"), gates: []verifytree.Result{passing}, wantLineChanges: "t2..f1"},
			{
				name: "accepted at an earlier HEAD", rec: acceptedAt("e9"), gates: []verifytree.Result{passing},
				reviews: []string{approvedReview}, wantRoles: []string{fixReviewRole}, wantLineChanges: "t2..f1",
			},
			{
				name: "accepted at this HEAD, with a fixer change made after it", rec: acceptedAt("f1"), gates: []verifytree.Result{failing, passing},
				reviews: []string{approvedReview}, wantRoles: []string{fixerRole, fixReviewRole}, wantLineChanges: "t2..f2",
			},
			{name: "accepted at this HEAD, with the moved parent merged onto it", rec: acceptedAt("f1"), mergeHead: "m1", gates: []verifytree.Result{passing}},
			{name: "accepted at this HEAD, with a halt right after the moved parent is merged", rec: acceptedAt("f1"), mergeHead: "m1", dirtyAfterMerge: true, gates: []verifytree.Result{passing}},
			{
				name: "accepted at an earlier HEAD, with the moved parent merged onto this one", rec: acceptedAt("e9"), mergeHead: "m1", gates: []verifytree.Result{passing},
				reviews: []string{approvedReview}, wantRoles: []string{fixReviewRole}, wantLineChanges: "t2..f1",
			},
			{
				name: "neither, with the moved parent merged onto the change", rec: capped, mergeHead: "m1", gates: []verifytree.Result{passing},
				reviews: []string{approvedReview}, wantRoles: []string{fixReviewRole}, wantLineChanges: "t2..f1",
			},
			{
				name: "neither, with another halt before the moved parent is merged", rec: capped, mergeHead: "m1", dirtyAfterVerify: true, gates: []verifytree.Result{passing},
				reviews: []string{approvedReview}, wantRoles: []string{fixReviewRole}, wantLineChanges: "t2..f1",
			},
			{
				name: "neither, with a commit after another halt before the moved parent is merged", rec: capped, mergeHead: "m1", dirtyAfterVerify: true, committedAfterHalt: "x1", gates: []verifytree.Result{passing},
				reviews: []string{approvedReview}, wantRoles: []string{fixReviewRole}, wantLineChanges: "t2..x1",
			},
			{
				name: "accepted at this HEAD with a carried range, with a fixer change made after the merge", rec: acceptedWithCarried, mergeHead: "m1", gates: []verifytree.Result{failing, passing},
				reviews: []string{approvedReview}, wantRoles: []string{fixerRole, fixReviewRole}, wantLineChanges: "m1..f2",
			},
			{
				name: "neither, with a rejection first", rec: capped, gates: []verifytree.Result{passing},
				reviews: []string{rejectedReview, approvedReview}, wantRoles: []string{fixReviewRole, fixerRole, fixReviewRole}, wantLineChanges: "t2..f1,t2..f2",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newFinalizeGateFixture(t)
				fx.head = "f1"
				parentMoved := tt.mergeHead != "" && !tt.dirtyAfterVerify
				fx.fz.resolver = &countingResolver{onMerge: func(int) bool {
					if !parentMoved {
						return true
					}
					fx.head, parentMoved = tt.mergeHead, false
					return false
				}}
				fx.lineChange = overCap
				fx.seed(t, tt.rec)
				fx.scriptGate(tt.gates...)
				fx.seats.turns = []func(){fx.turn(t, fixedReport, "f2")}
				if len(tt.reviews) > 0 {
					fx.seats.reviewTurns = []func(){fx.reviewsInTurn(t, tt.reviews...)}
				}
				if tt.dirtyAfterMerge {
					// The second clean-tree check is the one after the merge-in.
					fx.gate.fake.dirtyAt(1, "stray.txt")
					if outcome, ptr := fx.call(t); outcome != shedengine.Stuck || !strings.Contains(ptr.Reason, "after the merge-in") {
						t.Fatalf("first Call() = %q, %+v; want Stuck after the merge-in", outcome, ptr)
					}
				}
				if tt.dirtyAfterVerify {
					scripted := fx.gate.fake.onVerify
					fx.gate.fake.onVerify = func() {
						scripted()
						fx.gate.fake.dirtyAt(fx.gate.fake.dirtyCalls, "stray.txt")
					}
					if outcome, ptr := fx.call(t); outcome != shedengine.Stuck || !strings.Contains(ptr.Reason, "after the verify") {
						t.Fatalf("first Call() = %q, %+v; want Stuck after the verify", outcome, ptr)
					}
					fx.gate.fake.onVerify = scripted
					parentMoved = true
					if tt.committedAfterHalt != "" {
						fx.head = tt.committedAfterHalt
					}
				}

				outcome, ptr := fx.call(t)

				fx.requireLanded(t, outcome, ptr)
				if got, want := fx.sessionRoles(), strings.Join(tt.wantRoles, ","); got != want {
					t.Errorf("sessions = %q; want %q", got, want)
				}
				if got := strings.Join(fx.lineChangeCalls, ","); got != tt.wantLineChanges {
					t.Errorf("LineChange calls = %q; want %q", got, tt.wantLineChanges)
				}
			})
		}
	})

	t.Run("a resume with a fix review's findings pending runs the fixer on them over a passing gate", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.head = "f1"
		fx.lineChange = small
		fx.seed(t, FixerAttempts{Entry: 1, Spent: 0, Baseline: "t2", FixReview: fx.reviewPath()})
		fx.scriptGate(passing)
		fx.seats.turns = []func(){fx.turn(t, fixedReport, "f2")}
		// The guard frees the lock for the fixer, so a second pass reads the record again.
		fx.fz.guard = newParentGuard(fx.deps)

		outcome, ptr := fx.call(t)

		fx.requireLanded(t, outcome, ptr)
		if fx.sessionRoles() != fixerRole {
			t.Fatalf("sessions = %q; want one fixer", fx.sessionRoles())
		}
		if got := fx.seats.tables[0].Values["fix_review_path"]; got != fx.reviewPath() {
			t.Errorf("fixer fix_review_path = %q; want the pending review %q", got, fx.reviewPath())
		}
	})

	t.Run("an escalate halts with nothing landed, and the resume keeps the entry's baseline", func(t *testing.T) {
		fx := newFinalizeGateFixture(t)
		fx.scriptGate(failing)
		fx.seats.turns = []func(){fx.turn(t, escalateReport, "f1")}
		outcome, ptr := fx.call(t)
		fx.requireHaltNoLanding(t, outcome, ptr, fx.reportPath())
		if rec, found := fx.attempts(t); !found || rec.Spent != 0 || rec.Halt != "" {
			t.Errorf("attempt record = %+v, %v; want the escalate's turn taken back and no halt noted", rec, found)
		}

		fx.fz.deps.EscalateJudgedFirst = true
		outcome, ptr = fx.call(t)

		if outcome != shedengine.Stuck || !ptr.Halt || !EscalateHalt(finalizeName, ptr.Reason) || HandsBack(finalizeName, ptr.Reason) {
			t.Errorf("Call() = %q, %+v; want an escalate halt that is no hand-back", outcome, ptr)
		}
		if len(fx.merger.calls) != 0 {
			t.Errorf("parent-side merges = %d; want none after an escalate", len(fx.merger.calls))
		}
		fx.fz.deps.EscalateJudgedFirst = false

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
}
