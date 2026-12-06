// finalize_batch_test.go covers the rules that take queued runs into a landing batch and leave one out of it.
// It also covers judging the batch gate's result and bisecting a failed chain to the run that fails it.

package landingshed

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/landingqueue"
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
	errStand := errors.New("context canceled")
	tests := []struct {
		name      string
		entries   []landingqueue.Entry
		size      int
		notStand  []string
		failOn    string
		want      []string
		wantAsked []string
		wantErr   bool
	}{
		{
			name:      "OwnFirstThenJoinOrder",
			entries:   []landingqueue.Entry{queued("a"), own, queued("b")},
			size:      3,
			want:      []string{"own", "a", "b"},
			wantAsked: []string{"a", "b"},
		},
		{
			name:      "EntryWithOutcomeSkipped",
			entries:   []landingqueue.Entry{landed, queued("a"), failed},
			size:      3,
			want:      []string{"own", "a"},
			wantAsked: []string{"a"},
		},
		{
			name:      "OneRunLeftOutOthersTaken",
			entries:   []landingqueue.Entry{queued("a"), queued("b"), queued("c")},
			size:      3,
			notStand:  []string{"a"},
			want:      []string{"own", "b", "c"},
			wantAsked: []string{"a", "b", "c"},
		},
		{
			name:      "StopsAskingOnceFull",
			entries:   []landingqueue.Entry{queued("a"), queued("b"), queued("c")},
			size:      2,
			want:      []string{"own", "a"},
			wantAsked: []string{"a"},
		},
		{
			name:    "SizeOneTakesOwnAlone",
			entries: []landingqueue.Entry{queued("a")},
			size:    1,
			want:    []string{"own"},
		},
		{
			name:      "StandErrorReturned",
			entries:   []landingqueue.Entry{queued("a"), queued("b")},
			size:      3,
			failOn:    "a",
			wantAsked: []string{"a"},
			wantErr:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var asked []string
			stands := func(entry landingqueue.Entry) (bool, error) {
				asked = append(asked, entry.Slug)
				if entry.Slug == tt.failOn {
					return false, errStand
				}
				return !slices.Contains(tt.notStand, entry.Slug), nil
			}
			taken, err := takeBatchEntries(own, tt.entries, tt.size, stands)
			if tt.wantErr {
				if !errors.Is(err, errStand) {
					t.Errorf("takeBatchEntries() error = %v; want %v", err, errStand)
				}
			} else if err != nil {
				t.Fatalf("takeBatchEntries() error = %v; want nil", err)
			}
			var got []string
			for _, entry := range taken {
				got = append(got, entry.Slug)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("takeBatchEntries() took %v; want %v", got, tt.want)
			}
			if !slices.Equal(asked, tt.wantAsked) {
				t.Errorf("takeBatchEntries() asked stands of %v; want %v", asked, tt.wantAsked)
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
		{"RunnerCrash", verifytree.Result{RunnerCrash: true}, "crashed", batchGateUnjudged},
		{"MemoryPressure", verifytree.Result{MemoryPressure: true}, "memory", batchGateUnjudged},
		{"ConfigRefused", verifytree.Result{ConfigRefused: true}, "refused", batchGateUnjudged},
		{"MemoryPressureBesideOtherFailures", verifytree.Result{MemoryPressure: true, OtherFailuresStand: true}, "memory", batchGateUnjudged},
		{"UnjudgedBesideBudget", verifytree.Result{RunnerCrash: true, BudgetFindings: "pkg over budget"}, "crashed", batchGateUnjudged},
		{"BudgetOnly", verifytree.Result{BudgetFindings: "pkg over budget"}, "over budget", batchGateBudgetOnly},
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

// TestGateChainCommit_ProbeDecidesWhetherTheWholeGateRuns pins how a chain commit's gate acts on a probe of failed tests:
// a probe that fails on a probed test again stands for the gate, and no whole gate runs.
// Any other probe result, or no probe, runs the whole gate, whose result stands.
func TestGateChainCommit_ProbeDecidesWhetherTheWholeGateRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const whole = "lym gate test --wait --tier 0 --all"
	probe := testsProbe{
		call:  "lym gate test --wait --stop-on-fail --tier 0 example.com/m/a -- -run '^(TestA)$'",
		tests: []gateslot.FailedTest{{Tier: 0, Package: "example.com/m/a", Test: "TestA"}},
	}
	failing := verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1}
	passing := verifytree.Result{Status: verifytree.StatusPassed}
	probedFailure := failureReport("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestA:", "    a_test.go:3: got 1; want 2")
	otherFailure := failureReport("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestOther:", "    a_test.go:9: got 1; want 2")
	tests := []struct {
		name      string
		probe     testsProbe
		probeRun  verifytree.Result
		probeLog  string
		wholeRun  verifytree.Result
		wantCalls []string
		wantFails bool
	}{
		{name: "ProbeFailsAgain", probe: probe, probeRun: failing, probeLog: probedFailure, wholeRun: passing, wantCalls: []string{probe.call}, wantFails: true},
		{name: "ProbePasses", probe: probe, probeRun: passing, wholeRun: passing, wantCalls: []string{probe.call, whole}},
		{name: "ProbePassesWholeFails", probe: probe, probeRun: passing, wholeRun: failing, wantCalls: []string{probe.call, whole}, wantFails: true},
		{name: "ProbeFailsOnAnotherTest", probe: probe, probeRun: failing, probeLog: otherFailure, wholeRun: passing, wantCalls: []string{probe.call, whole}},
		{name: "NoProbe", wholeRun: passing, wantCalls: []string{whole}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			var calls, checkouts []string
			restores := 0
			verify := func(_ context.Context, _ verifytree.Paths, _ verifytree.Site, command string) (verifytree.Result, error) {
				calls = append(calls, command)
				result := tt.wholeRun
				if command == probe.call {
					result = tt.probeRun
				}
				if result.Status == verifytree.StatusFailed {
					result.Log = filepath.Join(dir, "verify.log")
					if err := os.WriteFile(result.Log, []byte(tt.probeLog), 0o644); err != nil {
						t.Errorf("write the verify log: %v", err)
					}
				}
				return result, nil
			}
			fz := &Finalize{
				deps: Deps{
					GateKey:       "finalize",
					WorktreeRoot:  dir,
					VerifyDir:     filepath.Join(dir, "verify"),
					ParentBranch:  "main",
					VerifyCommand: func(string) (string, error) { return whole, nil },
					TaskHead:      func() (string, error) { return "task-head", nil },
					Detach: DetachDeps{
						WriteMarker: func() error { return nil },
						Checkout:    func(commit string) error { checkouts = append(checkouts, commit); return nil },
						Restore:     func() error { restores++; return nil },
					},
				},
				gate: verifyGate{verify: verify},
			}

			_, reason, end := fz.gateChainCommit(context.Background(), "chain-commit", tt.probe)

			if end != nil {
				t.Fatalf("gateChainCommit() ending = %+v; want nil", end)
			}
			if (reason != "") != tt.wantFails {
				t.Errorf("gateChainCommit() reason = %q; want a failure reason = %v", reason, tt.wantFails)
			}
			if !slices.Equal(calls, tt.wantCalls) {
				t.Errorf("gateChainCommit() ran verify calls %q; want %q", calls, tt.wantCalls)
			}
			if !slices.Equal(checkouts, []string{"chain-commit"}) || restores != 1 {
				t.Errorf("gateChainCommit() checked out %q and restored %d times; want [chain-commit] and once", checkouts, restores)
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
		// passes holds the prefix lengths the gate passes; every other prefix fails.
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
