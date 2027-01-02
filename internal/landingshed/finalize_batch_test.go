// finalize_batch_test.go covers the rules that take queued runs into a landing batch and leave one out of it.
// It also covers judging the batch gate's result and bisecting a failed chain to the run that fails it.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

func TestMemberMayLand_LeavesOutEveryCause(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	entry := func(state fabriclayout.EntryState) fabriclayout.OriginReport {
		return fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: "two", State: state}}}
	}
	tests := []struct {
		name  string
		facts memberFacts
		want  bool
	}{
		{"FixerChange", memberFacts{fixerChange: true}, false},
		{"OriginUnreachable", memberFacts{origin: fabriclayout.OriginReport{Unreachable: true}}, false},
		{"EntryEnded", memberFacts{origin: entry(fabriclayout.EntryEnded)}, false},
		{"EntryStopped", memberFacts{origin: entry(fabriclayout.EntryStopped)}, false},
		{"EntryOwnedElsewhere", memberFacts{origin: entry(fabriclayout.EntryOwnedElsewhere)}, false},
		{"TaskBranchBehindOrigin", memberFacts{origin: fabriclayout.OriginReport{Branches: []fabriclayout.BranchOutcome{
			{Slug: "two", Repo: fabriclayout.RepoCode, State: fabriclayout.BranchFastForward},
		}}}, false},
		{"ParentOwnedElsewhere", memberFacts{parentElsewhere: true}, false},
		{"LandBlocker", memberFacts{landBlockers: 1}, false},
		{"RunOwnedElsewhere", memberFacts{ownedElsewhere: true}, false},
		{"NeedsGitHubOnDisk", memberFacts{needsGitHub: true}, false},
		{"PullRequestOpens", memberFacts{pullRequest: PullRequestDecision{Open: true}}, false},
		{"PullRequestHalts", memberFacts{pullRequest: PullRequestDecision{Halt: "a pull request is required"}}, false},
		{"NoCause", memberFacts{
			origin: fabriclayout.OriginReport{
				Entries: []fabriclayout.EntryOutcome{{Slug: "two", State: fabriclayout.EntryActive}},
				Branches: []fabriclayout.BranchOutcome{
					{Slug: "two", Repo: fabriclayout.RepoRecords, State: fabriclayout.BranchFastForward},
					{Slug: "other", Repo: fabriclayout.RepoCode, State: fabriclayout.BranchFastForward},
					{Slug: "two", Repo: fabriclayout.RepoCode, State: fabriclayout.BranchAhead},
				},
			},
			pullRequest: PullRequestDecision{Reason: "pull request off"},
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.facts.slug = "two"
			if got := memberMayLand(tt.facts); got != tt.want {
				t.Errorf("memberMayLand(%+v) = %v; want %v", tt.facts, got, tt.want)
			}
		})
	}
}

func TestMemberStands_LeavesOutEveryCause(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	entry := landingqueue.Entry{Slug: "two", TaskHead: "head2"}
	tests := []struct {
		name  string
		facts standFacts
		want  bool
	}{
		{"NothingRead", standFacts{}, true},
		{"OwnerGone", standFacts{gone: true}, false},
		{"PauseCovers", standFacts{paused: true}, false},
		{"LandingHeld", standFacts{held: true}, false},
		{"TaskBranchMoved", standFacts{headRead: true, taskHead: "head3"}, false},
		{"TaskBranchEmptyHead", standFacts{headRead: true}, false},
		{"TaskBranchAtEntryHead", standFacts{headRead: true, taskHead: "head2"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := memberStands(entry, tt.facts); got != tt.want {
				t.Errorf("memberStands(%+v, %+v) = %v; want %v", entry, tt.facts, got, tt.want)
			}
		})
	}
}

func TestTakeBatchEntries_TakesStandingRunsInJoinOrder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	own := landingqueue.Entry{Slug: "own"}
	queued := func(slug string) landingqueue.Entry { return landingqueue.Entry{Slug: slug} }
	landed := landingqueue.Entry{Slug: "landed", Outcome: landingqueue.OutcomeLanded}
	failed := landingqueue.Entry{Slug: "failed", Outcome: landingqueue.OutcomeFailed}
	tests := []struct {
		name     string
		entries  []landingqueue.Entry
		notStand string
		want     []string
	}{
		{name: "OwnFirstThenJoinOrderUntilFull", entries: []landingqueue.Entry{queued("a"), own, queued("b"), queued("c")}, want: []string{"own", "a", "b"}},
		{name: "EntryWithOutcomeSkipped", entries: []landingqueue.Entry{landed, queued("a"), failed}, want: []string{"own", "a"}},
		{name: "RunThatDoesNotStandLeftOut", entries: []landingqueue.Entry{queued("a"), queued("b"), queued("c")}, notStand: "a", want: []string{"own", "b", "c"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stands := func(entry landingqueue.Entry) (bool, error) { return entry.Slug != tt.notStand, nil }
			taken, err := takeBatchEntries(own, tt.entries, 3, stands)
			if err != nil {
				t.Fatalf("takeBatchEntries() error = %v; want nil", err)
			}
			var got []string
			for _, entry := range taken {
				got = append(got, entry.Slug)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("takeBatchEntries() took %v; want %v", got, tt.want)
			}
		})
	}
}

