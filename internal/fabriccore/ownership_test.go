// ownership_test.go tests the rules that prove a destructive action's target path or branch is its verb's.

package fabriccore_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPathOwnership drives the path rule with made-up reads of one target.
// A refusing row names what the reason must hold.
func TestPathOwnership(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const target = "/hub/task"
	boom := errors.New("boom")
	type facts = fabriccore.PathOwnershipFacts
	pair := func(change func(*facts)) facts {
		f := facts{
			Proof: fabriccore.PathProofPairCodeWorktree, LinkedWorktree: true,
			CodeBranch: "task", ParentBranch: "main",
			RecordsDir: "/hub/task-records", RecordsBranch: fabriclayout.RecordsBranchName("task"),
		}
		change(&f)
		return f
	}
	untracked := func(change func(*facts)) facts {
		f := facts{Proof: fabriccore.PathProofUntrackedTrackedAt, Root: "/hub", Rel: "task", Commit: "c1"}
		change(&f)
		return f
	}
	leftover := func(change func(*facts)) facts {
		f := facts{Proof: fabriccore.PathProofIgnoredLeftover, Root: "/hub", Rel: "task", ListedIgnored: true}
		change(&f)
		return f
	}
	specs := func(rel string) facts {
		return facts{Proof: fabriccore.PathProofMovePathspecs, Root: "/hub", Rel: rel, Pathspecs: []string{"sub/_lym/"}}
	}
	scratch := func(base string, below bool) facts {
		return facts{Proof: fabriccore.PathProofHubScratch, Root: "/hub/.scratchdir", ResolvedRootBase: base, ScratchDirName: ".scratchdir", AtOrBelowRoot: below}
	}
	junction := func(change func(*facts)) facts {
		f := facts{Proof: fabriccore.PathProofWiredJunction, Wired: true, IsLink: true, RawTarget: "/weft/x/", ExpectedTarget: "/weft/x"}
		change(&f)
		return f
	}

	tests := []struct {
		name  string
		facts facts
		// refuses is empty for a row the rule allows.
		refuses string
	}{
		{"NoProof", facts{}, "no ownership kind"},
		{"LinkedWorktree", facts{Proof: fabriccore.PathProofLinkedWorktree, LinkedWorktree: true}, ""},
		{"LinkedWorktree_Unregistered", facts{Proof: fabriccore.PathProofLinkedWorktree}, target},
		{"CodeWorktree", facts{Proof: fabriccore.PathProofCodeWorktree, Worktree: true}, ""},
		{"CodeWorktree_Unlisted", facts{Proof: fabriccore.PathProofCodeWorktree}, target},
		{"PairCodeWorktree", pair(func(*facts) {}), ""},
		{"PairCodeWorktree_Unregistered", pair(func(f *facts) { f.LinkedWorktree = false }), target},
		{"PairCodeWorktree_BranchUnread", pair(func(f *facts) { f.CodeBranchErr = boom }), target},
		{"PairCodeWorktree_OnParent", pair(func(f *facts) { f.ParentBranch = "task" }), "task"},
		{"PairCodeWorktree_RecordsUnread", pair(func(f *facts) { f.RecordsBranchErr = boom }), "/hub/task-records"},
		{"PairCodeWorktree_RecordsOnOtherBranch", pair(func(f *facts) { f.RecordsBranch = "other" }), "task"},
		{"BoardWorktree", facts{Proof: fabriccore.PathProofBoardWorktree, BoardWorktree: true}, ""},
		{"BoardWorktree_Other", facts{Proof: fabriccore.PathProofBoardWorktree}, target},
		{"MovePathspecs_Exact", specs("sub/_lym"), ""},
		{"MovePathspecs_Below", specs("sub/_lym/a"), ""},
		{"MovePathspecs_Sibling", specs("sub/_lymx"), target},
		{"MovePathspecs_Unrelatable", facts{Proof: fabriccore.PathProofMovePathspecs, RelErr: boom}, target},
		{"UntrackedTrackedAt", untracked(func(*facts) {}), ""},
		{"UntrackedTrackedAt_Unrelatable", untracked(func(f *facts) { f.RelErr = boom }), target},
		{"UntrackedTrackedAt_TrackedUnread", untracked(func(f *facts) { f.TrackedErr = boom }), "boom"},
		{"UntrackedTrackedAt_Tracked", untracked(func(f *facts) { f.Tracked = true }), target},
		{"UntrackedTrackedAt_AbsentAtCommit", untracked(func(f *facts) { f.AtCommitErr = boom }), "c1"},
		{"IgnoredLeftover", leftover(func(*facts) {}), ""},
		{"IgnoredLeftover_Unlisted", leftover(func(f *facts) { f.ListedIgnored = false }), target},
		{"IgnoredLeftover_Tracked", leftover(func(f *facts) { f.Tracked = true }), target},
		{"HubScratch", scratch(".scratchdir", true), ""},
		{"HubScratch_RootIsALinkElsewhere", scratch("other", true), "/hub/.scratchdir"},
		{"HubScratch_Outside", scratch(".scratchdir", false), target},
		{"Hub", facts{Proof: fabriccore.PathProofHub, LooksLikeHub: true}, ""},
		{"Hub_Other", facts{Proof: fabriccore.PathProofHub}, target},
		{"CreatedPath", facts{Proof: fabriccore.PathProofCreatedPath, CreatedPath: target}, ""},
		{"CreatedPath_TokenOfAWorktree", facts{Proof: fabriccore.PathProofCreatedPath, CreatedPath: target, CreatedIsWorktree: true}, "createExclusiveDir"},
		{"CreatedWorktree", facts{Proof: fabriccore.PathProofCreatedWorktree, CreatedPath: target, CreatedIsWorktree: true}, ""},
		{"CreatedWorktree_OtherPath", facts{Proof: fabriccore.PathProofCreatedWorktree, CreatedPath: "/hub/other", CreatedIsWorktree: true}, "createGitWorktree"},
		{"WiredJunction", junction(func(*facts) {}), ""},
		{"WiredJunction_Unwired", junction(func(f *facts) { f.Wired = false }), target},
		{"WiredJunction_NotALink", junction(func(f *facts) { f.IsLink = false }), target},
		{"WiredJunction_TargetUnread", junction(func(f *facts) { f.RawTargetErr = boom }), target},
		{"WiredJunction_Drifted", junction(func(f *facts) { f.RawTarget = "/weft/y" }), target},
		{"DriftedJunction", facts{Proof: fabriccore.PathProofDriftedJunction, Wired: true, IsLink: true}, ""},
		{"DriftedJunction_NotALink", facts{Proof: fabriccore.PathProofDriftedJunction, Wired: true}, target},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := tt.facts
			f.Target = target
			ok, reason := fabriccore.PathOwnership(f)
			if ok != (tt.refuses == "") || !strings.Contains(reason, tt.refuses) {
				t.Errorf("PathOwnership(%+v) = %v, %q; want ok %v and a reason naming %q", f, ok, reason, tt.refuses == "", tt.refuses)
			}
		})
	}
}

