// finalizesteps_test.go checks Finalize's step choices over made-up facts.

package landingcore_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// assertStop checks a rule's answer: its kind, its next step and the verbs its reason names.
func assertStop(t *testing.T, got landingcore.Stop, kind landingcore.StopKind, next landingcore.PassStep, names []string) {
	t.Helper()
	if got.Kind != kind || got.Next != next {
		t.Errorf("Stop = kind %d, next %d, reason %q; want kind %d, next %d", got.Kind, got.Next, got.Reason, kind, next)
	}
	for _, name := range names {
		if !strings.Contains(got.Reason, name) {
			t.Errorf("Stop.Reason = %q; want it to name %q", got.Reason, name)
		}
	}
}

func TestNextPassStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.PassFacts
	tests := []struct {
		name  string
		facts facts
		want  landingcore.PassStep
	}{
		{"pass starts with the unlocked merge", facts{}, landingcore.StepMergeUnlocked},
		{"then the change stop", facts{Last: landingcore.StepMergeUnlocked}, landingcore.StepChangeStop},
		{"then the join", facts{Last: landingcore.StepChangeStop}, landingcore.StepJoinQueue},
		{"then the pre-verify", facts{Last: landingcore.StepJoinQueue}, landingcore.StepPreVerify},
		{"pre-verify sends back to the merge", facts{Last: landingcore.StepPreVerify, Again: true}, landingcore.StepMergeUnlocked},
		{"first pass waits for a batch", facts{Last: landingcore.StepPreVerify}, landingcore.StepGather},
		{"front pass gathers none", facts{Last: landingcore.StepPreVerify, Front: true}, landingcore.StepLandUnderLock},
		{"standing pre-verify gathers none", facts{Last: landingcore.StepPreVerify, PreVerified: true}, landingcore.StepLandUnderLock},
		{"then the landing under the lock", facts{Last: landingcore.StepGather}, landingcore.StepLandUnderLock},
		{"a freed lock runs the pass again", facts{Last: landingcore.StepLandUnderLock}, landingcore.StepMergeUnlocked},

		{"on a branch", facts{Last: landingcore.StepReadDetach}, landingcore.StepMergeUnlocked},
		{"detached and dirty", facts{Last: landingcore.StepReadDetach, Detached: true, DetachedDirty: true}, landingcore.StepHaltDetachedDirty},
		{"detached with no marker", facts{Last: landingcore.StepReadDetach, Detached: true}, landingcore.StepHaltDetachedUnmarked},
		{"detached with a marker", facts{Last: landingcore.StepReadDetach, Detached: true, DetachMarker: true}, landingcore.StepFailDetachedMarked},

		{"queue read first", facts{Last: landingcore.StepStartUnlockedMerge, QueueWired: true}, landingcore.StepReadEntry},
		{"no queue reads held", facts{Last: landingcore.StepStartUnlockedMerge}, landingcore.StepReadHeld},
		{"landed entry reads the task head", facts{Last: landingcore.StepReadEntry, EntryLanded: true}, landingcore.StepReadTaskHead},
		{"moved task head reads held", facts{Last: landingcore.StepReadTaskHead}, landingcore.StepReadHeld},
		{"unmoved task head reads the parent", facts{Last: landingcore.StepReadTaskHead, TaskHeadIsEntry: true}, landingcore.StepReadEntryOnParent},
		{"landed run merges nothing", facts{Last: landingcore.StepReadEntryOnParent, OnParent: true}, landingcore.StepSkipUnlockedMerge},
		{"not landed after the tip merges", facts{Last: landingcore.StepReadEntry, TipRead: true}, landingcore.StepMergeParent},
		{"held work merges nothing", facts{Last: landingcore.StepReadHeld, Held: true}, landingcore.StepSkipUnlockedMerge},
		{"then the owner checks", facts{Last: landingcore.StepReadHeld}, landingcore.StepOwnerChecks},
		{"local landing takes owed tips", facts{Last: landingcore.StepReadNeedsGitHub}, landingcore.StepMergeTipTakingOwed},
		{"GitHub landing takes upstream", facts{Last: landingcore.StepReadNeedsGitHub, NeedsGitHub: true}, landingcore.StepMergeTipUpstream},
		{"failed need read takes upstream", facts{Last: landingcore.StepReadNeedsGitHub, NeedsGitHubFailed: true}, landingcore.StepMergeTipUpstream},
		{"transport failure is transient", facts{Last: landingcore.StepReadMergeTip, TransportError: true}, landingcore.StepMarkTransient},

		{"unread attempts keep the baseline", facts{Last: landingcore.StepReadAttempts}, landingcore.StepKeepBaseline},
		{"read attempts rebase", facts{Last: landingcore.StepReadAttempts, AttemptsRead: true}, landingcore.StepRebaseBaseline},
		{"judged change reads the merge", facts{Last: landingcore.StepRebaseBaseline, Judged: true}, landingcore.StepReadMergeRecord},
		{"no judged change keeps the baseline", facts{Last: landingcore.StepRebaseBaseline}, landingcore.StepKeepBaseline},
		{"parent commits move the baseline", facts{Last: landingcore.StepReadMergeRecord, MergeFound: true, MergeAtJudged: true}, landingcore.StepMoveBaseline},
		{"up-to-date merge keeps it", facts{Last: landingcore.StepReadMergeRecord, MergeFound: true, MergeAtJudged: true, MergeUpToDate: true}, landingcore.StepKeepBaseline},

		{"overlap reads held", facts{Last: landingcore.StepJudgeMerge, PathsWired: true, TaskBaseKnown: true, ParentFromKnown: true}, landingcore.StepReadOverlapHeld},
		{"unmoved parent has no overlap", facts{Last: landingcore.StepJudgeMerge, PathsWired: true, TaskBaseKnown: true, ParentFromKnown: true, ParentUnchanged: true}, landingcore.StepNoOverlap},
		{"held work has no overlap", facts{Last: landingcore.StepReadOverlapHeld, Held: true}, landingcore.StepNoOverlap},
		{"otherwise the paths are read", facts{Last: landingcore.StepReadOverlapHeld}, landingcore.StepReadOverlapPaths},

		{"no base reads no landed paths", facts{Last: landingcore.StepRecordLanding, PathsWired: true}, landingcore.StepLandedNotEmpty},
		{"known base reads landed paths", facts{Last: landingcore.StepRecordLanding, PathsWired: true, LandedBaseKnown: true}, landingcore.StepReadLandedPaths},
		{"no landed path is empty", facts{Last: landingcore.StepReadLandedPaths, PathsEmpty: true}, landingcore.StepLandedEmpty},
		{"failed landed read warns", facts{Last: landingcore.StepReadLandedPaths, PathsFailed: true, PathsEmpty: true}, landingcore.StepWarnPathsFailed},

		{"push state is asked before the lock", facts{Last: landingcore.StepStartLock, PushStateWired: true}, landingcore.StepReadNeedsGitHubForPush},
		{"GitHub landing waits for the push", facts{Last: landingcore.StepReadNeedsGitHubForPush, NeedsGitHub: true}, landingcore.StepWaitParentPush},
		{"local landing takes the lock", facts{Last: landingcore.StepReadNeedsGitHubForPush}, landingcore.StepTakeLock},
		{"GitHub landing checks the tent", facts{Last: landingcore.StepPullRequestLanding, GitHubLanding: true}, landingcore.StepTentedHalt},
		{"local landing acts on its entry", facts{Last: landingcore.StepPullRequestLanding}, landingcore.StepActOnEntry},
		{"held entry lands held", facts{Last: landingcore.StepActOnEntry, EntryHeld: true}, landingcore.StepLandHeld},
		{"conflict entry frees the lock", facts{Last: landingcore.StepActOnEntry, EntryMergeFirst: true, LockHeld: true}, landingcore.StepFreeForConflict},
		{"conflict merged once goes on", facts{Last: landingcore.StepActOnEntry, EntryMergeFirst: true, LockHeld: true, MergedForConflict: true}, landingcore.StepReadHeldLocked},

		{"gated tree commits parent records", facts{Last: landingcore.StepGatedTree}, landingcore.StepCommitParentRecords},
		{"then the lock recheck", facts{Last: landingcore.StepCommitParentRecords}, landingcore.StepRecheckLock},
		{"first GitHub try merges there", facts{Last: landingcore.StepRecheckLock, GitHubLanding: true}, landingcore.StepMergeOnGitHub},
		{"retry merges parent side", facts{Last: landingcore.StepRecheckLock, GitHubLanding: true, Retried: true}, landingcore.StepMergeParentSide},
		{"then the parent side", facts{Last: landingcore.StepMergeOnGitHub}, landingcore.StepMergeParentSide},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.NextPassStep(tt.facts); got != tt.want {
				t.Errorf("NextPassStep(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestParentSync(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.ParentSyncFacts
	tests := []struct {
		name  string
		facts facts
		kind  landingcore.StopKind
		next  landingcore.PassStep
		names []string
	}{
		{"held skips", facts{Held: true}, landingcore.StopNone, landingcore.StepSettled, nil},
		{"mid-merge read first", facts{}, landingcore.StopNone, landingcore.StepReadParentMidMerge, nil},
		{"mid-merge", facts{Last: landingcore.StepReadParentMidMerge, MidMerge: true}, landingcore.StopStuck, landingcore.StepStart, []string{"lym loom resume"}},
		{"dirty", facts{Last: landingcore.StepReadParentDirty, PathList: `"a.go"`, ResumeStep: "lym loom goto"}, landingcore.StopStuck, landingcore.StepStart, []string{"lym loom goto"}},
		{"push skipped", facts{Last: landingcore.StepReadParentDirty, PushSkipped: true}, landingcore.StopNone, landingcore.StepSettled, nil},
		{"clean reads tips", facts{Last: landingcore.StepReadParentDirty}, landingcore.StopNone, landingcore.StepReadParentTips, nil},
		{"equal goes on", facts{Last: landingcore.StepReadParentTips, Equal: true}, landingcore.StopNone, landingcore.StepSettled, nil},
		{"ahead asks owed", facts{Last: landingcore.StepReadParentTips, Ahead: true, AheadByOwedWired: true}, landingcore.StopNone, landingcore.StepReadAheadByOwed, nil},
		{"ahead by owed goes on", facts{Last: landingcore.StepReadAheadByOwed, AheadByOwed: true}, landingcore.StopNone, landingcore.StepSettled, nil},
		{"ahead", facts{Last: landingcore.StepReadAheadByOwed}, landingcore.StopStuck, landingcore.StepStart, []string{"lym loom resume"}},
		{"diverged", facts{Last: landingcore.StepReadParentTips, Diverged: true}, landingcore.StopStuck, landingcore.StepStart, []string{"lym loom resume"}},
		{"behind fast-forwards", facts{Last: landingcore.StepReadParentTips, Behind: true}, landingcore.StopNone, landingcore.StepFastForwardParent, nil},
		{"unknown relation", facts{Last: landingcore.StepReadParentTips, Relation: "sideways"}, landingcore.StopFail, landingcore.StepStart, []string{"sideways"}},
		{"moved", facts{Last: landingcore.StepFastForwardParent}, landingcore.StopNone, landingcore.StepSettled, nil},
		{"refused dirty", facts{Last: landingcore.StepFastForwardParent, Refusal: "dirty", RefusedDirty: true}, landingcore.StopStuck, landingcore.StepStart, []string{"lym loom resume"}},
		{"refused mid-merge", facts{Last: landingcore.StepFastForwardParent, Refusal: "merge", RefusedMerge: true}, landingcore.StopStuck, landingcore.StepStart, []string{"lym loom resume"}},
		{"refused not a fast-forward", facts{Last: landingcore.StepFastForwardParent, Refusal: "nff", RefusedNotFastForward: true}, landingcore.StopStuck, landingcore.StepStart, []string{"lym loom resume"}},
		{"unknown refusal", facts{Last: landingcore.StepFastForwardParent, Refusal: "other"}, landingcore.StopFail, landingcore.StepStart, []string{"other"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assertStop(t, landingcore.ParentSync(tt.facts), tt.kind, tt.next, tt.names)
		})
	}
}

func TestDirtyParentReason(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.DirtyParentFacts
	tests := []struct {
		name  string
		facts facts
		names []string
	}{
		{"no merge refused", facts{}, []string{"commit or discard them", "RESUME"}},
		{"merge in progress", facts{GuardText: "guard", InProgress: true}, []string{"way forward: RESUME"}},
		{"parked merge", facts{GuardText: "guard", InProgress: true, Parked: true}, []string{"lym fabric merge --abort", "RESUME"}},
		{"unreadable parked merge", facts{GuardText: "guard", InProgress: true, MergeReadFailed: true}, []string{"lym fabric merge --continue"}},
		{"detached head", facts{GuardText: "guard", DetachedHead: true}, []string{"check out the parent branch", "RESUME"}},
		{"not synced", facts{GuardText: "guard", NotSynced: true}, []string{"push or reconcile", "RESUME"}},
		{"dirt alone", facts{GuardText: "guard"}, []string{"guard: ", "commit or discard them", "RESUME"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.facts.ResumeStep = "RESUME"
			got := landingcore.DirtyParentReason(tt.facts)
			for _, name := range tt.names {
				if !strings.Contains(got, name) {
					t.Errorf("DirtyParentReason(%+v) = %q; want it to name %q", tt.facts, got, name)
				}
			}
		})
	}
}

func TestReconcileStop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.ReconcileFacts
	removal := []landingcore.OriginEntry{{Stopped: true, WayForward: "run lym fabric remove x"}}
	tests := []struct {
		name  string
		facts facts
		kind  landingcore.StopKind
		next  landingcore.PassStep
		names []string
	}{
		{"no seam goes on", facts{}, landingcore.StopNone, landingcore.StepSettled, nil},
		{"wired runs it", facts{Wired: true}, landingcore.StopNone, landingcore.StepRunReconcile, nil},
		{"unreachable warns", facts{Wired: true, Last: landingcore.StepRunReconcile, Unreachable: true}, landingcore.StopNone, landingcore.StepWarnOriginUnreachable, nil},
		{"active goes on", facts{Wired: true, Last: landingcore.StepRunReconcile, Entries: []landingcore.OriginEntry{{}}}, landingcore.StopNone, landingcore.StepSettled, nil},
		{"first ended halts", facts{Wired: true, Last: landingcore.StepRunReconcile, Entries: []landingcore.OriginEntry{{Ended: true, How: "done"}, {Stopped: true}}},
			landingcore.StopHalt, landingcore.StepStart, []string{"lym cleanup --apply", "landing is done"}},
		{"stopped names its branch", facts{
			Wired: true, Last: landingcore.StepRunReconcile,
			Entries:  []landingcore.OriginEntry{{Stopped: true, WayForward: "pull it"}},
			Branches: []landingcore.OriginEntry{{Branch: "task", BranchState: "behind", WayForward: "pull it"}},
		}, landingcore.StopStuck, landingcore.StepStart, []string{"branch task is behind", "pull it", "lym loom resume"}},
		{"removal asks its follow-up", facts{Wired: true, Last: landingcore.StepRunReconcile, Entries: removal, FollowUpWired: true},
			landingcore.StopNone, landingcore.StepReadRemoveFollowUp, nil},
		{"removal ends in the follow-up", facts{Wired: true, Last: landingcore.StepReadRemoveFollowUp, Entries: removal, FollowUpWired: true, FollowUpRead: true, FollowUp: "then FOLLOW"},
			landingcore.StopStuck, landingcore.StepStart, []string{"then FOLLOW"}},
		{"empty follow-up resumes", facts{Wired: true, Last: landingcore.StepReadRemoveFollowUp, Entries: removal, FollowUpWired: true, FollowUpRead: true},
			landingcore.StopStuck, landingcore.StepStart, []string{"lym loom resume"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assertStop(t, landingcore.ReconcileStop(tt.facts), tt.kind, tt.next, tt.names)
		})
	}
}

func TestConfigChangeNotice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.ConfigNoticeFacts
	beam := func(beamLanding bool, keys ...landingcore.ConfigKey) facts {
		return facts{
			BeamLanding: beamLanding, BeamModule: "beam", OwnKeys: []string{"own"}, AccountKeys: []string{"account"}, CellsKey: "cells", Absent: "absent",
			Files: []landingcore.ConfigFile{{Path: "_lym/config/beam.yaml", Keys: keys}},
		}
	}
	key := func(name string) landingcore.ConfigKey {
		return landingcore.ConfigKey{Key: name, Base: "1", Tip: "2", Parent: "1"}
	}
	added := landingcore.ConfigKey{Key: "mode", Base: "absent", Tip: "2", Parent: "absent"}
	tests := []struct {
		name  string
		facts facts
		// want is the fragments the notice holds; none means no notice.
		want []string
	}{
		{"no file", facts{}, nil},
		{"changed key", beam(false, key("other")), []string{"beam.other: base 1, tip 2, parent 1"}},
		{"own keys are left out", beam(false, key("own"), key("cells"), key("cells.a")), nil},
		{"account key outside a beam landing", beam(false, key("account")), []string{"beam.account"}},
		{"account and added keys of a beam landing", beam(true, key("account"), added), nil},
		{"added key outside a beam landing", beam(false, added), []string{"beam.mode"}},
		{"uncomparable file", facts{Files: []landingcore.ConfigFile{{Path: "a.yaml", CompareError: errors.New("bad yaml")}}}, []string{"could not be compared key by key", "bad yaml"}},
		{"failed read", facts{ReadError: errors.New("no\nbase")}, []string{"could not be read: no base"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := landingcore.ConfigChangeNotice(tt.facts)
			if len(tt.want) == 0 && got != "" {
				t.Errorf("ConfigChangeNotice() = %q; want none", got)
			}
			for _, fragment := range tt.want {
				if !strings.Contains(got, fragment) {
					t.Errorf("ConfigChangeNotice() = %q; want it to hold %q", got, fragment)
				}
			}
		})
	}
}

