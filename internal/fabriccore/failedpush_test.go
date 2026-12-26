// failedpush_test.go tests the rules of the failed-push record: the merge, the ways forward that discard and the filters.

package fabriccore_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFailedPushWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The anchored hub's lym verbs run in anchoredDir, never at anchoredTask.
	const anchoredTask, anchoredDir, anchoredWeft = "/anchored/task", "/anchored/task/src/app", "/anchored/task-weft"
	anchored := fabriccore.VerbDirs{anchoredTask: anchoredDir}

	tests := []struct {
		name    string
		failure fabriclayout.FailedPush
		dirs    fabriccore.VerbDirs
		want    string
	}{
		{
			"RecordsNotFastForward",
			fabriclayout.FailedPush{
				Repo: "records", RepoPath: "/hub/task-weft", CodeWorktree: "/hub/task", Branch: "task-weft", Class: fabriclayout.PushFailureNotFastForward,
				Paths: []string{"_lym/a.md"}, Commits: []string{"abc123"},
			},
			nil,
			"origin/task-weft holds commits that change the same paths as this branch's (paths: _lym/a.md; local commits: abc123); " +
				"to keep origin's side, run `git reset --keep origin/task-weft` in /hub/task-weft, which drops the local commits; " +
				"to keep this machine's, run `git merge origin/task-weft` in /hub/task-weft, settle the named paths and commit, then run `lym fabric push` in /hub/task, whose push is then a fast-forward and meets no replay",
		},
		{
			"RecordsGoneNamesTheCodeWorktree",
			fabriclayout.FailedPush{Repo: "records", RepoPath: "/hub/task-weft", CodeWorktree: "/hub/task", Branch: "task-weft", Class: fabriclayout.PushFailureGone},
			nil,
			"origin no longer has branch task-weft, and its board entry is neither done nor removed on origin, since an ended entry writes no record; " +
				"decide whether the run ends: `lym fabric remove` of the pair at /hub/task, run from the prime, removes the pair and clears this record; " +
				"once origin's board shows the entry done or removed, `lym cleanup --apply` tears it down instead",
		},
		{
			"AnchoredCodeRewoundResetsAtTheRootAndPushesInTheAnchoredDir",
			fabriclayout.FailedPush{Repo: "code", RepoPath: anchoredTask, Branch: "task", Class: fabriclayout.PushFailureRewound, OriginHead: "abc123", Commits: []string{"def456"}},
			anchored,
			"origin rewound task to abc123, dropping def456; " +
				"to accept the rewind, run `git reset --keep abc123` in " + anchoredTask + ", which drops the local commits past origin's head, then `lym fabric push` in " + anchoredDir + "; " +
				"to restore the dropped commits, a plain fast-forward, run `lym fabric git-push --dir " + anchoredTask + " -- origin task`" +
				" (the orch's or the operator's step, since any other agent session is refused a push by hand and asks the orch to run it)",
		},
		{
			"PrimeCodeNotFastForwardSaysWhoseStepTheHandPushIs",
			fabriclayout.FailedPush{Repo: "code", RepoPath: "/hub/main", Branch: "main", Prime: true, Class: fabriclayout.PushFailureNotFastForward},
			nil,
			"origin/main holds commits this branch lacks; run `git merge origin/main` in /hub/main, settle any conflict and commit, then run `lym fabric git-push --dir /hub/main`" +
				" (the orch's or the operator's step, since any other agent session is refused a push by hand and asks the orch to run it)",
		},
	}
	for _, tt := range tests {
		t.Run("WayForward_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.FailedPushWayForward(tt.failure, tt.dirs); got != tt.want {
				t.Errorf("FailedPushWayForward(%s) =\n%s\nwant\n%s", tt.name, got, tt.want)
			}
		})
	}

	t.Run("DirtyRecordsBranchCommitsInTheAnchoredDirAndRestoresAtTheRecordsRoot", func(t *testing.T) {
		t.Parallel()
		outcome := fabriclayout.BranchOutcome{
			Repo: "records", Worktree: anchoredWeft, CodeWorktree: anchoredTask, State: fabriclayout.BranchDirty, Paths: []string{"notes/a.md"},
		}
		want := "commit the uncommitted paths (notes/a.md) with `lym fabric commit` in " + anchoredDir +
			", or any of them with `git commit` or `git checkout -- <path>` in " + anchoredWeft
		if got := fabriccore.BranchStopWayForward(outcome, anchored, ""); got != want {
			t.Errorf("BranchStopWayForward() =\n%s\nwant\n%s", got, want)
		}
	})
}