// TestBranchOwnership drives the branch rule with made-up reads of one branch.
// A refusing row names what the reason must hold.
func TestBranchOwnership(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	boom := errors.New("boom")
	records := fabriclayout.RecordsBranchName("task")
	primary := fabriclayout.RecordsBranchName("main")
	type facts = fabriccore.BranchOwnershipFacts
	managed := func(change func(*facts)) facts {
		f := facts{
			Proof: fabriccore.BranchProofManaged, Branch: records, PrimaryBranch: primary,
			Branches: []fabriccore.CleanupBranchFacts{{Name: records}, {Name: primary, WorktreePath: "/hub/main-records"}},
		}
		change(&f)
		return f
	}
	pairCode := func(branch, parent string) facts {
		return facts{Proof: fabriccore.BranchProofPairCode, Branch: branch, CodeBranch: "task", ParentBranch: parent}
	}
	pairRecords := func(branch, codeBranch string) facts {
		return facts{Proof: fabriccore.BranchProofPairRecords, Branch: branch, CodeBranch: codeBranch, PrimaryBranch: primary}
	}

	tests := []struct {
		name  string
		facts facts
		// refuses is empty for a row the rule allows.
		refuses string
	}{
		{"NoProof", facts{Branch: "task"}, "no ownership kind"},
		{"Managed", managed(func(*facts) {}), ""},
		{"Managed_ForeignName", managed(func(f *facts) { f.Branch = "task" }), "task"},
		{"Managed_PrimaryUnread", managed(func(f *facts) { f.PrimaryErr = boom }), "boom"},
		{"Managed_Primary", managed(func(f *facts) { f.Branch = primary }), primary},
		{"Managed_BranchesUnread", managed(func(f *facts) { f.BranchesErr = boom }), "boom"},
		{"Managed_CheckedOut", managed(func(f *facts) { f.Branches[0].WorktreePath = "/hub/task-records" }), "/hub/task-records"},
		{"PairCode", pairCode("task", "main"), ""},
		{"PairCode_Other", pairCode("other", "main"), "other"},
		{"PairCode_Parent", pairCode("task", "task"), "task"},
		{"PairRecords", pairRecords(records, "task"), ""},
		{"PairRecords_Other", pairRecords(primary, "task"), primary},
		{"PairRecords_Primary", pairRecords(primary, "main"), primary},
		{"Created", facts{Proof: fabriccore.BranchProofCreated, Branch: "task", CreatedBranch: "task"}, ""},
		{"Created_Other", facts{Proof: fabriccore.BranchProofCreated, Branch: "task", CreatedBranch: "made"}, "task"},
		{"Created_Nothing", facts{Proof: fabriccore.BranchProofCreated}, "this call created"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ok, reason := fabriccore.BranchOwnership(tt.facts)
			if ok != (tt.refuses == "") || !strings.Contains(reason, tt.refuses) {
				t.Errorf("BranchOwnership(%+v) = %v, %q; want ok %v and a reason naming %q", tt.facts, ok, reason, tt.refuses == "", tt.refuses)
			}
		})
	}
}
