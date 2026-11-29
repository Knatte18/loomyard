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
	remove := []string{"/hub/gone-weft"}

	tests := []struct {
		name  string
		facts fabriccore.PruneFacts
		want  []fabriclayout.PruneEntry
		// wantRemoved are the records worktrees the rule lists for removal.
		wantRemoved []string
	}{
		{name: "AMissingCodeWorktreeIsListedOnce", facts: stale(false, nil),
			want: []fabriclayout.PruneEntry{entry(missingReason, nil)}, wantRemoved: remove},
		{name: "ADryRunRemovesNothing", facts: func() fabriccore.PruneFacts {
			facts := stale(false, nil)
			facts.Apply = false
			return facts
		}(), want: []fabriclayout.PruneEntry{entry(missingReason, nil)}},
		{name: "AnAbsentRecordsWorktreeIsOwnedAndStillCleared",
			facts: stale(false, func(c *fabriccore.PruneCandidate) { c.Exists, c.Registered = false, false }),
			want:  []fabriclayout.PruneEntry{entry(missingReason, nil)}, wantRemoved: remove},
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
			want: []fabriclayout.PruneEntry{entry(missingReason, nil)}, wantRemoved: remove},
		{name: "ARemovalFillsRemovedOrError", facts: stale(false, func(c *fabriccore.PruneCandidate) { c.RemoveError = "git refused" }),
			want:        []fabriclayout.PruneEntry{entry(missingReason, func(e *fabriclayout.PruneEntry) { e.Error = "git refused" })},
			wantRemoved: remove},
		{name: "ARecordsWorktreeWithNoSiblingIsAnOrphan", facts: func() fabriccore.PruneFacts {
			facts := stale(false, func(c *fabriccore.PruneCandidate) { c.Removed = true })
			facts.Worktrees = facts.Worktrees[:1]
			return facts
		}(), want: []fabriclayout.PruneEntry{entry(orphanReason, func(e *fabriclayout.PruneEntry) { e.Removed = true })}, wantRemoved: remove},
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

			if got := fabriccore.PruneEntries(tt.facts); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("PruneEntries() = %#v; want %#v", got, tt.want)
			}
			answer := fabriccore.Prune(fabriccore.Snapshot{Phases: []fabriccore.Phase{fabriccore.PhasePreLock}, Prune: tt.facts})
			var removed []string
			for _, action := range answer.Actions {
				if action.Kind != fabriccore.ActionWorktreeRemove || action.Store != fabriccore.StoreRecords {
					t.Errorf("Prune() action = %+v; want a records worktree removal", action)
				}
				removed = append(removed, action.Path)
			}
			if !slices.Equal(removed, tt.wantRemoved) {
				t.Errorf("Prune() removes %q; want %q", removed, tt.wantRemoved)
			}
		})
	}
}