func TestLandHalt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.LandFacts
	blocked := func(b landingcore.Blocker) facts {
		return facts{Wired: true, Last: landingcore.StepReadBlockers, Blockers: []landingcore.Blocker{b}, Prefix: "land check: "}
	}
	tests := []struct {
		name  string
		facts facts
		kind  landingcore.StopKind
		next  landingcore.PassStep
		names []string
	}{
		{"no seam", facts{}, landingcore.StopNone, landingcore.StepSettled, nil},
		{"held", facts{Wired: true, Held: true}, landingcore.StopNone, landingcore.StepSettled, nil},
		{"reads the blockers", facts{Wired: true}, landingcore.StopNone, landingcore.StepReadBlockers, nil},
		{"none", facts{Wired: true, Last: landingcore.StepReadBlockers}, landingcore.StopNone, landingcore.StepSettled, nil},
		{"failed read", facts{Wired: true, Last: landingcore.StepReadBlockers, ReadError: errors.New("boom"), Prefix: "land check: "},
			landingcore.StopHalt, landingcore.StepStart, []string{"land check: ", "lym loom resume"}},
		{"forked pair", blocked(landingcore.Blocker{Slug: "a", Pair: true}), landingcore.StopHalt, landingcore.StepStart, []string{"lym batten cancel a --remove"}},
		{"member with a pair", blocked(landingcore.Blocker{Slug: "a", HasPair: true}), landingcore.StopHalt, landingcore.StepStart, []string{"lym batten cancel a --remove", "lym board upsert"}},
		{"running member elsewhere", blocked(landingcore.Blocker{Slug: "a", Running: true}), landingcore.StopHalt, landingcore.StepStart, []string{"lym batten status a"}},
		{"member with no run", blocked(landingcore.Blocker{Slug: "a"}), landingcore.StopHalt, landingcore.StepStart, []string{"lym board upsert"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assertStop(t, landingcore.LandHalt(tt.facts), tt.kind, tt.next, tt.names)
		})
	}
}