func TestMergeFailedPush(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	earlier := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	now := earlier.Add(time.Minute)
	transport := fabriclayout.FailedPush{Branch: "task", Class: fabriclayout.PushFailureTransport}

	tests := []struct {
		name       string
		current    fabriclayout.FailedPush
		found      bool
		next       fabriclayout.FailedPush
		want       fabriclayout.FailedPush
		wantNotify bool
	}{
		{
			name:       "FirstFailure",
			next:       transport,
			want:       fabriclayout.FailedPush{Branch: "task", Class: fabriclayout.PushFailureTransport, FirstSeen: now, LastSeen: now, Count: 1},
			wantNotify: true,
		},
		{
			name:    "LaterFailureKeepsFirstSeenAndNotifiedAndBumpsTheCount",
			current: fabriclayout.FailedPush{FirstSeen: earlier, LastSeen: earlier, Count: 1, Notified: true},
			found:   true,
			next:    transport,
			want:    fabriclayout.FailedPush{Branch: "task", Class: fabriclayout.PushFailureTransport, FirstSeen: earlier, LastSeen: now, Count: 2, Notified: true},
		},
		{
			name:       "RunsUnionExistingFirst",
			current:    fabriclayout.FailedPush{FirstSeen: earlier, Count: 2, Runs: []string{"first", "second"}},
			found:      true,
			next:       fabriclayout.FailedPush{Class: fabriclayout.PushFailureTransport, Runs: []string{"third", "first"}},
			want:       fabriclayout.FailedPush{Class: fabriclayout.PushFailureTransport, FirstSeen: earlier, LastSeen: now, Count: 3, Runs: []string{"first", "second", "third"}},
			wantNotify: true,
		},
		{
			// The record names local commits, so a deferral carrying commits sends no notice either.
			name: "DeferredNeverNotifies",
			next: fabriclayout.FailedPush{Class: fabriclayout.PushFailureDeferred, Commits: []string{"aaa111"}},
			want: fabriclayout.FailedPush{Class: fabriclayout.PushFailureDeferred, Commits: []string{"aaa111"}, FirstSeen: now, LastSeen: now, Count: 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, notify := fabriccore.MergeFailedPush(tt.current, tt.found, tt.next, now)
			if !reflect.DeepEqual(got, tt.want) || notify != tt.wantNotify {
				t.Errorf("MergeFailedPush() = %+v, %v; want %+v, %v", got, notify, tt.want, tt.wantNotify)
			}
		})
	}
}

func TestFailedPushFilters(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("RefusedPushStands", func(t *testing.T) {
		t.Parallel()
		record := func(repo, branch string, class fabriclayout.PushFailureClass) []fabriclayout.FailedPush {
			return []fabriclayout.FailedPush{{Repo: repo, Branch: branch, Class: class}}
		}
		tests := []struct {
			name       string
			records    []fabriclayout.FailedPush
			codeBranch string
			want       bool
		}{
			{"NoRecord", nil, "task", false},
			{"RefusedRecordOfTheRecordsBranch", record("records", "task-weft", fabriclayout.PushFailureNotFastForward), "task", true},
			{"RefusedRecordOfTheCodeBranch", record("code", "task", fabriclayout.PushFailureNotFastForward), "task", true},
			{"OwedRecordOfTheRecordsBranch", record("records", "task-weft", fabriclayout.PushFailureTransport), "task", false},
			{"RecordOfAnotherBranch", record("records", "other-weft", fabriclayout.PushFailureNotFastForward), "task", false},
			{"CodeRecordWithNoCodeBranch", record("code", "task", fabriclayout.PushFailureNotFastForward), "", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.RefusedPushStands(tt.records, "task-weft", tt.codeBranch); got != tt.want {
					t.Errorf("RefusedPushStands() = %v; want %v", got, tt.want)
				}
			})
		}
	})

	t.Run("RescuesPast", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			class fabriclayout.PushFailureClass
			want  bool
		}{
			{fabriclayout.PushFailureNotFastForward, true},
			{fabriclayout.PushFailureRewound, true},
			{fabriclayout.PushFailureGone, true},
			{fabriclayout.PushFailureAuth, false},
			{fabriclayout.PushFailureHeldBack, false},
		}
		for _, tt := range tests {
			if got := fabriccore.RescuesPast(tt.class); got != tt.want {
				t.Errorf("RescuesPast(%s) = %v; want %v", tt.class, got, tt.want)
			}
		}
	})
}
