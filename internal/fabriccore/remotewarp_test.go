// remotewarp_test.go tests the rules of sweeping origin's task branches: the kept reasons and a candidate's steps.

package fabriccore_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// walkRemoteWarp drives RemoteWarpDelete over the current candidate of facts.
// It returns one line per action and the actions' outcomes.
// An action whose line is fails ends failed with detail, and the delete produces deleteProduced.
func walkRemoteWarp(t *testing.T, facts fabriccore.RemoteWarpFacts, fails, detail string, deleteProduced fabriccore.Produced) ([]string, []fabriccore.Outcome) {
	t.Helper()

	var snapshot fabriccore.Snapshot
	var trace []string
	landedRead := false
	for range 10 {
		answer := fabriccore.RemoteWarpDelete(snapshot)
		if answer.Phase != "" {
			if answer.Phase != fabriccore.PhaseUnderLock || !slices.Equal(answer.Read, []fabriccore.Field{fabriccore.FieldRemoteWarp}) {
				t.Fatalf("RemoteWarpDelete() asks %s %q; want the candidate read under the lock", answer.Phase, answer.Read)
			}
			snapshot.Phases = append(snapshot.Phases, answer.Phase)
			candidate := facts.Candidates[facts.Current]
			if len(snapshot.Outcomes) > 0 {
				trace = append(trace, "read landed")
				landedRead = true
			}
			candidate.LandedRead = landedRead
			snapshot.RemoteWarp = facts
			snapshot.RemoteWarp.Candidates = map[string]fabriccore.RemoteWarpCandidate{facts.Current: candidate}
			continue
		}
		if len(answer.Actions) == 0 {
			return trace, snapshot.Outcomes
		}
		for _, action := range answer.Actions {
			line := strings.TrimSpace(strings.Join([]string{string(action.Kind), action.Ref + action.Seam, action.Expect}, " "))
			if action.MergedHead != "" {
				line += " merged " + action.MergedHead
			}
			trace = append(trace, line)
			outcome := fabriccore.Outcome{Action: action, Class: fabriccore.OutcomeDone}
			if line == fails {
				outcome.Class, outcome.Detail = fabriccore.OutcomeFailed, detail
			}
			if action.Kind == fabriccore.ActionRefDelete {
				outcome.Produced = deleteProduced
			}
			snapshot.Outcomes = append(snapshot.Outcomes, outcome)
		}
	}
	t.Fatal("RemoteWarpDelete() did not end")
	return nil, nil
}