func TestParentMergeOutcome(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.ParentMergeFacts
	failed := errors.New("boom")
	tests := []struct {
		name  string
		facts facts
		want  landingcore.ParentMergeChoice
	}{
		{"configured squash", facts{ConfigSquash: true}, landingcore.ParentMergeChoice{Squash: true}},
		{"at once squashes", facts{AtOnce: true}, landingcore.ParentMergeChoice{Squash: true}},
		{"true merge never squashes", facts{ConfigSquash: true, AtOnce: true, TrueMerge: true}, landingcore.ParentMergeChoice{}},
		{"merged settles", facts{Last: landingcore.StepMergeParentSide}, landingcore.ParentMergeChoice{Next: landingcore.StepSettleLanding}},
		{"merge-in required retries once", facts{Last: landingcore.StepMergeParentSide, MergeError: failed, MergeInRequired: true}, landingcore.ParentMergeChoice{Next: landingcore.StepRetryMerge}},
		{"dirty guard", facts{Last: landingcore.StepMergeParentSide, MergeError: failed, GuardDirty: true}, landingcore.ParentMergeChoice{Next: landingcore.StepReasonDirtyParent}},
		{"second merge-in required is stuck", facts{Last: landingcore.StepMergeParentSide, MergeError: failed, MergeInRequired: true, Retried: true},
			landingcore.ParentMergeChoice{Stop: landingcore.Stop{Kind: landingcore.StopStuck, Reason: "parent-side merge failed: boom"}}},
		{"merge commit is the run's", facts{Last: landingcore.StepReadLandedHead}, landingcore.ParentMergeChoice{MadeCommit: true}},
		{"up-to-date made none", facts{Last: landingcore.StepReadLandedHead, UpToDate: true}, landingcore.ParentMergeChoice{}},
		{"stuck resolver", facts{Last: landingcore.StepResolveMergeIn, ResolverStuck: true, ResolverReason: "conflict"},
			landingcore.ParentMergeChoice{Stop: landingcore.Stop{Kind: landingcore.StopStuck, Reason: "conflict"}}},
		{"resolved merge is judged", facts{Last: landingcore.StepResolveMergeIn}, landingcore.ParentMergeChoice{Next: landingcore.StepJudgedMergeIn}},
		{"new merge reads its commit", facts{Last: landingcore.StepJudgedMergeIn}, landingcore.ParentMergeChoice{Next: landingcore.StepReadMergeCommit}},
		{"up-to-date writes the record", facts{Last: landingcore.StepJudgedMergeIn, UpToDate: true}, landingcore.ParentMergeChoice{Next: landingcore.StepWriteMergeRecord}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.ParentMergeOutcome(tt.facts); got != tt.want {
				t.Errorf("ParentMergeOutcome(%+v) = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}
}