func TestJudgeBatchGate_VerdictPerResult(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		result verifytree.Result
		reason string
		want   batchGateVerdict
	}{
		{"Passed", verifytree.Result{}, "", batchGatePassed},
		{"RunnerCrash", verifytree.Result{Cause: gateslot.CauseRunnerCrash}, "crashed", batchGateUnjudged},
		{"MemoryPressure", verifytree.Result{Cause: gateslot.CauseMemoryPressure}, "memory", batchGateUnjudged},
		{"ConfigRefused", verifytree.Result{Cause: gateslot.CauseConfigRefused}, "refused", batchGateUnjudged},
		{"MemoryPressureBesideOtherFailures", verifytree.Result{Cause: gateslot.CauseMemoryPressure, OtherFailuresStand: true}, "memory", batchGateUnjudged},
		{"UnjudgedBesideBudget", verifytree.Result{Cause: gateslot.CauseRunnerCrash, BudgetFindings: "pkg over budget"}, "crashed", batchGateUnjudged},
		{"BudgetOnly", verifytree.Result{BudgetFindings: "pkg over budget"}, "over budget", batchGateBudgetOnly},
		{"BudgetOnlyBesideATimeout", verifytree.Result{TimedOut: true, BudgetFindings: "pkg over budget"}, "timed out", batchGateBudgetOnly},
		{"TimedOut", verifytree.Result{TimedOut: true}, "timed out", batchGateBlames},
		{"BudgetBesideOtherFailures", verifytree.Result{BudgetFindings: "pkg over budget", OtherFailuresStand: true}, "failed", batchGateBlames},
		{"TestFailure", verifytree.Result{}, "failed", batchGateBlames},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := judgeBatchGate(tt.result, tt.reason); got != tt.want {
				t.Errorf("judgeBatchGate(%+v, %q) = %v; want %v", tt.result, tt.reason, got, tt.want)
			}
		})
	}
}

