// cleanup_test.go tests the rules of sweeping orphan records branches.
// It covers the primary branch, the entries, the steps of an orphan and its remote job.

package fabriccore_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPrimaryWeftBranch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	one := func(key string, exists bool) fabriccore.PrimaryWeftFacts {
		return fabriccore.PrimaryWeftFacts{RecordsDir: "/hub/records", OneRepository: true, PrimeRecordsBranch: key, BranchExists: exists}
	}
	const wayForward = "; way forward: set it with `git -C /hub/records config " + fabriclayout.PrimeRecordsBranchKey
	tests := []struct {
		name  string
		facts fabriccore.PrimaryWeftFacts
		want  string
		// wantRefusal is a part of the refusal's text, empty for an answer.
		wantRefusal string
	}{
		{name: "TwoRepositoryTakesTheBoardsBranch", facts: fabriccore.PrimaryWeftFacts{BoardBranch: "trunk"}, want: "trunk-weft"},
		{name: "ADetachedBoardIsRefused", facts: fabriccore.PrimaryWeftFacts{BoardDir: "/hub/board", BoardBranch: "HEAD"},
			wantRefusal: "worktree at /hub/board is not on a named branch; refusing to enumerate orphan weft branches"},
		{name: "OneRepositoryTakesTheKey", facts: one("trunk-weft", true), want: "trunk-weft"},
		{name: "AnUnsetKeyIsRefused", facts: one("", false),
			wantRefusal: "the records store at /hub/records has no " + fabriclayout.PrimeRecordsBranchKey + "; refusing to enumerate orphan weft branches" + wayForward},
		{name: "AKeyNamingNoBranchIsRefused", facts: one("nosuch-weft", false),
			wantRefusal: `the records store at /hub/records names "nosuch-weft" in ` + fabriclayout.PrimeRecordsBranchKey + ", but holds no branch of that name; refusing to enumerate orphan weft branches" + wayForward},
		{name: "AKeyNamingTheBoardBranchIsRefused", facts: one(fabriclayout.OneRepositoryBoardBranch, true),
			wantRefusal: `the records store at /hub/records names "main" in ` + fabriclayout.PrimeRecordsBranchKey + ", which is not a records branch name; refusing to enumerate orphan weft branches" + wayForward},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, refusal := fabriccore.PrimaryWeftBranch(tt.facts)
			if got != tt.want {
				t.Errorf("PrimaryWeftBranch() = %q; want %q", got, tt.want)
			}
			switch {
			case tt.wantRefusal == "":
				if refusal != nil {
					t.Errorf("PrimaryWeftBranch() refusal = %v; want none", refusal)
				}
			case refusal == nil || !strings.Contains(refusal.Error(), tt.wantRefusal):
				t.Errorf("PrimaryWeftBranch() refusal = %v; want it to contain %q", refusal, tt.wantRefusal)
			}
		})
	}
}

// walkCleanup drives CleanupOrphan over the current orphan of facts.
// It returns one line per action, the job handed over, nil for none, and the facts holding the actions' outcomes.
// An action whose line is fails ends its list failed with the detail "refused",
// and the handover produces remote.
func walkCleanup(t *testing.T, facts fabriccore.CleanupFacts, fails string, remote fabriccore.Produced) ([]string, *fabriccore.TeardownJob, fabriccore.CleanupFacts) {
	t.Helper()

	facts.Branches = slices.Clone(facts.Branches)
	var snapshot fabriccore.Snapshot
	var trace []string
	var job *fabriccore.TeardownJob
	for range 10 {
		answer := fabriccore.CleanupOrphan(snapshot)
		if answer.Phase != "" {
			if answer.Phase != fabriccore.PhaseUnderLock || !slices.Equal(answer.Read, []fabriccore.Field{fabriccore.FieldCleanup}) {
				t.Fatalf("CleanupOrphan() asks %s %q; want the orphan read under the lock", answer.Phase, answer.Read)
			}
			snapshot.Phases = append(snapshot.Phases, answer.Phase)
			snapshot.Cleanup = facts
			continue
		}
		if len(answer.Actions) == 0 {
			facts.Branches[facts.Current].Orphan.Outcomes = snapshot.Outcomes
			return trace, job, facts
		}
		for _, action := range answer.Actions {
			line := strings.TrimSpace(string(action.Kind) + " " + action.Ref + action.Seam)
			trace = append(trace, line)
			outcome := fabriccore.Outcome{Action: action, Class: fabriccore.OutcomeDone}
			if line == fails {
				outcome.Class, outcome.Detail = fabriccore.OutcomeFailed, "refused"
			}
			if action.Kind == fabriccore.ActionSeamCall {
				job, outcome.Produced = action.Job, remote
			}
			snapshot.Outcomes = append(snapshot.Outcomes, outcome)
			if line == fails {
				break
			}
		}
	}
	t.Fatal("CleanupOrphan() did not end")
	return nil, nil, facts
}