func TestRemoteWarpSweep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// origin holds one candidate, "gone", managed by its records branch.
	origin := func(change func(*fabriccore.RemoteWarpFacts)) fabriccore.RemoteWarpFacts {
		facts := fabriccore.RemoteWarpFacts{
			Apply: true, OriginRemote: "origin", DefaultBranch: "main", OpenPRsKnown: true, Current: "gone",
			Tips:            map[string]string{"gone": "tip"},
			RecordsBranches: map[string]string{"gone-weft": "weft-tip"},
			Slugs:           map[string]string{"gone": "gone"},
			PairBranches:    map[string][]string{"gone": {"gone"}},
		}
		if change != nil {
			change(&facts)
		}
		return facts
	}

	t.Run("NamesTheFirstConditionThatKeepsEachBranch", func(t *testing.T) {
		t.Parallel()

		const unmanaged = "not fabric-managed: the weft origin holds neither a weft branch nor an archive tag for it"
		facts := fabriccore.RemoteWarpFacts{
			DefaultBranch: "main", OpenPRsKnown: true, OpenPRHeads: map[string]bool{"has-pr": true},
			Tips:            map[string]string{},
			Slugs:           map[string]string{},
			PairBranches:    map[string][]string{},
			RecordsBranches: map[string]string{"live-weft": "", "has-pr-weft": "", "unlanded-weft": "", "squashed-weft": "", "gone-weft": ""},
			ArchiveTagRefs:  []string{"refs/tags/archive/tagged/0123", "refs/tags/archive/foreign/0123"},
			CheckedOut:      map[string]bool{"live": true},
			Unlanded:        map[string]string{"unlanded": "1 commit(s) are held nowhere else", "squashed": "1 commit(s) are held nowhere else"},
			MergedPRs:       map[string]int{"squashed": 7},
		}
		for branch, slug := range map[string]string{
			"main": "main", "x/": "", "unmanaged": "unmanaged", "live": "live", "has-pr": "has-pr", "unlanded": "unlanded",
			"squashed": "squashed", "gone": "gone", "tagged": "tagged", "other/foreign": "foreign",
		} {
			facts.Tips[branch], facts.Slugs[branch], facts.PairBranches[branch] = "tip", slug, []string{"team/" + slug, slug}
		}
		kept := func(branch, reason string) fabriclayout.RemoteWarpBranchEntry {
			return fabriclayout.RemoteWarpBranchEntry{Branch: branch, Reason: reason, Candidate: reason == ""}
		}
		want := []fabriclayout.RemoteWarpBranchEntry{
			kept("gone", ""),
			kept("has-pr", "head of an open pull request"),
			kept("live", "checked out in a hub worktree"),
			kept("main", "origin's default branch"),
			// A tag proves nothing of a branch the configured prefix does not name.
			kept("other/foreign", unmanaged),
			kept("squashed", ""),
			kept("tagged", ""),
			kept("unlanded", "1 commit(s) are held nowhere else"),
			kept("unmanaged", unmanaged),
			kept("x/", "not fabric-managed: empty slug"),
		}
		if got := fabriccore.RemoteWarpEntries(facts); !reflect.DeepEqual(got, want) {
			t.Errorf("RemoteWarpEntries() = %+v; want %+v", got, want)
		}
		facts.OpenPRsKnown = false
		for _, entry := range fabriccore.RemoteWarpEntries(facts) {
			if entry.Candidate || (entry.Branch == "gone" && entry.Reason != "open pull requests unknown; nothing is deleted") {
				t.Errorf("RemoteWarpEntries() with unknown pull requests = %+v; want no candidate", entry)
			}
		}
	})

	t.Run("NoOriginSkipsTheSweep", func(t *testing.T) {
		t.Parallel()

		facts := fabriccore.RemoteWarpFacts{OriginRemote: "origin", OriginError: "no such remote"}
		want := `no remote sweep attempted: the warp repo has no "origin" remote configured: no such remote`
		if got := fabriccore.RemoteWarpSkippedReason(facts); got != want {
			t.Errorf("RemoteWarpSkippedReason() = %q; want %q", got, want)
		}
		if got := fabriccore.RemoteWarpEntries(facts); got == nil || len(got) != 0 {
			t.Errorf("RemoteWarpEntries() = %#v; want an empty array", got)
		}
	})

	push, remove := "seam_call "+fabriccore.SeamOwedTagPushes, "ref_delete gone tip"
	tests := []struct {
		name      string
		change    func(*fabriccore.RemoteWarpFacts)
		candidate fabriccore.RemoteWarpCandidate
		// fails ends failed with detail, and the delete produces produced.
		fails, detail string
		produced      fabriccore.Produced
		want          []string
		// wantReason, wantError and wantDeleted are what the candidate's entry reports.
		wantReason, wantError string
		wantDeleted           bool
	}{
		{name: "PushesTheOwedTagsThenReadsTheVerdictThenDeletes", produced: fabriccore.Produced{Deleted: true},
			want: []string{push, "read landed", remove}, wantDeleted: true},
		{name: "NoApplyDeletesNothing", change: func(f *fabriccore.RemoteWarpFacts) { f.Apply = false }},
		{name: "ABusyLockKeepsTheCandidate", candidate: fabriccore.RemoteWarpCandidate{LockBusyReason: "held by a push"}, wantReason: "held by a push"},
		{name: "AnotherLockErrorFillsError", candidate: fabriccore.RemoteWarpCandidate{LockError: "not a directory"},
			wantError: `take the teardown lock of the pair "gone" failed: not a directory`},
		{name: "AFailedCheckoutReadFillsError", candidate: fabriccore.RemoteWarpCandidate{CheckoutError: "unreadable"}, wantError: "unreadable"},
		{name: "ACheckoutFoundNowKeepsTheCandidate", candidate: fabriccore.RemoteWarpCandidate{CheckedOut: true},
			wantReason: "kept: a hub worktree now has the branch checked out, so its pair is live"},
		{name: "AFailedTagPushEndsBeforeTheVerdictAndTheDelete",
			fails: push, detail: "origin refuses the tag push", want: []string{push}, wantError: "origin refuses the tag push"},
		{name: "AnUnlandedVerdictKeepsTheBranch", candidate: fabriccore.RemoteWarpCandidate{Unlanded: "1 commit(s)"},
			want: []string{push, "read landed"}, wantReason: "kept: with local branches left out, 1 commit(s)"},
		{name: "AMergedPullRequestsHeadIsDeletedOverAnUnlandedVerdict", candidate: fabriccore.RemoteWarpCandidate{Unlanded: "1 commit(s)"},
			change: func(f *fabriccore.RemoteWarpFacts) { f.MergedPRs = map[string]int{"gone": 7} }, produced: fabriccore.Produced{Deleted: true},
			want: []string{push, "read landed", remove + " merged tip"}, wantDeleted: true},
		{name: "ARefusalReasonIsCopied", fails: remove, detail: "refused",
			produced: fabriccore.Produced{Refusal: `1 commit(s); delete it by hand with: git push origin --delete gone`},
			want:     []string{push, "read landed", remove}, wantError: `1 commit(s); delete it by hand with: git push origin --delete gone`},
		{name: "AnotherDeleteFailureNamesTheBranchAndOrigin", fails: remove, detail: "lease rejected",
			want: []string{push, "read landed", remove}, wantError: "delete leftover task branch gone on origin: lease rejected"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			facts := origin(tt.change)
			facts.Candidates = map[string]fabriccore.RemoteWarpCandidate{"gone": tt.candidate}
			got, outcomes := walkRemoteWarp(t, facts, tt.fails, tt.detail, tt.produced)
			if !slices.Equal(got, tt.want) {
				t.Errorf("RemoteWarpDelete() steps = %q; want %q", got, tt.want)
			}
			candidate := tt.candidate
			candidate.Outcomes = outcomes
			facts.Candidates = map[string]fabriccore.RemoteWarpCandidate{"gone": candidate}
			want := []fabriclayout.RemoteWarpBranchEntry{{Branch: "gone", Candidate: true, Reason: tt.wantReason, Error: tt.wantError, Deleted: tt.wantDeleted}}
			if got := fabriccore.RemoteWarpEntries(facts); !reflect.DeepEqual(got, want) {
				t.Errorf("RemoteWarpEntries() = %+v; want %+v", got, want)
			}
		})
	}
}
