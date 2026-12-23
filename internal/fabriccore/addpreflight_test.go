// addpreflight_test.go tests the rules an add applies before it makes anything.

package fabriccore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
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
		tests := []struct {
			name    string
			facts   fabriccore.AddParentFacts
			refused bool
		}{
			{"Forkable", facts(nil), false},
			{"ForkableOnAnotherPrefixWithRecords", facts(func(f *fabriccore.AddParentFacts) {
				f.Branch, f.HasRecordsBranch = "them/beam", true
			}), false},
			{"NoWorktree", facts(func(f *fabriccore.AddParentFacts) { f.Found = false }), true},
			{"Prime", facts(func(f *fabriccore.AddParentFacts) { f.IsPrime = true }), true},
			{"DetachedOrUnborn", facts(func(f *fabriccore.AddParentFacts) { f.DetachedOrUnborn = true }), true},
			{"AnotherBranch", facts(func(f *fabriccore.AddParentFacts) { f.Branch = "elsewhere" }), true},
		}
		for _, tt := range tests {
			if refusal := fabriccore.RefuseAddParent(tt.facts); (refusal != nil) != tt.refused {
				t.Errorf("%s: RefuseAddParent() = %v; want refused %v", tt.name, refusal, tt.refused)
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