func TestCleanupSweep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const tip = "0123456789abcdef0123456789abcdef01234567"
	tag := fabriclayout.ArchiveTagName("gone", tip)
	// sweep is an apply sweep of one orphan, "gone-weft".
	sweep := func(change func(*fabriccore.CleanupFacts, *fabriccore.CleanupOrphanFacts)) fabriccore.CleanupFacts {
		facts := fabriccore.CleanupFacts{
			Apply: true, Remote: true, OriginRemote: "origin", Worktree: "/hub/prime",
			LiveWarpBranches: map[string]bool{"live": true}, PrimaryBranch: "main-weft",
			Branches: []fabriccore.CleanupBranchFacts{{Name: "gone-weft", Orphan: fabriccore.CleanupOrphanFacts{Slug: "gone", Tip: tip}}},
		}
		if change != nil {
			change(&facts, &facts.Branches[0].Orphan)
		}
		return facts
	}

	t.Run("ClassesEachListedBranch", func(t *testing.T) {
		t.Parallel()

		listed := []fabriccore.CleanupBranchFacts{
			{Name: "legacy-notes"}, {Name: "live-weft"}, {Name: "main-weft"}, {Name: "detached-weft", WorktreePath: "/hub/detached-weft"}, {Name: "gone-weft"},
		}
		want := []fabriclayout.CleanupBranchEntry{
			{Branch: "legacy-notes", Protected: true}, {Branch: "main-weft", Protected: true}, {Branch: "detached-weft", Protected: true}, {Branch: "gone-weft"},
		}
		for _, apply := range []bool{false, true} {
			facts := sweep(func(f *fabriccore.CleanupFacts, _ *fabriccore.CleanupOrphanFacts) {
				f.Apply, f.Branches = apply, listed
			})
			if got := fabriccore.CleanupEntries(facts); !reflect.DeepEqual(got, want) {
				t.Errorf("CleanupEntries(apply=%t) = %+v; want %+v", apply, got, want)
			}
		}
	})

	t.Run("ListsTheBranchesOnlyOriginHoldsThatNoRunNeeds", func(t *testing.T) {
		t.Parallel()

		facts := sweep(func(f *fabriccore.CleanupFacts, _ *fabriccore.CleanupOrphanFacts) {
			f.Apply, f.BranchPrefix = false, "team/"
		})
		got := fabriccore.OriginOnlyBranches(facts, map[string]string{
			"main": "board", "main-weft": "primary", "gone-weft": "local", "live-weft": "live",
			"team/-weft": "no slug", "team/left-weft": "left", "other/stray-weft": "stray",
		})
		want := []fabriccore.CleanupBranchFacts{
			{Name: "other/stray-weft", OriginTip: "stray", Orphan: fabriccore.CleanupOrphanFacts{Slug: "stray"}},
			{Name: "team/left-weft", OriginTip: "left", Orphan: fabriccore.CleanupOrphanFacts{Slug: "left"}},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("OriginOnlyBranches() = %+v; want %+v", got, want)
		}
		unprefixed := facts
		unprefixed.BranchPrefix = ""
		wantUnprefixed := []fabriccore.CleanupBranchFacts{{Name: "team/left-weft", OriginTip: "left", Orphan: fabriccore.CleanupOrphanFacts{Slug: "left"}}}
		if got := fabriccore.OriginOnlyBranches(unprefixed, map[string]string{"team/left-weft": "left"}); !reflect.DeepEqual(got, wantUnprefixed) {
			t.Errorf("OriginOnlyBranches(no prefix) = %+v; want %+v", got, wantUnprefixed)
		}

		got[0].RunStands = true
		facts.Branches = got
		wantEntries := []fabriclayout.CleanupBranchEntry{{Branch: "team/left-weft", OriginOnly: true}}
		if entries := fabriccore.CleanupEntries(facts); !reflect.DeepEqual(entries, wantEntries) {
			t.Errorf("CleanupEntries() = %+v; want %+v", entries, wantEntries)
		}
	})

	t.Run("ADryRunReportsNothingOfAnOrphansSteps", func(t *testing.T) {
		t.Parallel()

		facts := sweep(func(f *fabriccore.CleanupFacts, o *fabriccore.CleanupOrphanFacts) {
			f.Apply = false
			o.Outcomes = []fabriccore.Outcome{{Action: fabriccore.Action{Kind: fabriccore.ActionRefDelete}, Class: fabriccore.OutcomeDone}}
		})
		want := []fabriclayout.CleanupBranchEntry{{Branch: "gone-weft"}}
		if got := fabriccore.CleanupEntries(facts); !reflect.DeepEqual(got, want) {
			t.Errorf("CleanupEntries() = %+v; want %+v", got, want)
		}
	})

	steps := []string{"tag " + tag, "ref_delete gone-weft", "seam_call " + fabriccore.SeamTeardownChild}
	job := func(deleteOnOrigin bool) *fabriccore.TeardownJob {
		return &fabriccore.TeardownJob{Kind: fabriccore.TeardownKindCleanup, Slug: "gone", Worktree: "/hub/prime", WeftBranch: "gone-weft", WeftTip: tip, DeleteWeftOnOrigin: deleteOnOrigin}
	}
	// originOnly is an apply sweep of "gone-weft" when only origin holds it, at tip.
	originOnly := func(live bool) fabriccore.CleanupFacts {
		facts := sweep(nil)
		facts.Branches[0] = fabriccore.CleanupBranchFacts{Name: "gone-weft", OriginTip: tip, Orphan: fabriccore.CleanupOrphanFacts{Slug: "gone", Live: live}}
		return facts
	}
	originOnlyJob := job(true)
	originOnlyJob.WeftTip, originOnlyJob.OriginOnlyTip = "", tip
	const noOrigin = "no such remote"
	tests := []struct {
		name  string
		facts fabriccore.CleanupFacts
		fails string
		// remote is what the handover produces.
		remote fabriccore.Produced
		want   []string
		// wantJob is the job handed over, nil for none.
		wantJob *fabriccore.TeardownJob
		// wantEntry is the orphan's entry once its steps ran, nil for none.
		wantEntry *fabriclayout.CleanupBranchEntry
	}{
		{name: "AnOrphanIsTaggedDeletedAndHandedOver", facts: sweep(nil), want: steps, wantJob: job(true),
			wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", Deleted: true, ArchiveTag: tag}},
		{name: "RemoteOffAsksForNoDeleteOnOrigin", facts: sweep(func(f *fabriccore.CleanupFacts, _ *fabriccore.CleanupOrphanFacts) { f.Remote = false }),
			want: steps, wantJob: job(false), wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", Deleted: true, ArchiveTag: tag}},
		{name: "AFailedPreCheckAsksForNoDeleteOnOrigin", facts: sweep(func(f *fabriccore.CleanupFacts, _ *fabriccore.CleanupOrphanFacts) { f.OriginURLError = noOrigin }),
			want: steps, wantJob: job(false), wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", Deleted: true, ArchiveTag: tag}},
		{name: "AFailedDeleteStillHandsOverWithNoDeleteOnOrigin", facts: sweep(nil),
			fails: "ref_delete gone-weft", want: steps, wantJob: job(false),
			wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", ArchiveTag: tag, Error: "refused"}},
		{name: "ABusyLockSkipsTheOrphan", facts: sweep(func(_ *fabriccore.CleanupFacts, o *fabriccore.CleanupOrphanFacts) {
			o.LockBusyReason = "held by a push"
		}),
			wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", Skipped: true, SkippedReason: "held by a push"}},
		{name: "AnotherLockErrorFillsError", facts: sweep(func(_ *fabriccore.CleanupFacts, o *fabriccore.CleanupOrphanFacts) { o.LockError = "not a directory" }),
			wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", Error: `take the teardown lock of weft branch "gone-weft" failed: not a directory`}},
		{name: "AFailedRereadFillsError", facts: sweep(func(_ *fabriccore.CleanupFacts, o *fabriccore.CleanupOrphanFacts) { o.LiveReadError = "unreadable" }),
			wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", Error: `re-read the warp worktrees of weft branch "gone-weft" failed: unreadable`}},
		{name: "APairFoundLiveGetsNoEntry", facts: sweep(func(_ *fabriccore.CleanupFacts, o *fabriccore.CleanupOrphanFacts) { o.Live = true })},
		{name: "AFailedTagKeepsTheBranch", facts: sweep(nil), fails: "tag " + tag, want: steps[:1],
			wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", Error: `archive weft branch "gone-weft" failed: refused`}},
		{name: "AnUnreadTipKeepsTheBranch", facts: sweep(func(_ *fabriccore.CleanupFacts, o *fabriccore.CleanupOrphanFacts) {
			o.Tip, o.ArchiveError = "", "unreadable tip"
		}),
			wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", Error: `archive weft branch "gone-weft" failed: unreadable tip`}},
		{name: "NoOriginDeletesWithNoTagAndNoRemoteSteps", facts: sweep(func(_ *fabriccore.CleanupFacts, o *fabriccore.CleanupOrphanFacts) {
			o.NoOrigin, o.OriginError, o.Tip = true, noOrigin, ""
		}), want: steps[1:2], wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", Deleted: true}},
		{name: "AReviewsRecordsBranchIsSetAsideAndNeverHandedOver", facts: sweep(func(_ *fabriccore.CleanupFacts, o *fabriccore.CleanupOrphanFacts) {
			o.SetAsideTag = "set-aside/gone/0123456789ab"
		}), want: []string{"tag set-aside/gone/0123456789ab", "ref_delete gone-weft"},
			wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", Deleted: true, ArchiveTag: "set-aside/gone/0123456789ab"}},
		{name: "AFailedRemoteHalfFillsError", facts: sweep(nil), remote: fabriccore.Produced{RemoteRan: true, RemoteErr: errors.New("origin unreachable")},
			want: steps, wantJob: job(true),
			wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", Deleted: true, ArchiveTag: tag, Error: `archive weft branch "gone-weft" failed: origin unreachable`}},
		{name: "TheRemoteHalfsReportIsCopied", facts: sweep(nil), remote: fabriccore.Produced{RemoteRan: true, Remote: fabriccore.TeardownOutcome{
			LocalTag: "archive/gone/local", OriginTag: "archive/gone/origin",
			WeftRemoteError: `gate refused remote deletion of "gone-weft": checked out`, WeftRemoteKeptReason: "kept: it moved",
		}}, want: steps, wantJob: job(true),
			wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", Deleted: true, ArchiveTag: "archive/gone/local", OriginArchiveTag: "archive/gone/origin",
				RemoteError: `gate refused remote deletion of "gone-weft": checked out`, RemoteKeptReason: "kept: it moved"}},
		{name: "ABranchOnlyOriginHoldsIsHandedOverWithNoLocalStep", facts: originOnly(false), remote: fabriccore.Produced{RemoteHandedOff: true},
			want: steps[2:], wantJob: originOnlyJob,
			wantEntry: &fabriclayout.CleanupBranchEntry{Branch: "gone-weft", OriginOnly: true, RemotePending: true}},
		{name: "ABranchOnlyOriginHeldThatIsNowLocalGetsNoStepAndNoEntry", facts: originOnly(true)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, gotJob, facts := walkCleanup(t, tt.facts, tt.fails, tt.remote)
			if !slices.Equal(got, tt.want) {
				t.Errorf("CleanupOrphan() actions = %q; want %q", got, tt.want)
			}
			if !reflect.DeepEqual(gotJob, tt.wantJob) {
				t.Errorf("CleanupJob() = %+v; want %+v", gotJob, tt.wantJob)
			}
			var want []fabriclayout.CleanupBranchEntry
			if tt.wantEntry != nil {
				want = []fabriclayout.CleanupBranchEntry{*tt.wantEntry}
			}
			if got := fabriccore.CleanupEntries(facts); !reflect.DeepEqual(got, want) {
				t.Errorf("CleanupEntries() = %+v; want %+v", got, want)
			}
		})
	}

	t.Run("TheSkipReasonsAreReportedOncePerSweep", func(t *testing.T) {
		t.Parallel()

		noOriginTwice := []fabriccore.CleanupBranchFacts{
			{Name: "a-weft", Orphan: fabriccore.CleanupOrphanFacts{NoOrigin: true, OriginError: noOrigin}},
			{Name: "b-weft", Orphan: fabriccore.CleanupOrphanFacts{NoOrigin: true, OriginError: "another"}},
		}
		const archive = `no archive tag pushed: the weft repo has no "origin" remote configured: ` + noOrigin
		for _, reasons := range []struct {
			remote                  bool
			rootError, urlError     string
			wantRemote, wantArchive string
		}{
			{wantArchive: archive, urlError: noOrigin},
			{remote: true, urlError: noOrigin, wantRemote: `no remote deletion attempted: the weft repo has no "origin" remote configured: ` + noOrigin, wantArchive: archive},
			{remote: true, rootError: "no root", wantRemote: "no remote deletion attempted: cannot resolve the weft repo root: no root", wantArchive: archive},
		} {
			facts := fabriccore.CleanupFacts{Apply: true, Remote: reasons.remote, OriginRemote: "origin",
				RecordsRootError: reasons.rootError, OriginURLError: reasons.urlError, Branches: noOriginTwice}
			gotRemote, gotArchive := fabriccore.CleanupSkippedReasons(facts)
			if gotRemote != reasons.wantRemote || gotArchive != reasons.wantArchive {
				t.Errorf("CleanupSkippedReasons(remote=%t) = %q, %q; want %q, %q", reasons.remote, gotRemote, gotArchive, reasons.wantRemote, reasons.wantArchive)
			}
		}
	})
}