func TestLeadBatch_GatesTheChainAndActsOnItsVerdict(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const whole = "lym gate test --wait --tier 0 --all"
	inTier0 := gateslot.FailedTest{Tier: 0, Package: "example.com/m/a", Test: "TestA"}
	inTier2 := gateslot.FailedTest{Tier: 2, Package: "example.com/m/b", Test: "TestB"}
	rerun, err := gateslot.FailedTestsCall(runtime.GOOS, []gateslot.FailedTest{inTier0, inTier2})
	if err != nil {
		t.Fatal(err)
	}
	probe, err := gateslot.FailedTestsCall(runtime.GOOS, []gateslot.FailedTest{inTier0})
	if err != nil {
		t.Fatal(err)
	}
	wholePackage, err := gateslot.FailedTestsCall(runtime.GOOS, []gateslot.FailedTest{{Tier: 0, Package: inTier0.Package}})
	if err != nil {
		t.Fatal(err)
	}
	tier0Lines := []string{"tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestA:", "    a_test.go:3: got 1; want 2"}
	cutShort := failureReport(append(slices.Clone(tier0Lines), "  example.com/m/a"+gateslot.ReportCutShortSuffix)...)
	unrunRest := failureReport(append(slices.Clone(tier0Lines), "  "+gateslot.ReportUnrunLine([]string{"./nested/..."}))...)
	rerunWithRest, err := gateslot.FailedTestsCall(runtime.GOOS, []gateslot.FailedTest{inTier0, {Tier: 0, Package: "./nested/..."}})
	if err != nil {
		t.Fatal(err)
	}
	bothTiers := failureReport(append(slices.Clone(tier0Lines), "tier2 (exit 1), log /runs/c.log:", "  example.com/m/b TestB:", "    b_test.go:4: got 1; want 2")...)
	otherTest := failureReport("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestOther:", "    a_test.go:9: got 1; want 2")
	failing := verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1}
	passing := verifytree.Result{Status: verifytree.StatusPassed}
	crashed := verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 134, Cause: gateslot.CauseRunnerCrash}
	// refused is the log of a gate call the farm stopped before any run, which prints no summary line and no failure report.
	refused := `{"ok":false,"error":"the farm on septim takes no run of this hub: the farm runs lym build X and this hub's is build Y"}` + "\n"
	tests := []struct {
		name      string
		results   []verifytree.Result
		logs      []string
		wantCalls []string
		wantHalt  HaltKind
		wantWaits []time.Duration
		wantHeld  bool
		// wokeReads is how many reads, from the first on, find that the machine woke recently.
		wokeReads int
		// failedNotices is how many notices, from the first on, fail to go out.
		failedNotices int
		// wantNotices is how many notices are tried, the failed ones included.
		wantNotices int
		// wantCheckouts, when set, is the commits checked out for the gates, in order.
		wantCheckouts []string
		// leftRun adds a third run that is given an outcome after the batch was taken, with its gate watched.
		leftRun bool
	}{
		{
			name:      "ARunLeftOutBeforeTheChainLeavesTheWatchedGatesMark",
			results:   []verifytree.Result{crashed},
			logs:      []string{""},
			wantCalls: []string{whole},
			wantHalt:  HaltRunnerCrash,
			leftRun:   true,
		},
		{
			// The chain's gate and its rerun fail, the probe passes,
			// and a crash of the prefix's whole gate ends the call there.
			name:      "PrefixRunsTheWholeGateWhenTheProbeHoldsOnlyPartOfTheChainsFailures",
			results:   []verifytree.Result{failing, failing, passing, crashed},
			logs:      []string{bothTiers, failureReport(tier0Lines...), "", ""},
			wantCalls: []string{whole, rerun, probe, whole},
			wantHalt:  HaltRunnerCrash,
		},
		{
			// A pause stopped the command after it rewrote a tracked file, so the call finds the tree dirty.
			// The call is made again once the file is put back.
			name:      "DirtyResultOverTheGatesOwnChangesIsGatedAgain",
			results:   []verifytree.Result{{Status: verifytree.StatusDirty, Dirty: []string{"packages.lock.json"}}, failing, failing, passing, crashed},
			logs:      []string{"", bothTiers, failureReport(tier0Lines...), "", ""},
			wantCalls: []string{whole, whole, rerun, probe, whole},
			wantHalt:  HaltRunnerCrash,
		},
		{
			// A gate the farm refused blames no run: the same chain is gated again until a call judges code.
			// The outage outlasts the grace after a wake, so its one notice goes out late.
			name:        "ChainIsGatedAgainUntilACallJudgesCode",
			results:     []verifytree.Result{failing, failing, failing, failing, failing, crashed},
			logs:        []string{refused, refused, refused, refused, refused, ""},
			wantCalls:   []string{whole, whole, whole, whole, whole, whole},
			wantHalt:    HaltRunnerCrash,
			wantWaits:   []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute},
			wantHeld:    true,
			wokeReads:   2,
			wantNotices: 1,
		},
		{
			name:          "OutageNoticeThatFailsIsSentAgainAfterTheNextPauseAndThenNoMore",
			results:       []verifytree.Result{failing, failing, failing, crashed},
			logs:          []string{refused, refused, refused, ""},
			wantCalls:     []string{whole, whole, whole, whole},
			wantHalt:      HaltRunnerCrash,
			wantWaits:     []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute},
			wantHeld:      true,
			failedNotices: 1,
			wantNotices:   2,
		},
		{
			name:      "OutageThatEndsWithinTheGraceAfterAWakeSendsNoNotice",
			results:   []verifytree.Result{failing, failing, crashed},
			logs:      []string{refused, refused, ""},
			wantCalls: []string{whole, whole, whole},
			wantHalt:  HaltRunnerCrash,
			wantWaits: []time.Duration{2 * time.Minute, 4 * time.Minute},
			wantHeld:  true,
			wokeReads: 2,
		},
		{
			name:      "PrefixRunsTheWholeGateWhenTheProbeFailsOnAnotherTest",
			results:   []verifytree.Result{failing, failing, failing, crashed},
			logs:      []string{bothTiers, failureReport(tier0Lines...), otherTest, ""},
			wantCalls: []string{whole, rerun, probe, whole},
			wantHalt:  HaltRunnerCrash,
		},
		{
			// The leader's own prefix fails the chain's test, and so does the parent with no run on it.
			name:          "AFailureTheParentHasBlamesNoRun",
			results:       []verifytree.Result{failing, failing, failing, failing},
			logs:          []string{failureReport(tier0Lines...), failureReport(tier0Lines...), failureReport(tier0Lines...), failureReport(tier0Lines...)},
			wantCalls:     []string{whole, probe, probe, probe},
			wantHalt:      "parent-fails",
			wantCheckouts: []string{"second", "first", "base"},
		},
		{
			// The failed test ends its package's test binary on every run, so the chain's rerun runs the package whole.
			name:          "APanicTheParentHasBlamesNoRun",
			results:       []verifytree.Result{failing, failing, failing, failing},
			logs:          []string{cutShort, cutShort, cutShort, cutShort},
			wantCalls:     []string{whole, wholePackage, probe, probe},
			wantHalt:      "parent-fails",
			wantCheckouts: []string{"second", "first", "base"},
		},
		{
			// The chain's gate leaves a target unrun, and the failed test stops the rerun before that target again.
			name:          "AFailureTheParentHasBlamesNoRunWhenATargetStayedUnrun",
			results:       []verifytree.Result{failing, failing, failing, failing},
			logs:          []string{unrunRest, failureReport(tier0Lines...), failureReport(tier0Lines...), failureReport(tier0Lines...)},
			wantCalls:     []string{whole, rerunWithRest, probe, probe},
			wantHalt:      "parent-fails",
			wantCheckouts: []string{"second", "first", "base"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			queue := &landingqueue.Store{Dir: filepath.Join(dir, "queue"), Branch: "main", Alive: func(int, string) bool { return true }}
			for _, slug := range []string{"me", "other"} {
				if err := queue.Join(landingqueue.Entry{Slug: slug, TaskHead: "head-" + slug}); err != nil {
					t.Fatal(err)
				}
			}
			var calls, checkouts []string
			// waits holds one total per pause between two verify calls; waited counts the time slept since the last one.
			var waits []time.Duration
			var waited time.Duration
			endWait := func() {
				if waited > 0 {
					waits = append(waits, waited)
					waited = 0
				}
			}
			notices, wakeReads := 0, 0
			// Each verify rewrites a tracked file, as a package restore does with its lock file.
			rewritten := false
			verify := func(_ context.Context, _ verifytree.Paths, _ verifytree.Site, command string) (verifytree.Result, error) {
				if rewritten {
					t.Errorf("verify call %d ran over the file an earlier call rewrote; want it put back", len(calls))
				}
				rewritten = true
				endWait()
				call := min(len(calls), len(tt.results)-1)
				calls = append(calls, command)
				mark, found, err := queue.ReadGateMark()
				if err != nil || !found || !slices.Equal(mark.Members, []string{"me", "other"}) {
					t.Errorf("gate mark during verify call %d = %+v, found %v, %v; want one naming both runs", len(calls), mark, found, err)
				}
				result := tt.results[call]
				result.Log = filepath.Join(dir, fmt.Sprintf("verify-%d.log", call))
				if err := os.WriteFile(result.Log, []byte(tt.logs[call]), 0o644); err != nil {
					t.Errorf("write the verify log: %v", err)
				}
				return result, nil
			}
			fz := &Finalize{
				deps: Deps{
					Slug:         "me",
					GateKey:      "finalize",
					WorktreeRoot: dir,
					VerifyDir:    filepath.Join(dir, "verify"),
					RecordsDir:   filepath.Join(dir, "records"),
					ParentBranch: "main",
					Queue:        queue,
					Notify: func(string) error {
						notices++
						if notices <= tt.failedNotices {
							return errors.New("the mail queue is locked")
						}
						return nil
					},
					WokeRecently: func() bool { wakeReads++; return wakeReads <= tt.wokeReads },
					Gather: GatherDeps{Sleep: func(_ context.Context, wait time.Duration) error {
						waited += wait
						return nil
					}},
					Lock:          ParentLockDeps{Owner: func() (parentlock.Owner, error) { return parentlock.Owner{Slug: "me"}, nil }},
					VerifyCommand: func(string) (string, error) { return whole, nil },
					TaskHead:      func() (string, error) { return "task-head", nil },
					BuildChain: func(_ string, links []fabricengine.ChainLink) (fabricengine.ChainResult, error) {
						commits := map[string]string{"me": "first", "other": "second", "left": "third"}
						var built fabricengine.ChainResult
						for _, link := range links {
							built.Commits = append(built.Commits, fabricengine.ChainCommit{Slug: link.Slug, Commit: commits[link.Slug]})
						}
						return built, nil
					},
					Detach: DetachDeps{
						WriteMarker: func() error { return nil },
						Checkout:    func(commit string) error { checkouts = append(checkouts, commit); return nil },
						Discard:     func() ([]string, error) { rewritten = false; return []string{"packages.lock.json"}, nil },
						Restore:     func() error { return nil },
					},
				},
				gate:     verifyGate{verify: verify},
				resolver: &recordingResolver{result: resolved(true)},
			}
			fz.deps.MergeRecordPath = filepath.Join(dir, "merge-record.yaml")
			members := []batchMember{{entry: landingqueue.Entry{Slug: "me", TaskHead: "head-me"}}, {entry: landingqueue.Entry{Slug: "other", TaskHead: "head-other"}}}
			if tt.leftRun {
				left := landingqueue.Entry{Slug: "left", TaskHead: "head-left"}
				if err := queue.Join(left); err != nil {
					t.Fatal(err)
				}
				if err := queue.FailUntilRejoin(left.Slug, left.TaskHead); err != nil {
					t.Fatal(err)
				}
				members = append(members, batchMember{entry: left})
				fz.join.watch = []string{"me", "other", "left"}
			}

			settled, end := fz.leadBatch(context.Background(), &recordingParentMerger{headSHA: "base"}, members, "")
			endWait()

			if !settled || end == nil || end.out.HaltKind != string(tt.wantHalt) {
				t.Errorf("leadBatch() = %v, %+v; want a settled pass halting with kind %q", settled, end, tt.wantHalt)
			}
			if !slices.Equal(calls, tt.wantCalls) {
				t.Errorf("leadBatch() ran verify calls %q; want %q", calls, tt.wantCalls)
			}
			if tt.wantCheckouts != nil && !slices.Equal(checkouts, tt.wantCheckouts) {
				t.Errorf("leadBatch() checked out %q; want %q", checkouts, tt.wantCheckouts)
			}
			if mark, found, err := queue.ReadGateMark(); err != nil || found {
				t.Errorf("gate mark after leadBatch() = %+v, found %v, %v; want none", mark, found, err)
			}
			if !slices.Equal(waits, tt.wantWaits) {
				t.Errorf("leadBatch() waited %v; want %v", waits, tt.wantWaits)
			}
			if notices != tt.wantNotices {
				t.Errorf("leadBatch() tried %d notices; want %d", notices, tt.wantNotices)
			}
			for _, slug := range []string{"me", "other"} {
				entry, _, err := queue.Read(slug)
				if err != nil {
					t.Fatal(err)
				}
				if want := slug == "me" && tt.wantHeld; entry.Held != want {
					t.Errorf("queue entry of %s held = %v after leadBatch(); want %v", slug, entry.Held, want)
				}
				if entry.Outcome != "" {
					t.Errorf("queue entry of %s has outcome %q after leadBatch(); want none", slug, entry.Outcome)
				}
			}
		})
	}
}

