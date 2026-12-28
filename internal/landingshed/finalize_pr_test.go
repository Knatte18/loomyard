// finalize_pr_test.go covers Finalize's landing through the run's pull request over a fake GitHub:
// the decision under the lock, each way it lands or halts, and the merge on GitHub before the parent-side merge.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFinalize_PullRequest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	githubOrigin := Origin{URL: "https://github.com/acme/widgets.git", Upstream: true}
	const recordedURL = "https://github.com/acme/widgets/pull/7"
	const wantCredit = "Created using\n - LoomYard\n - Test Author <test@example.com>"
	const wantGitHubMerge = "Merge 7|task-head|true|A landing title (#7)|A landing body.\n\n" + wantCredit
	const wantCreate = "Create task-branch main|A landing title|A landing body.\n\n" + wantCredit
	statusScript := func(calls ...scriptedCall) map[string][]scriptedCall {
		return map[string][]scriptedCall{"Status": calls}
	}
	open := scriptedCall{status: pullrequest.Status{State: pullrequest.StateOpen}}
	closed := scriptedCall{status: pullrequest.Status{State: pullrequest.StateClosed}}
	merged := scriptedCall{status: pullrequest.Status{State: pullrequest.StateMerged}}
	mergedAt := func(head string) scriptedCall {
		return scriptedCall{status: pullrequest.Status{State: pullrequest.StateMerged, HeadSHA: head, Base: "main", MergeCommit: "merge-commit"}}
	}
	mergedElsewhere := mergedAt("task-head")
	mergedElsewhere.status.Base = "release"
	goneCode := fabriclayout.BranchOutcome{Slug: "me", Repo: fabriclayout.RepoCode, Branch: "task-branch", State: fabriclayout.BranchGone, WayForward: "publish the branch again"}
	divergedRecords := fabriclayout.BranchOutcome{Slug: "me", Repo: fabriclayout.RepoRecords, Branch: "task-records", State: fabriclayout.BranchDiverged, WayForward: "pull the records"}
	stoppedOn := func(branches ...fabriclayout.BranchOutcome) *fabriclayout.OriginReport {
		return &fabriclayout.OriginReport{Branches: branches, Entries: []fabriclayout.EntryOutcome{{Slug: "me", State: fabriclayout.EntryStopped, WayForward: branches[0].WayForward}}}
	}
	recordedBeam := &BeamPullRequest{Number: 7, URL: recordedURL}
	recorded := func(mutate ...func(*pullrequest.Record)) *pullrequest.Record {
		rec := &pullrequest.Record{Number: 7, URL: recordedURL}
		for _, m := range mutate {
			m(rec)
		}
		return rec
	}
	reviewEnded := func(r *pullrequest.Record) { r.ReviewEnded = true }
	// openedRecord is the record Finalize writes for a pull request it opens itself under a merge parent.
	openedRecord := &pullrequest.Record{Number: 7, URL: recordedURL, Base: "main", Head: "task-branch", GatedHead: "task-head", ReviewEnded: true}
	withContinue := func(r *pullrequest.Record) { r.Continue = true }
	mergeScript := func(open scriptedCall, calls ...scriptedCall) map[string][]scriptedCall {
		return map[string][]scriptedCall{"Status": {open}, "Merge": calls}
	}
	blocked := scriptedCall{status: pullrequest.Status{State: pullrequest.StateOpen, HeadSHA: "task-head", MergeableState: "blocked"}}

	tests := []struct {
		name string
		// mode is beam.pull_request for the landing run, as the Mode seam reads it.
		mode string
		// modeErr makes the Mode seam fail.
		modeErr   error
		origin    *Origin
		record    *pullrequest.Record
		scripts   map[string][]scriptedCall
		squashOff bool
		pushErr   error
		ffErr     error
		// parentMovesAtPush moves the parent while the first push of the task branch runs, after the gate.
		parentMovesAtPush bool
		// parentLeavesBranchAtPush takes the parent checkout off its branch during the push of the task branch.
		parentLeavesBranchAtPush bool
		// heldUpstreamMovesAtPush makes the parent hold the task's work.
		// Its upstream moves a commit ahead during the first push of the task branch.
		heldUpstreamMovesAtPush bool
		// taskMovesAtMerge commits on the task branch once GitHub merged the pull request.
		// The parent head moves as the parent pulls that merge.
		taskMovesAtMerge bool
		// wantSquashedMerges asserts every landing commit was asked to squash.
		wantSquashedMerges bool
		// wantTrueMerges asserts no landing commit was asked to squash.
		wantTrueMerges bool
		// parentOwnedElsewhere makes the owner checks under the lock find the parent owned by another machine.
		// The checks before the lock-free merge still find it owned here.
		parentOwnedElsewhere bool
		// wantRecord is the pull request record the landing must leave behind.
		wantRecord *pullrequest.Record
		// wantOwnerHalt makes the halt reason open with `OwnerHaltPrefix`.
		wantOwnerHalt bool
		// beam makes the run a beam's: its landing record is read,
		// and a spent one is dropped.
		beam bool
		// beamPR is the pull request the beam's landing record holds;
		// nil leaves none.
		beamPR *BeamPullRequest
		// commitsMissing lists the task commits the merged pull request lacks.
		commitsMissing []string
		// upstreamEqualsTask puts the local parent behind an upstream whose tree equals the task head's.
		upstreamEqualsTask bool
		// noMergeIn asserts a landing that merges nothing into the task worktree and reads no pull-request mode.
		noMergeIn bool
		// mergeUnheld leaves the local parent without the pull request's merge commit.
		mergeUnheld bool
		// reconcile is what the run-scope origin reconcile reports;
		// nil wires none.
		reconcile *fabriclayout.OriginReport
		// stopsInChecks asserts a call that ends before any merge-in and before the pull-request mode is read.
		stopsInChecks bool
		// description replaces the body of the change description, and an empty one keeps the fixture's.
		description string

		wantOutcome  shedengine.Outcome
		wantHalt     bool
		wantReason   []string
		wantErr      bool
		wantCalls    []string
		wantOrder    string
		wantMerges   int
		wantNoRecord bool
		// wantRecordKept asserts the record's file is still there.
		wantRecordKept bool
		// commitErr is what the CommitRecord seam fails with.
		commitErr error
		// wantCommits is how many times the landing commits the record.
		wantCommits int
	}{
		{
			name: "AFailedModeLookupHaltsNamingTheErrorAndTheFixBehindTheLandingPrefix", modeErr: errors.New("bad yaml"),
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"beam.pull_request for this landing could not be read", "bad yaml", "lym config beam", "in the prime's worktree", "run_settings", "lym loom resume"},
		},
		{
			name: "AResolverHaltIsStuckBehindTheLandingPrefix", mode: "trail", origin: &Origin{},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"lym loom resume"},
		},
		{
			name: "NoClosesAnOpenRecordedPullRequestRemovesTheRecordAndMergesLocally", mode: "off", record: recorded(), scripts: statusScript(open), wantCommits: 1,
			wantOutcome: shedengine.Done, wantMerges: 1, wantNoRecord: true, wantOrder: "move",
			wantCalls: []string{"RequiresPullRequest main", "Status 7", "Close 7 lym closed this pull request: pull request off: beam.pull_request for this landing is off"},
		},
		{
			name: "AnOffParentWhoseBranchRulesRequireAPullRequestMergesTheRecordedOneOnGitHub", mode: "off", record: recorded(),
			scripts:     map[string][]scriptedCall{"RequiresPullRequest": {{found: true}}, "Status": {open}, "Merge": {{}}},
			wantOutcome: shedengine.Done, wantOrder: "task-push,fast-forward",
			wantCalls: []string{"RequiresPullRequest main", "Status 7", "Status 7", wantGitHubMerge},
		},
		{
			name: "AnUnreadableParentRuleWithARecordedPullRequestHaltsClosesNothingAndKeepsTheRecord", mode: "off", record: recorded(),
			scripts:     map[string][]scriptedCall{"RequiresPullRequest": {{err: githubErrorResponse(http.StatusNotFound, "Not Found")}}},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"read GitHub's rules for the parent branch", "Not Found", "lym loom resume"},
			wantCalls: []string{"RequiresPullRequest main"}, wantRecordKept: true,
		},
		{
			name: "YesWithNoRecordHaltsNamingGotoPRReview", mode: "review",
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"has no pull request recorded", "lym loom goto PR-Review"},
		},
		{
			name: "AMergeParentWithNoRecordOpensThePullRequestAndSquashMergesItWhateverTheSquashSetting", mode: "trail", squashOff: true, wantCommits: 1,
			scripts:     map[string][]scriptedCall{"Create": {{ref: pullrequest.Ref{Number: 7, URL: recordedURL}}}, "Merge": {{}}},
			wantOutcome: shedengine.Done, wantOrder: "task-push,fast-forward", wantRecordKept: true,
			wantSquashedMerges: true, wantRecord: openedRecord,
			wantCalls: []string{"FindOpen task-branch main", wantCreate, wantGitHubMerge},
		},
		{
			name: "YesWithAClosedRecordWithoutTheOperatorsEndingHaltsNamingReopenAndCancel", mode: "review", record: recorded(withContinue), scripts: statusScript(closed),
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"reopen it on GitHub", "lym loom goto PR-Review", "lym batten cancel me"}, wantCalls: []string{"Status 7"},
		},
		{
			name: "TheOperatorsEndingOnAClosedPullRequestReopensItAndMergesOnGitHub", mode: "review", record: recorded(reviewEnded),
			scripts:     map[string][]scriptedCall{"Status": {closed}, "Merge": {{}}},
			wantOutcome: shedengine.Done, wantOrder: "reopen,task-push,fast-forward",
			wantCalls: []string{"Status 7", "Reopen 7", "Status 7", wantGitHubMerge},
		},
		{
			name: "AMergeParentReopensAClosedRecordedPullRequestWithNoOperatorEndingAfterTheTaskPush", mode: "trail", record: recorded(),
			scripts:     map[string][]scriptedCall{"Status": {closed}, "Merge": {{}}},
			wantOutcome: shedengine.Done, wantOrder: "task-push,reopen,fast-forward",
			wantCalls: []string{"Status 7", "Reopen 7", "Status 7", wantGitHubMerge},
		},
		{
			name: "AParentThatMovedSinceTheGateIsGatedAgainBeforeTheGitHubMergeWithNoSecondReopen", mode: "trail", record: recorded(), parentMovesAtPush: true,
			scripts:     map[string][]scriptedCall{"Status": {closed}, "Merge": {{}}},
			wantOutcome: shedengine.Done, wantOrder: "task-push,reopen,task-push,fast-forward",
			wantCalls: []string{"Status 7", "Reopen 7", "Status 7", "Status 7", wantGitHubMerge},
		},
		{
			name: "AParentCheckoutSwitchedSinceTheGateMakesNoGitHubMerge", mode: "review", record: recorded(), parentLeavesBranchAtPush: true,
			scripts:     statusScript(open),
			wantOutcome: shedengine.Stuck, wantReason: []string{`not on parent branch "main"`}, wantOrder: "task-push",
			wantCalls: []string{"Status 7", "Status 7"},
		},
		{
			name: "AParentHoldingTheWorkIsFetchedAndGatedAgainBeforeTheGitHubMerge", mode: "review", record: recorded(), heldUpstreamMovesAtPush: true,
			scripts:     mergeScript(open, scriptedCall{}),
			wantOutcome: shedengine.Done, wantOrder: "task-push,fast-forward,task-push,fast-forward",
			wantCalls: []string{"Status 7", "Status 7", "Status 7", wantGitHubMerge},
		},
		{
			name: "ATaskCommitAfterTheGitHubMergeIsGatedAndLandedAndTheDiffStartsWhereTheMergeDid", mode: "review", record: recorded(), taskMovesAtMerge: true,
			scripts:     mergeScript(open, scriptedCall{}),
			wantOutcome: shedengine.Done, wantMerges: 1, wantOrder: "task-push,fast-forward,move",
			wantCalls: []string{"Status 7", "Status 7", wantGitHubMerge},
		},
		{
			name: "AnOwnerHaltUnderAMergeParentReopensNothingOnGitHub", mode: "trail", record: recorded(), scripts: statusScript(closed), parentOwnedElsewhere: true,
			wantOutcome: shedengine.Stuck, wantHalt: true, wantOwnerHalt: true, wantReason: []string{"owned by machine"},
			wantOrder: "", wantCalls: []string{"Status 7"},
		},
		{
			name: "AMergeInModeLandsByATrueMergeWithNoPullRequestAndNoRuleRead", mode: "merge-in",
			wantOutcome: shedengine.Done, wantMerges: 1, wantTrueMerges: true, wantOrder: "move",
		},
		{
			name: "AMergedPullRequestMakesNoGitHubMergeAndLandsThroughTheParentSideMerge", mode: "review", record: recorded(), scripts: statusScript(merged),
			wantOutcome: shedengine.Done, wantMerges: 1, wantOrder: "move", wantCalls: []string{"Status 7"},
		},
		{
			name: "AMergedPullRequestWhoseBranchGitHubDeletedLands", mode: "review", record: recorded(),
			scripts: statusScript(merged), reconcile: stoppedOn(goneCode),
			wantOutcome: shedengine.Done, wantMerges: 1, wantOrder: "move", wantCalls: []string{"Status 7"},
		},
		{
			name: "ADescriptionWithATokenHaltsAndOpensNoPullRequest", mode: "trail", description: "The command printed " + madeUpToken,
			scripts:     map[string][]scriptedCall{"Create": {{ref: pullrequest.Ref{Number: 7, URL: recordedURL}}}, "Merge": {{}}},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"GitHub token", "line 1 of the body", "lym loom resume"},
		},
		{
			name: "AnOpenOnePushesMergesOnGitHubWithThePushedHeadAndFastForwards", mode: "review", squashOff: true, record: recorded(), scripts: mergeScript(open, scriptedCall{}),
			wantOutcome: shedengine.Done, wantOrder: "task-push,fast-forward",
			wantCalls: []string{"Status 7", "Status 7", strings.Replace(wantGitHubMerge, "|true|", "|false|", 1)},
		},
		{
			name: "ARefusedGitHubMergeHaltsNamingGitHubsMessageAndMergesNothing", mode: "review", record: recorded(),
			scripts: map[string][]scriptedCall{
				"Status": {open, blocked},
				"Merge":  {{err: &pullrequest.MergeRefusal{Kind: pullrequest.RefusalOther, Message: "Required status check is expected"}}},
			},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"Required status check is expected"},
			wantCalls: []string{"Status 7", "Status 7", wantGitHubMerge, "Status 7", "RequiredChecks main task-head"},
		},
		{
			name: "ATransientMergeFailureIsAnError", mode: "review", record: recorded(),
			scripts: mergeScript(open, scriptedCall{err: context.DeadlineExceeded}),
			wantErr: true, wantCalls: []string{"Status 7", "Status 7", wantGitHubMerge},
		},
		{
			name: "AFailingPushHaltsNamingFabricPushAndMergesNothing", mode: "review", record: recorded(), scripts: mergeScript(open, scriptedCall{}), pushErr: errors.New("rejected"),
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"rejected", "lym fabric push", "lym loom resume"}, wantOrder: "task-push", wantCalls: []string{"Status 7"},
		},
		{
			name: "AFailingFastForwardAfterTheMergeHaltsNamingLoomResume", mode: "review", record: recorded(), scripts: mergeScript(open, scriptedCall{}), ffErr: errors.New("not fast-forward"),
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"merged on GitHub", "not fast-forward", "lym loom resume"}, wantOrder: "task-push,fast-forward", wantCalls: []string{"Status 7", "Status 7", wantGitHubMerge},
		},
		{
			name: "ABeamsRecordedOpenPullRequestIsSquashMergedOnGitHubWithNoEditAndTheRecordDropsAfterTheLanding", mode: "off", squashOff: true,
			beam: true, beamPR: recordedBeam,
			scripts:     mergeScript(scriptedCall{status: pullrequest.Status{State: pullrequest.StateOpen, Body: "A body edited on GitHub"}}, scriptedCall{}),
			wantOutcome: shedengine.Done, wantSquashedMerges: true, wantOrder: "task-push,fast-forward,drop-record",
			wantCalls: []string{"Status 7", "Status 7", wantGitHubMerge},
		},
		{
			name: "ABeamsPullRequestMergedAtTheTaskHeadLandsWithNoMergeAndDropsTheRecord", mode: "off", noMergeIn: true,
			beam: true, beamPR: recordedBeam, scripts: statusScript(mergedAt("task-head")),
			wantOutcome: shedengine.Done, wantOrder: "drop-record", wantCalls: []string{"Status 7"},
		},
		{
			name: "AMergedPullRequestWhoseMergeTheParentLacksLandsThroughTheOrdinaryMerge", mode: "off", mergeUnheld: true,
			beam: true, beamPR: recordedBeam, scripts: statusScript(mergedAt("task-head")),
			wantOutcome: shedengine.Done, wantMerges: 1, wantOrder: "move,drop-record", wantCalls: []string{"Status 7", "Status 7"},
		},
		{
			name: "APullRequestMergedIntoAnotherBranchLandsThroughTheOrdinaryMerge", mode: "off",
			beam: true, beamPR: recordedBeam, scripts: statusScript(mergedElsewhere),
			wantOutcome: shedengine.Done, wantMerges: 1, wantOrder: "move,drop-record", wantCalls: []string{"Status 7", "Status 7"},
		},
		{
			name: "AnotherStopBesideTheDeletedCodeBranchStillStopsTheLanding", mode: "off", stopsInChecks: true,
			beam: true, beamPR: recordedBeam, scripts: statusScript(mergedAt("task-head")), reconcile: stoppedOn(goneCode, divergedRecords),
			wantOutcome: shedengine.Stuck, wantReason: []string{"origin reconcile stopped this run"}, wantCalls: []string{"Status 7"},
		},
		{
			name: "ABeamWithNoRecordedPullRequestWhoseTreeTheUpstreamHoldsLandsWithNoMergeAndNoPullRequest", mode: "trail", noMergeIn: true,
			beam: true, upstreamEqualsTask: true,
			wantOutcome: shedengine.Done, wantOrder: "fast-forward",
		},
		{
			name: "AMergeAtAnotherHeadLackingATaskCommitUnderOnLandsLocallyAndDropsTheRecord", mode: "review",
			beam: true, beamPR: recordedBeam, commitsMissing: []string{"abc1234 a late commit"}, scripts: statusScript(mergedAt("older-head")),
			wantOutcome: shedengine.Done, wantMerges: 1, wantOrder: "commits-missing,commits-missing,move,drop-record",
			wantCalls: []string{"Status 7", "Status 7", "RequiresPullRequest main"},
		},
		{
			name: "ABeamsClosedPullRequestHaltsNamingTheOperatorReopeningItAndLoomResume", mode: "review",
			beam: true, beamPR: recordedBeam, scripts: statusScript(closed),
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"reopens it on GitHub", "lym loom resume"},
			wantCalls: []string{"Status 7", "Status 7"},
		},
		{
			name: "AFailingCommitOfTheOpenedRecordIsAnErrorStopWithNoGitHubMerge", mode: "trail",
			scripts:   map[string][]scriptedCall{"Create": {{ref: pullrequest.Ref{Number: 7, URL: recordedURL}}}},
			commitErr: errors.New("push stopped"),
			wantErr:   true, wantCommits: 1,
			wantCalls: []string{"FindOpen task-branch main", wantCreate},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var order []string
			// The pull request on the fake GitHub holds the text this landing yields, unless a row's script says otherwise.
			api := &fakePullRequestAPI{scripts: tt.scripts, title: "A landing title", body: "A landing body.\n\n" + wantCredit}
			mergedOnGitHub := false
			api.onCall = func(method string) {
				switch method {
				case "Reopen":
					order = append(order, "reopen")
				case "Merge":
					mergedOnGitHub = true
				}
			}
			merger := &recordingParentMerger{headSHA: "parent-1", order: &order, ffErr: tt.ffErr}
			deps := newTestDeps(t)
			// The parent holds the gated task head once GitHub merged the pull request.
			var links []fabricengine.ChainLink
			deps.BuildChain = func(base string, chain []fabricengine.ChainLink) (fabricengine.ChainResult, error) {
				links = append(links, chain...)
				if mergedOnGitHub && chain[0].TaskHead == "task-head" {
					return heldChain(base, chain)
				}
				return chainLandingAt("landing-commit")(base, chain)
			}
			var landedFrom string
			deps.RecordLandedSize = func(from, _ string) error {
				landedFrom = from
				return nil
			}
			if tt.taskMovesAtMerge {
				deps.TaskHead = func() (string, error) {
					if mergedOnGitHub {
						return "late-head", nil
					}
					return "task-head", nil
				}
				merger.onFastForward = func() { merger.headSHA = "parent-2" }
			}
			upstreamAhead, pushes := false, 0
			if tt.heldUpstreamMovesAtPush {
				deps.ParentHoldsTaskWork = func() (bool, error) { return true, nil }
				deps.ReadParentTips = func(bool) (fabriclayout.ParentTips, error) {
					relation := fabriclayout.ParentEqual
					if upstreamAhead {
						relation = fabriclayout.ParentBehind
					}
					return fabriclayout.ParentTips{Local: testParentTip, Upstream: testParentTip, Relation: relation}, nil
				}
				merger.onFastForward = func() {
					if upstreamAhead {
						upstreamAhead, merger.headSHA = false, "parent-2"
					}
				}
			}
			if tt.description != "" {
				writeSummary(t, deps.DescriptionPath, "A landing title", tt.description)
			}
			deps.Slug = "me"
			deps.Config.Squash = !tt.squashOff
			if tt.upstreamEqualsTask {
				deps.ReadParentTips = func(bool) (fabriclayout.ParentTips, error) {
					return fabriclayout.ParentTips{Local: testParentTip, Upstream: "upstream-tip", Relation: fabriclayout.ParentBehind}, nil
				}
				deps.ChangedPaths = func(from, to string) ([]string, error) {
					if from != "upstream-tip" || to != "task-head" {
						t.Errorf("ChangedPaths(%q, %q); want the upstream tip compared with the task head", from, to)
					}
					return nil, nil
				}
			}
			if tt.parentOwnedElsewhere {
				ownerReads := 0
				deps.ParentOwner = func() (ParentOwnership, error) {
					if ownerReads++; ownerReads == 1 {
						return ParentOwnership{Here: true}, nil
					}
					return ParentOwnership{Owner: "other-machine"}, nil
				}
			}
			dir := t.TempDir()
			now := prReviewFixtureNow
			origin := githubOrigin
			if tt.origin != nil {
				origin = *tt.origin
			}
			lockHeld := func() bool {
				rec, found, _ := deps.Lock.Store.Read("main")
				return found && rec.Owner.Slug == "me"
			}
			modeRead, lockHeldAtMode, lockHeldAtParent := false, false, false
			commits := &commitRecorder{err: tt.commitErr}
			deps.PullRequest = PullRequestDeps{
				RecordPath:     filepath.Join(dir, "pull-request.json"),
				RecordLockPath: filepath.Join(dir, "pull-request.lock"),
				CommitRecord:   commits.commit,
				Mode: func() (string, error) {
					modeRead, lockHeldAtMode = true, lockHeld()
					return tt.mode, tt.modeErr
				},
				CommitsMissing: func(string, string) ([]string, error) {
					order = append(order, "commits-missing")
					return tt.commitsMissing, nil
				},
				Origin:         func() (Origin, error) { return origin, nil },
				TaskHasCommits: func() (bool, error) { return true, nil },
				API:            func(string) (pullrequest.API, error) { return api, nil },
				PushTask: func() error {
					order = append(order, "task-push")
					if tt.parentMovesAtPush {
						merger.headSHA = "parent-2"
					}
					if tt.parentLeavesBranchAtPush {
						merger.branchErr = errors.New("HEAD is detached")
					}
					pushes++
					upstreamAhead = tt.heldUpstreamMovesAtPush && pushes == 1
					return tt.pushErr
				},
				Now: func() time.Time { return now },
				Sleep: func(_ context.Context, d time.Duration) error {
					now = now.Add(d)
					return nil
				},
			}
			if tt.reconcile != nil {
				deps.Reconcile = func() (fabriclayout.OriginReport, error) {
					report := *tt.reconcile
					report.Entries = slices.Clone(report.Entries)
					return report, nil
				}
			}
			if tt.beam {
				deps.IsAncestor = func(sha, ref string) (bool, error) {
					return !tt.mergeUnheld && sha == "merge-commit" && ref == "refs/heads/main", nil
				}
				deps.PullRequest.BeamRecord = func() (BeamPullRequest, bool, error) {
					if tt.beamPR == nil {
						return BeamPullRequest{}, false, nil
					}
					return *tt.beamPR, true, nil
				}
				deps.PullRequest.DropBeamRecord = func() error {
					order = append(order, "drop-record")
					return nil
				}
			}
			if tt.record != nil {
				if err := pullrequest.WriteRecord(deps.PullRequest.RecordPath, deps.PullRequest.RecordLockPath, *tt.record); err != nil {
					t.Fatalf("write record: %v", err)
				}
			}
			res := &recordingResolver{result: mergeresolve.Result{Outcome: mergeresolve.OutcomeResolved}}
			fz := &Finalize{deps: deps, resolver: res, guard: newParentGuard(deps), parentOpener: func() (parentMerger, error) {
				lockHeldAtParent = lockHeld()
				return merger, nil
			}}

			outcome, pointer, err := fz.Call(context.Background())

			if (err != nil) != tt.wantErr {
				t.Fatalf("Call() error = %v; want error %v", err, tt.wantErr)
			}
			if err == nil {
				if outcome != tt.wantOutcome || pointer.Halt != tt.wantHalt {
					t.Fatalf("Call() = %q, halt %v; want %q, halt %v (reason %q)", outcome, pointer.Halt, tt.wantOutcome, tt.wantHalt, pointer.Reason)
				}
				wantPrefix := LandingStopPrefix
				if tt.wantOwnerHalt {
					wantPrefix = OwnerHaltPrefix
				}
				if tt.wantHalt && !strings.HasPrefix(pointer.Reason, wantPrefix) {
					t.Errorf("Call() reason %q does not open with %q", pointer.Reason, wantPrefix)
				}
				for _, want := range tt.wantReason {
					if !strings.Contains(pointer.Reason, want) {
						t.Errorf("Call() reason %q lacks %q", pointer.Reason, want)
					}
				}
			}
			if diff := cmp.Diff(tt.wantCalls, api.calls); diff != "" {
				t.Errorf("GitHub calls mismatch (-want +got):\n%s", diff)
			}
			if tt.wantOrder != "" {
				if got := strings.Join(order, ","); got != tt.wantOrder {
					t.Errorf("call order = %q; want %q", got, tt.wantOrder)
				}
			}
			if len(merger.calls) != tt.wantMerges {
				t.Errorf("parent-side merges = %d; want %d", len(merger.calls), tt.wantMerges)
			}
			if commits.calls != tt.wantCommits {
				t.Errorf("record commits = %d; want %d", commits.calls, tt.wantCommits)
			}
			if (tt.wantSquashedMerges || tt.wantTrueMerges) && len(links) == 0 {
				t.Error("no landing commit was asked for; want one")
			}
			if tt.taskMovesAtMerge && (len(links) == 0 || links[len(links)-1].TaskHead != "late-head" || landedFrom != "parent-1") {
				t.Errorf("landing commits asked for = %+v, landed diff from %q; want the last over late-head and the diff from parent-1", links, landedFrom)
			}
			for i, link := range links {
				if tt.wantSquashedMerges && link.TrueMerge {
					t.Errorf("landing commit %d TrueMerge = true; want a squash", i)
				}
				if tt.wantTrueMerges && !(link.TrueMerge && link.MergeTask) {
					t.Errorf("landing commit %d = %+v; want a true merge of a merge task", i, link)
				}
			}
			if tt.wantRecord != nil {
				got, found, rerr := pullrequest.ReadRecord(deps.PullRequest.RecordPath, deps.PullRequest.RecordLockPath)
				key := func(r pullrequest.Record) string {
					return fmt.Sprintf("%d|%s|%s|%s|%s|%t", r.Number, r.URL, r.Base, r.Head, r.GatedHead, r.ReviewEnded)
				}
				if rerr != nil || !found || key(got) != key(*tt.wantRecord) {
					t.Errorf("ReadRecord() = %q, found %v, error %v; want %q", key(got), found, rerr, key(*tt.wantRecord))
				}
			}
			if tt.noMergeIn {
				if res.called || modeRead || !lockHeldAtParent {
					t.Errorf("merge-in made %v, mode read %v, parent lock held as the parent opened %v; want false, false and true", res.called, modeRead, lockHeldAtParent)
				}
			} else if tt.stopsInChecks {
				if res.called || modeRead {
					t.Errorf("merge-in made %v, mode read %v; want neither", res.called, modeRead)
				}
			} else if !lockHeldAtMode {
				t.Error("the parent lock was not held when the pull-request mode was read; want the decision made under the lock")
			}
			if _, found, rerr := pullrequest.ReadRecord(deps.PullRequest.RecordPath, deps.PullRequest.RecordLockPath); rerr != nil || (tt.wantNoRecord && found) || (tt.wantRecordKept && !found) {
				t.Errorf("ReadRecord() found = %v, error = %v; want no record left: %v, record kept: %v", found, rerr, tt.wantNoRecord, tt.wantRecordKept)
			}
		})
	}
}
