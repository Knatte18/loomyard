// prune_test.go tests the rules of pruning stale pairs.

package fabriccore_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPruneEntries(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	first := fabriccore.Prune(fabriccore.Snapshot{})
	if first.Phase != fabriccore.PhasePreLock || !slices.Equal(first.Read, []fabriccore.Field{fabriccore.FieldPrune}) || len(first.Actions) != 0 {
		t.Errorf("Prune() of an empty snapshot = %+v; want the hub read before any lock", first)
	}

	const missingReason, orphanReason = "warp worktree directory missing", "weft worktree has no warp sibling"
	const unownedText = `"/hub/gone-weft" is not a linked worktree of this hub's weft repo at /hub/records; ` +
		"its name merely ends in the weft suffix, so fabric will not remove it — delete it yourself if it really is debris"
	const dirtyText = "weft worktree has uncommitted changes; commit them or re-run with --force to discard them"

	// stale is a prune of one pair whose code worktree is missing, beside a live one.
	stale := func(force bool, change func(*fabriccore.PruneCandidate)) fabriccore.PruneFacts {
		candidate := fabriccore.PruneCandidate{RecordsPath: "/hub/gone-weft", Exists: true, RecordsRoot: "/hub/records", Registered: true}
		if change != nil {
			change(&candidate)
		}
		return fabriccore.PruneFacts{
			Apply: true, Force: force, HubPath: "/hub",
			Worktrees:  []fabriccore.PruneWorktree{{Path: "/hub/live"}, {Path: "/hub/gone", Missing: true}},
			HubDirs:    []string{"gone-weft", "live", "live-weft"},
			Candidates: map[string]fabriccore.PruneCandidate{"gone": candidate},
			PairSlugs:  map[string]string{"live": "/hub/live-weft"},
		}
	}
	entry := func(reason string, change func(*fabriclayout.PruneEntry)) fabriclayout.PruneEntry {
		e := fabriclayout.PruneEntry{CodeWorktree: "/hub/gone", RecordsWorktree: "/hub/gone-weft", Reason: reason}
		if change != nil {
			change(&e)
		}
		return e
	}
	unowned := func(c *fabriccore.PruneCandidate) { c.Registered = false }
	dirty := func(c *fabriccore.PruneCandidate) { c.Dirty = true }
	wantUnowned := []fabriclayout.PruneEntry{entry(missingReason, func(e *fabriclayout.PruneEntry) { e.Unowned, e.Error = true, unownedText })}
	removal := fabriccore.Action{
		Kind: fabriccore.ActionWorktreeRemove, Store: fabriccore.StoreRecords, Path: "/hub/gone-weft",
		Owner: fabriccore.OwnedRegistered, Dirt: fabriccore.DirtyTracked, Force: true, Fallback: true,
	}
	prunes := []fabriccore.Action{
		{Kind: fabriccore.ActionWorktreePrune, Store: fabriccore.StoreRecords},
		{Kind: fabriccore.ActionWorktreePrune, Store: fabriccore.StoreCode, Path: "/hub/gone"},
	}
	cleared := append([]fabriccore.Action{removal}, prunes...)
	failedRemoval := []fabriccore.Outcome{{Action: removal, Class: fabriccore.OutcomeFailed, Detail: "git refused"}}
	refusedByGit := entry(missingReason, func(e *fabriclayout.PruneEntry) { e.Error = "git refused" })
	// twoStale is stale beside a second pair whose code worktree is missing and which has no records worktree.
	twoStale := stale(false, nil)
	twoStale.Worktrees = append(twoStale.Worktrees, fabriccore.PruneWorktree{Path: "/hub/later", Missing: true})
	twoStale.Candidates["later"] = fabriccore.PruneCandidate{RecordsPath: "/hub/later-weft"}
	done := func(actions ...fabriccore.Action) []fabriccore.Outcome {
		var outcomes []fabriccore.Outcome
		for _, action := range actions {
			outcomes = append(outcomes, fabriccore.Outcome{Action: action, Class: fabriccore.OutcomeDone})
		}
		return outcomes
	}

	tests := []struct {
		name     string
		facts    fabriccore.PruneFacts
		outcomes []fabriccore.Outcome
		want     []fabriclayout.PruneEntry
		// wantSteps are the steps the rule lists first.
		wantSteps []fabriccore.Action
		// wantNext are the steps the rule lists after outcomes.
		wantNext []fabriccore.Action
	}{
		{name: "AMissingCodeWorktreeIsListedOnce", facts: stale(false, nil),
			want: []fabriclayout.PruneEntry{entry(missingReason, nil)}, wantSteps: cleared},
		{name: "ADryRunRemovesNothing", facts: func() fabriccore.PruneFacts {
			facts := stale(false, nil)
			facts.Apply = false
			return facts
		}(), want: []fabriclayout.PruneEntry{entry(missingReason, nil)}},
		{name: "AnAbsentRecordsWorktreeIsOwnedAndStillCleared",
			facts: stale(false, func(c *fabriccore.PruneCandidate) { c.Exists, c.Registered = false, false }),
			want:  []fabriclayout.PruneEntry{entry(missingReason, nil)}, wantSteps: prunes},
		{name: "AnUnregisteredDirectoryIsUnowned", facts: stale(false, unowned), want: wantUnowned},
		{name: "ForceDoesNotLiftOwnership", facts: stale(true, unowned), want: wantUnowned},
		{name: "AnUnreadRecordsRootIsUnowned",
			facts: stale(false, func(c *fabriccore.PruneCandidate) { c.RootError, c.Registered = "no root", false }),
			want: []fabriclayout.PruneEntry{entry(missingReason, func(e *fabriclayout.PruneEntry) {
				e.Unowned, e.Error = true, `cannot resolve this hub's weft repo to confirm "/hub/gone-weft" is one of its worktrees (no root); refusing to remove it`
			})}},
		{name: "TrackedDirtinessProtects", facts: stale(false, dirty),
			want: []fabriclayout.PruneEntry{entry(missingReason, func(e *fabriclayout.PruneEntry) { e.Protected, e.Error = true, dirtyText })}},
		{name: "ForceLiftsProtection", facts: stale(true, dirty),
			want: []fabriclayout.PruneEntry{entry(missingReason, nil)}, wantSteps: cleared},
		{name: "AFailedDirtinessReadProtects", facts: stale(false, func(c *fabriccore.PruneCandidate) { c.DirtyErr = "index damaged" }),
			want: []fabriclayout.PruneEntry{entry(missingReason, func(e *fabriclayout.PruneEntry) {
				e.Protected, e.Error = true, "cannot read whether the weft worktree has uncommitted changes (index damaged); "+
					"fix what stops git reading it, or re-run with --force to discard any"
			})}},
		{name: "AFailedDirtinessReadLeavesAnUnownedDirectoryUnowned",
			facts: stale(false, func(c *fabriccore.PruneCandidate) { c.Registered, c.DirtyErr = false, "not a repository" }),
			want:  wantUnowned},
		{name: "AFailedRemovalFillsTheErrorAndEndsThePair", facts: stale(false, nil),
			outcomes: failedRemoval, want: []fabriclayout.PruneEntry{refusedByGit}, wantSteps: cleared},
		{name: "AFailedPairDoesNotStopTheNext", facts: twoStale, outcomes: failedRemoval,
			want: []fabriclayout.PruneEntry{refusedByGit, {
				CodeWorktree: "/hub/later", RecordsWorktree: "/hub/later-weft", Reason: missingReason,
			}},
			wantSteps: cleared,
			wantNext: []fabriccore.Action{
				{Kind: fabriccore.ActionWorktreePrune, Store: fabriccore.StoreRecords},
				{Kind: fabriccore.ActionWorktreePrune, Store: fabriccore.StoreCode, Path: "/hub/later"},
			}},
		{name: "ARecordsWorktreeWithNoSiblingIsAnOrphan", facts: func() fabriccore.PruneFacts {
			facts := stale(false, nil)
			facts.Worktrees = facts.Worktrees[:1]
			return facts
		}(), outcomes: done(cleared...), want: []fabriclayout.PruneEntry{entry(orphanReason, func(e *fabriclayout.PruneEntry) { e.Removed = true })},
			wantSteps: cleared},
		{name: "AnUncoveredDirectoryAtAPairPathIsUnownedAndHiddenAndLiveNamesAreLeftOut", facts: fabriccore.PruneFacts{
			Apply: true, Force: true, HubPath: "/hub",
			Worktrees: []fabriccore.PruneWorktree{{Path: "/hub/live"}},
			HubDirs:   []string{".tooling", "leftover", "live"},
			PairSlugs: map[string]string{".tooling": "/hub/.tooling-weft", "leftover": "/hub/leftover-weft", "live": "/hub/live-weft"},
		}, want: []fabriclayout.PruneEntry{{
			CodeWorktree: "/hub/leftover", RecordsWorktree: "/hub/leftover-weft", Unowned: true,
			Reason: "directory at a pair's task worktree path is not a worktree",
			Error: `"/hub/leftover" is not a worktree of this hub's repository, so fabric will not remove it, ` +
				`and it blocks a new pair of "leftover": save anything worth keeping from it, then delete it`,
		}}},
		{name: "NothingStaleIsAnEmptyListNotNil", want: []fabriclayout.PruneEntry{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			read := []fabriccore.Phase{fabriccore.PhasePreLock}
			if got := fabriccore.PruneEntries(fabriccore.Snapshot{Phases: read, Prune: tt.facts, Outcomes: tt.outcomes}); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("PruneEntries() = %#v; want %#v", got, tt.want)
			}
			if answer := fabriccore.Prune(fabriccore.Snapshot{Phases: read, Prune: tt.facts}); !reflect.DeepEqual(answer.Actions, tt.wantSteps) {
				t.Errorf("Prune() lists %+v; want %+v", answer.Actions, tt.wantSteps)
			}
			if len(tt.outcomes) == 0 {
				return
			}
			if answer := fabriccore.Prune(fabriccore.Snapshot{Phases: read, Prune: tt.facts, Outcomes: tt.outcomes}); !reflect.DeepEqual(answer.Actions, tt.wantNext) {
				t.Errorf("Prune() after the outcomes lists %+v; want %+v", answer.Actions, tt.wantNext)
			}
		})
	}
}