func TestChainBisection_FindsFirstFailingCommit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		commits int
		// passes holds the prefix lengths the gate passes;
		// every other prefix fails.
		passes []int
		// leaderFirst makes the leader's own commit the first suspect.
		leaderFirst  bool
		wantGated    []int
		wantCulprit  int
		wantLandable int
	}{
		{"TwoCommitsSecondFails", 2, []int{1}, false, []int{1}, 1, 1},
		{"TwoCommitsFirstFails", 2, nil, false, []int{1}, 0, 0},
		{"FourCommitsThirdFails", 4, []int{1, 2}, false, []int{2, 3}, 2, 2},
		{"FourCommitsLastFails", 4, []int{1, 2, 3}, false, []int{2, 3}, 3, 3},
		{"FiveCommitsFirstFails", 5, nil, false, []int{2, 1}, 0, 0},
		{"EightCommitsSixthFails", 8, []int{1, 2, 3, 4, 5}, false, []int{4, 6, 5}, 5, 5},
		{"FiveCommitsSuspectLeaderFails", 5, nil, true, []int{1}, 0, 0},
		{"FiveCommitsSuspectLeaderPassesAndThirdFails", 5, []int{1, 2}, true, []int{1, 3, 2}, 2, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			bisection := newChainBisection(tt.commits, tt.leaderFirst)
			var gated []int
			for prefix, more := bisection.next(); more; prefix, more = bisection.next() {
				gated = append(gated, prefix)
				bisection.record(prefix, slices.Contains(tt.passes, prefix))
			}
			if !slices.Equal(gated, tt.wantGated) {
				t.Errorf("bisection of %d commits gated prefixes %v; want %v", tt.commits, gated, tt.wantGated)
			}
			if got := bisection.culprit(); got != tt.wantCulprit {
				t.Errorf("culprit() = %d; want %d", got, tt.wantCulprit)
			}
			if got := bisection.landable(); got != tt.wantLandable {
				t.Errorf("landable() = %d; want %d", got, tt.wantLandable)
			}
		})
	}
}
