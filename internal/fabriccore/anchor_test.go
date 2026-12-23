// anchor_test.go tests the anchor stop, the refused anchor segments and which changes an anchor move may discard.

package fabriccore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAnchorRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("WeftAnchorStop", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			facts    fabriccore.AnchorStopFacts
			want     string
			wantStop bool
		}{
			{"EqualAnchors", fabriccore.AnchorStopFacts{HeadAnchor: "h", UpstreamAnchor: "h", Reset: true}, "", false},
			{"ResetWithADifference", fabriccore.AnchorStopFacts{HeadAnchor: "h", UpstreamAnchor: "u", Reset: true}, "u", true},
			{"UpstreamAddsNothing", fabriccore.AnchorStopFacts{HeadAnchor: "h", UpstreamAnchor: "u", TakenRead: true}, "", false},
			{"OnlyUpstreamMoved", fabriccore.AnchorStopFacts{HeadAnchor: "h", UpstreamAnchor: "u", TakenRead: true, Taken: 1, BaseRead: true, BaseAnchor: "h"}, "u", true},
			{"HeadMoved", fabriccore.AnchorStopFacts{HeadAnchor: "h", UpstreamAnchor: "u", TakenRead: true, Taken: 1, BaseRead: true, BaseAnchor: "u"}, "h", true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				want, stop, next := fabriccore.WeftAnchorStop(tt.facts)
				if want != tt.want || stop != tt.wantStop || next != "" {
					t.Errorf("WeftAnchorStop(%+v) = (%q, %v, %q); want (%q, %v) with no read", tt.facts, want, stop, next, tt.want, tt.wantStop)
				}
			})
		}
	})

	t.Run("AnchorSegmentRefusal", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name        string
			segment     string
			isLink      bool
			wantRefused bool
		}{
			{"Reserved", "_lym", false, true},
			{"Link", "a", true, true},
			{"Clean", "a", false, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.AnchorSegmentRefusal("a/_lym", tt.segment, "/code/a", []string{"_lym"}, tt.isLink); (got != "") != tt.wantRefused {
					t.Errorf("AnchorSegmentRefusal(%q, link %v) = %q; want refused %v", tt.segment, tt.isLink, got, tt.wantRefused)
				}
			})
		}
	})

	t.Run("UnsettledMoveSource", func(t *testing.T) {
		t.Parallel()
		content, marker := fabriccore.UnsettledMoveSource([]string{"sub/new", "m"}, "m")
		if !slices.Equal(content, []string{"sub/new"}) || !marker {
			t.Errorf("UnsettledMoveSource() = (%q, %v); want ([sub/new], true)", content, marker)
		}
		if got := fabriccore.UnsettledMoveSourceMessage("beam", "sub", "/w", "m", content, false); got == "" {
			t.Error("UnsettledMoveSourceMessage(changed content) is empty; want a refusal")
		}
		want := "the weft of beam holds an uncommitted change of m; drop it with `git -C /w restore m`, then run the verb again"
		if got := fabriccore.UnsettledMoveSourceMessage("beam", "sub", "/w", "m", nil, true); got != want {
			t.Errorf("UnsettledMoveSourceMessage(changed marker) = %q; want %q", got, want)
		}
	})

	t.Run("UnaccountedMoveChanges", func(t *testing.T) {
		t.Parallel()
		renamed := fabriccore.MoveChange{Index: 'R', Worktree: ' ', Path: "sub/_lym/a.md", From: "_lym/a.md", SameAsSource: true}
		unstagedDeletion := fabriccore.MoveChange{Index: ' ', Worktree: 'D', Path: "_lym/a.md"}
		untrackedCopy := fabriccore.MoveChange{Index: '?', Worktree: '?', Path: "sub/_lym/a.md", SameAsSource: true}
		marker := fabriccore.MoveChange{Index: ' ', Worktree: 'M', Path: "m"}
		tests := []struct {
			name    string
			changes []fabriccore.MoveChange
			want    []string
		}{
			{"TheMovesRenameAndMarkerAreItsOwn", []fabriccore.MoveChange{renamed, marker}, nil},
			{"AnUnstagedDeletionAndItsUntrackedCopyAreItsOwn", []fabriccore.MoveChange{unstagedDeletion, untrackedCopy}, nil},
			{"ACopyWithOtherContentAccountsForNeitherHalf", []fabriccore.MoveChange{
				unstagedDeletion, {Index: '?', Worktree: '?', Path: "sub/_lym/a.md"},
			}, []string{"_lym/a.md", "sub/_lym/a.md"}},
			{"ADeletionWithNoCopyIsNot", []fabriccore.MoveChange{unstagedDeletion}, []string{"_lym/a.md"}},
			{"ARenameWithOtherContentIsNot", []fabriccore.MoveChange{{Index: 'R', Worktree: ' ', Path: "sub/_lym/a.md", From: "_lym/a.md"}}, []string{"sub/_lym/a.md"}},
			{"AnEditWrittenAfterTheKillIsNot", []fabriccore.MoveChange{renamed, {Index: ' ', Worktree: 'M', Path: "_lym/run.json"}}, []string{"_lym/run.json"}},
			{"AnUntrackedFileIsNot", []fabriccore.MoveChange{{Index: '?', Worktree: '?', Path: "_lym/new.md"}}, []string{"_lym/new.md"}},
			{"AnEditOfAMovedFileIsNot", []fabriccore.MoveChange{{Index: 'R', Worktree: 'M', Path: "sub/_lym/a.md", From: "_lym/a.md"}}, []string{"sub/_lym/a.md"}},
			{"ARenameToAnotherPathIsNot", []fabriccore.MoveChange{{Index: 'R', Worktree: ' ', Path: "sub/_lym/b.md", From: "_lym/a.md", SameAsSource: true}}, []string{"sub/_lym/b.md"}},
			{"AStagedAdditionUnderTheOldAnchorIsNot", []fabriccore.MoveChange{{Index: 'A', Worktree: ' ', Path: "_lym/b.md"}}, []string{"_lym/b.md"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got := fabriccore.UnaccountedMoveChanges(tt.changes, ".", "sub", []string{"_lym"}, "m")
				if !slices.Equal(got, tt.want) {
					t.Errorf("UnaccountedMoveChanges(%+v) = %q; want %q", tt.changes, got, tt.want)
				}
			})
		}
	})
}
