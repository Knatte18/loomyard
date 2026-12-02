// origintargets_test.go tests the choice of the branches a reconcile judges against origin.

package fabriccore_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestChooseOriginTargets(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hub := func(change func(*fabriccore.OriginTargetFacts)) fabriccore.OriginTargetFacts {
		facts := fabriccore.OriginTargetFacts{
			CodeEntries: []fabriclayout.WorktreeEntry{
				{Path: "/hub/main", Branch: "main", Main: true},
				{Path: "/hub/a", Branch: "a"},
				{Path: "/hub/b", Branch: "(detached)"},
				{Path: "/hub/gone", Branch: "gone", Prunable: true},
			},
			RecordsEntries: []fabriclayout.WorktreeEntry{
				{Path: "/hub/main-weft", Branch: "main-weft", Main: true},
				{Path: "/hub/a-weft", Branch: "a-weft"},
				{Path: "/hub/b-weft", Branch: "b-weft"},
				{Path: "/hub/boltdir", Branch: "bolt"},
			},
			DetachedBranches: map[string]string{"/hub/b": "b"},
			RecordsSiblings:  map[string]string{"/hub/main": "/hub/main-weft", "/hub/a": "/hub/a-weft", "/hub/b": "/hub/b-weft"},
			RecordsDir:       "/hub/main-weft",
			BoltDir:          "/hub/boltdir",
		}
		if change != nil {
			change(&facts)
		}
		return facts
	}
	code := func(path, branch, slug string, prime, detached bool) fabriccore.OriginTarget {
		return fabriccore.OriginTarget{Repo: "code", Branch: branch, RepoDir: "/hub/main", Worktree: path, CodeWorktree: path, Slug: slug, Prime: prime, Detached: detached}
	}
	records := func(path, branch, codePath, slug string, prime, detached bool) fabriccore.OriginTarget {
		return fabriccore.OriginTarget{Repo: "records", Branch: branch, RepoDir: "/hub/main-weft", Worktree: path, CodeWorktree: codePath, Slug: slug, Prime: prime, Detached: detached}
	}
	bolt := fabriccore.OriginTarget{Repo: "bolt", Branch: "bolt", RepoDir: "/hub/main-weft", Worktree: "/hub/boltdir"}
	run := func(slug string, mayBeAbsent bool) func(*fabriccore.OriginTargetFacts) {
		return func(f *fabriccore.OriginTargetFacts) {
			f.Scope = fabriclayout.ReconcileScope{Run: slug, PairMayBeAbsent: mayBeAbsent}
			f.OwnWorktree = "/hub/" + slug
		}
	}
	withParent := func(slug, parent string) func(*fabriccore.OriginTargetFacts) {
		return func(f *fabriccore.OriginTargetFacts) {
			run(slug, false)(f)
			f.ParentRead, f.ParentBranch = true, parent
		}
	}

	tests := []struct {
		name  string
		facts fabriccore.OriginTargetFacts
		want  fabriccore.OriginTargetChoice
	}{
		{"HubScopeListsEveryPairAndBolt", hub(nil), fabriccore.OriginTargetChoice{
			CodeDir: "/hub/main",
			Pairs:   []string{"a", "b"},
			Targets: []fabriccore.OriginTarget{
				code("/hub/main", "main", "", true, false), records("/hub/main-weft", "main-weft", "/hub/main", "", true, false),
				code("/hub/a", "a", "a", false, false), records("/hub/a-weft", "a-weft", "/hub/a", "a", false, false),
				code("/hub/b", "b", "b", false, true), records("/hub/b-weft", "b-weft", "/hub/b", "b", false, true),
				bolt,
			},
		}},
		{"UnmarkedDetachedPairIsLeftOutWithItsRecords", hub(func(f *fabriccore.OriginTargetFacts) { f.DetachedBranches["/hub/b"] = "" }), fabriccore.OriginTargetChoice{
			CodeDir: "/hub/main",
			Pairs:   []string{"a"},
			Targets: []fabriccore.OriginTarget{
				code("/hub/main", "main", "", true, false), records("/hub/main-weft", "main-weft", "/hub/main", "", true, false),
				code("/hub/a", "a", "a", false, false), records("/hub/a-weft", "a-weft", "/hub/a", "a", false, false),
				bolt,
			},
		}},
		{"UnreadMarkerLeavesTheDetachedPairOutWithItsRecords", hub(func(f *fabriccore.OriginTargetFacts) {
			delete(f.DetachedBranches, "/hub/b")
			f.UnreadMarkers = map[string]bool{"/hub/b": true}
		}), fabriccore.OriginTargetChoice{
			CodeDir: "/hub/main",
			Pairs:   []string{"a"},
			Targets: []fabriccore.OriginTarget{
				code("/hub/main", "main", "", true, false), records("/hub/main-weft", "main-weft", "/hub/main", "", true, false),
				code("/hub/a", "a", "a", false, false), records("/hub/a-weft", "a-weft", "/hub/a", "a", false, false),
				bolt,
			},
		}},
		{"RunScopeAsksForItsParentFirst", hub(run("a", false)), fabriccore.OriginTargetChoice{ReadParent: true}},
		{"RunScopeKeepsItsPairAndItsParent", hub(withParent("a", "main")), fabriccore.OriginTargetChoice{
			CodeDir: "/hub/main",
			Pairs:   []string{"a"},
			Targets: []fabriccore.OriginTarget{
				code("/hub/main", "main", "", true, false), records("/hub/main-weft", "main-weft", "/hub/main", "", true, false),
				code("/hub/a", "a", "a", false, false), records("/hub/a-weft", "a-weft", "/hub/a", "a", false, false),
				bolt,
			},
		}},
		{"RunScopeWithNoParentKeepsItsPairAlone", hub(withParent("b", "")), fabriccore.OriginTargetChoice{
			CodeDir: "/hub/main",
			Pairs:   []string{"b"},
			Targets: []fabriccore.OriginTarget{code("/hub/b", "b", "b", false, true), records("/hub/b-weft", "b-weft", "/hub/b", "b", false, true), bolt},
		}},
		{"UnregisteredRunIsRefused", hub(run("x", false)), fabriccore.OriginTargetChoice{Refusal: &fabriccore.Refusal{
			Reason:     "origin reconcile of run x: no pair worktree /hub/x",
			WayForward: "check that the slug names a pair of this hub; a run whose pair is gone takes no run-scoped reconcile",
		}}},
		{"UnregisteredRunMayBeAbsent", hub(run("x", true)), fabriccore.OriginTargetChoice{
			CodeDir: "/hub/main", Pairs: []string{"x"}, Absent: true, Targets: []fabriccore.OriginTarget{bolt},
		}},
		{"PrunableRunMayBeAbsent", hub(run("gone", true)), fabriccore.OriginTargetChoice{
			CodeDir: "/hub/main", Pairs: []string{"gone"}, Absent: true, Targets: []fabriccore.OriginTarget{bolt},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.ChooseOriginTargets(tt.facts); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ChooseOriginTargets() = %+v; want %+v", got, tt.want)
			}
		})
	}

	t.Run("UntrackedBranchesAreDropped", func(t *testing.T) {
		t.Parallel()
		tracked := fabriccore.OriginTarget{Branch: "a", Tracking: "abc", TrackingFound: true}
		got := fabriccore.TrackedOriginTargets([]fabriccore.OriginTarget{{Branch: "never-pushed"}, tracked})
		if want := []fabriccore.OriginTarget{tracked}; !reflect.DeepEqual(got, want) {
			t.Errorf("TrackedOriginTargets() = %+v; want %+v", got, want)
		}
	})
}
