// addpreflight_test.go tests the rules an add applies before it makes anything.

package fabriccore_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAddPreflightRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Parent", func(t *testing.T) {
		t.Parallel()

		facts := func(change func(*fabriccore.AddParentFacts)) fabriccore.AddParentFacts {
			f := fabriccore.AddParentFacts{
				Parent: "beam", ParentPath: "/hub/beam", Found: true, HeadRead: true,
				Branch: "me/beam", PairNames: []string{"me/beam", "beam"},
			}
			if change != nil {
				change(&f)
			}
			return f
		}
		const checkout = "; way forward: run `lym fabric checkout me/beam` in /hub/beam, then re-run the add"
		tests := []struct {
			name  string
			facts fabriccore.AddParentFacts
			// want is the refusal's printed message, empty for a forkable parent.
			want string
		}{
			{"Forkable", facts(nil), ""},
			{"ForkableOnTheBareName", facts(func(f *fabriccore.AddParentFacts) { f.Branch = "beam" }), ""},
			{"ForkableOnAnotherPrefixWithRecords", facts(func(f *fabriccore.AddParentFacts) {
				f.Branch, f.HasRecordsBranch = "them/beam", true
			}), ""},
			{"EntryFactsAloneRefuseNoHead", fabriccore.AddParentFacts{Parent: "beam", ParentPath: "/hub/beam", Found: true}, ""},
			{"NoWorktree", facts(func(f *fabriccore.AddParentFacts) { f.Found = false }),
				"--parent \"beam\" is not a pair of this hub: no linked worktree at /hub/beam; way forward: run `lym fabric pairs` to list the hub's pairs and name one of them"},
			{"Prime", facts(func(f *fabriccore.AddParentFacts) { f.IsPrime = true }),
				"--parent \"beam\" names the prime; way forward: drop --parent and run the add from the prime, since without --parent the add forks from the acting worktree's HEAD"},
			{"DetachedOrUnborn", facts(func(f *fabriccore.AddParentFacts) { f.DetachedOrUnborn = true }),
				"--parent \"beam\" is on a detached HEAD or an unborn branch and has no branch to fork from" + checkout},
			{"AnotherBranch", facts(func(f *fabriccore.AddParentFacts) { f.Branch = "elsewhere" }),
				"--parent \"beam\" has \"elsewhere\" checked out, not its own pair branch \"me/beam\"" + checkout},
		}
		for _, tt := range tests {
			got := ""
			if refusal := fabriccore.RefuseAddParent(tt.facts); refusal != nil {
				got = refusal.Error()
			}
			if got != tt.want {
				t.Errorf("%s: RefuseAddParent() = %q; want %q", tt.name, got, tt.want)
			}
		}
	})

	t.Run("AdoptCheckedOut", func(t *testing.T) {
		t.Parallel()

		entry := func(path, branch string, prunable bool) fabriclayout.WorktreeEntry {
			return fabriclayout.WorktreeEntry{Path: path, Branch: branch, Prunable: prunable}
		}
		tests := []struct {
			name          string
			code, records []fabriclayout.WorktreeEntry
			want          *fabriccore.AdoptCheckedOut
		}{
			{"CodeBeforeRecords",
				[]fabriclayout.WorktreeEntry{entry("/a", "task", false), entry("/b", "task", false)},
				[]fabriclayout.WorktreeEntry{entry("/r", "task-records", false)},
				&fabriccore.AdoptCheckedOut{Branch: "task", Path: "/a"}},
			{"RecordsWorktree", []fabriclayout.WorktreeEntry{entry("/a", "other", false)},
				[]fabriclayout.WorktreeEntry{entry("/r", "task-records", false)},
				&fabriccore.AdoptCheckedOut{Branch: "task-records", Path: "/r", Records: true}},
			{"PrunableEntriesArePassedOver", []fabriclayout.WorktreeEntry{entry("/a", "task", true)},
				[]fabriclayout.WorktreeEntry{entry("/r", "task-records", true)}, nil},
			{"NoHolder", nil, nil, nil},
		}
		for _, tt := range tests {
			if got := fabriccore.FindAdoptCheckedOut(tt.code, tt.records, "task", "task-records"); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s: FindAdoptCheckedOut() = %+v; want %+v", tt.name, got, tt.want)
			}
		}
	})

	t.Run("NewPairAnchor", func(t *testing.T) {
		t.Parallel()

		tests := []struct{ name, requested, want string }{
			{"EmptyAsksForNoMove", "", ""},
			{"TheForkPointsOwnAsksForNoMove", "backend/", ""},
			{"AnotherMovesThere", "frontend", "frontend"},
		}
		for _, tt := range tests {
			if got := fabriccore.NewPairAnchor(tt.requested, "backend"); got != tt.want {
				t.Errorf("%s: NewPairAnchor(%q) = %q; want %q", tt.name, tt.requested, got, tt.want)
			}
		}
	})
}
