// anchor_test.go tests the rules of the anchor marker, the anchor stop, an anchor target and the move record.

package fabriccore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAnchorRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("EmptyMarkerMessage", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name      string
			committed bool
			want      string
		}{
			{"CommittedHoldsAnAnchor", true, "m at /w/m is empty, so its anchor is unreadable; run `git -C /w restore m` to bring back the committed anchor, then re-run this verb"},
			{"NothingToRestore", false, "m at /w/m is empty, so its anchor is unreadable; write the anchor (or \".\" for the repo root) into it and commit it there with `git -C /w`, then re-run this verb"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.EmptyMarkerMessage("m", "/w/m", "/w", tt.committed); got != tt.want {
					t.Errorf("EmptyMarkerMessage(committed %v) = %q; want %q", tt.committed, got, tt.want)
				}
			})
		}
	})

	t.Run("ShallowestHolder", func(t *testing.T) {
		t.Parallel()
		names := []string{"_lym", ".lym"}
		tests := []struct {
			name      string
			dirs      []string
			want      string
			wantFound bool
		}{
			{"RootHolder", []string{"a", "a/_lym", "_lym", ""}, ".", true},
			{"TieAtOneDepthGoesToTheSmallerPath", []string{"b/x/_lym", "a/y/_lym"}, "a/y", true},
			{"ShallowerWins", []string{"a/b/_lym", "d/.lym"}, "d", true},
			{"NoneHoldsAName", []string{"docs", ""}, "", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, found := fabriccore.ShallowestHolder(tt.dirs, names)
				if got != tt.want || found != tt.wantFound {
					t.Errorf("ShallowestHolder(%q) = (%q, %v); want (%q, %v)", tt.dirs, got, found, tt.want, tt.wantFound)
				}
			})
		}
	})

	t.Run("WeftAnchorStop", func(t *testing.T) {
		t.Parallel()
		differing := fabriccore.AnchorStopFacts{HeadAnchor: "h", UpstreamAnchor: "u"}
		taken := differing
		taken.TakenRead, taken.Taken = true, 1
		tests := []struct {
			name     string
			facts    fabriccore.AnchorStopFacts
			want     string
			wantStop bool
			wantNext fabriccore.Field
		}{
			{"EqualAnchors", fabriccore.AnchorStopFacts{HeadAnchor: "h", UpstreamAnchor: "h", Reset: true}, "", false, ""},
			{"ResetWithADifference", fabriccore.AnchorStopFacts{HeadAnchor: "h", UpstreamAnchor: "u", Reset: true}, "u", true, ""},
			{"TakenCommitsUnread", differing, "", false, fabriccore.FieldAnchorTaken},
			{"UpstreamAddsNothing", fabriccore.AnchorStopFacts{HeadAnchor: "h", UpstreamAnchor: "u", TakenRead: true}, "", false, ""},
			{"BaseUnread", taken, "", false, fabriccore.FieldAnchorBase},
			{"OnlyUpstreamMoved", fabriccore.AnchorStopFacts{HeadAnchor: "h", UpstreamAnchor: "u", TakenRead: true, Taken: 1, BaseRead: true, BaseAnchor: "h"}, "u", true, ""},
			{"HeadMoved", fabriccore.AnchorStopFacts{HeadAnchor: "h", UpstreamAnchor: "u", TakenRead: true, Taken: 1, BaseRead: true, BaseAnchor: "u"}, "h", true, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				want, stop, next := fabriccore.WeftAnchorStop(tt.facts)
				if want != tt.want || stop != tt.wantStop || next != tt.wantNext {
					t.Errorf("WeftAnchorStop(%+v) = (%q, %v, %q); want (%q, %v, %q)", tt.facts, want, stop, next, tt.want, tt.wantStop, tt.wantNext)
				}
			})
		}
	})

	t.Run("StopWords", func(t *testing.T) {
		t.Parallel()
		want := "the weft of beam and origin's tip carry different anchors, origin's being \"sub\", so moving it to origin's tip would cross an anchor change; run `lym fabric anchor beam --set sub`, then re-run the same `lym adopt`"
		if got := fabriccore.DropLocalAnchorChangeMessage("beam", "sub"); got != want {
			t.Errorf("DropLocalAnchorChangeMessage() = %q; want %q", got, want)
		}
		reason, wayForward := fabriccore.UpstreamAnchorStopWords("beam", "sub", "/code")
		wantReason := "origin's weft branch carries another anchor marker than this checkout, so its commits cannot be taken in without crossing an anchor change"
		wantWay := "run `lym fabric anchor beam --set sub` in /code, which integrates the other marker, then re-run this command"
		if reason != wantReason || wayForward != wantWay {
			t.Errorf("UpstreamAnchorStopWords() = (%q, %q); want (%q, %q)", reason, wayForward, wantReason, wantWay)
		}
	})

	t.Run("AnchorSegmentRefusal", func(t *testing.T) {
		t.Parallel()
		reservedWording := "the anchor a/_lym has the segment \"_lym\", which fabric reserves; choose another directory of the warp checkout"
		tests := []struct {
			name    string
			segment string
			isLink  bool
			want    string
		}{
			{"Reserved", "_lym", false, reservedWording},
			{"Link", "a", true, "the anchor a/_lym passes through the link /code/a; choose another directory of the warp checkout"},
			{"ReservedAndALink", "_lym", true, reservedWording},
			{"Clean", "a", false, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.AnchorSegmentRefusal("a/_lym", tt.segment, "/code/a", []string{"_lym"}, tt.isLink); got != tt.want {
					t.Errorf("AnchorSegmentRefusal(%q, link %v) = %q; want %q", tt.segment, tt.isLink, got, tt.want)
				}
			})
		}
	})

	t.Run("UnsettledMoveSource", func(t *testing.T) {
		t.Parallel()
		markerWording := "the weft of beam holds an uncommitted change of m; drop it with `git -C /w restore m`, then run the verb again"
		contentWording := func(paths string) string {
			return "the weft of beam holds uncommitted or untracked changes under sub (" + paths + "); commit them with `lym fabric commit` or remove the files, then run the verb again"
		}
		tests := []struct {
			name        string
			changed     []string
			wantContent []string
			wantMarker  bool
			wantMessage string
		}{
			{"RenameCountsByItsNewPath", []string{"sub/new", "m"}, []string{"sub/new"}, true, contentWording("sub/new")},
			{"MarkerAlone", []string{"m"}, nil, true, markerWording},
			{"ContentAlone", []string{"sub/a", "sub/b"}, []string{"sub/a", "sub/b"}, false, contentWording("sub/a, sub/b")},
			{"Clean", nil, nil, false, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				content, marker := fabriccore.UnsettledMoveSource(tt.changed, "m")
				if !slices.Equal(content, tt.wantContent) || marker != tt.wantMarker {
					t.Errorf("UnsettledMoveSource(%q) = (%q, %v); want (%q, %v)", tt.changed, content, marker, tt.wantContent, tt.wantMarker)
				}
				if got := fabriccore.UnsettledMoveSourceMessage("beam", "sub", "/w", "m", content, marker); got != tt.wantMessage {
					t.Errorf("UnsettledMoveSourceMessage(%q) = %q; want %q", tt.changed, got, tt.wantMessage)
				}
			})
		}
	})

	t.Run("UnaccountedMoveChanges", func(t *testing.T) {
		t.Parallel()
		const rerun = "`lym fabric anchor beam --set sub`"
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
			{"AStagedDeletionUnderTheOldAnchorAndAdditionUnderTheNewAreItsOwn", []fabriccore.MoveChange{
				{Index: 'D', Worktree: ' ', Path: "_lym/a.md"}, {Index: 'A', Worktree: ' ', Path: "sub/_lym/a.md", SameAsSource: true},
			}, nil},
			{"AnUnstagedDeletionAndItsUntrackedCopyAreItsOwn", []fabriccore.MoveChange{unstagedDeletion, untrackedCopy}, nil},
			{"ACopyWhoseSourceAnUndoRestoredIsItsOwn", []fabriccore.MoveChange{untrackedCopy}, nil},
			{"ACopyWithOtherContentAccountsForNeitherHalf", []fabriccore.MoveChange{
				unstagedDeletion, {Index: '?', Worktree: '?', Path: "sub/_lym/a.md"},
			}, []string{"_lym/a.md", "sub/_lym/a.md"}},
			{"ADeletionWithNoCopyIsNot", []fabriccore.MoveChange{
				unstagedDeletion, {Index: 'D', Worktree: ' ', Path: "_lym/b.md"},
			}, []string{"_lym/a.md", "_lym/b.md"}},
			{"AStagedAdditionWithNoSourceIsNot", []fabriccore.MoveChange{{Index: 'A', Worktree: ' ', Path: "sub/_lym/c.md"}}, []string{"sub/_lym/c.md"}},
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
		want := "the weft of beam at /w holds changes the interrupted anchor change did not make (_lym/run.json, _lym/new.md), " +
			"which finishing the change would discard; save them outside the weft and undo them in it, then run " + rerun
		if got := fabriccore.UnaccountedMoveChangesMessage("beam", "/w", rerun, []string{"_lym/run.json", "_lym/new.md"}); got != want {
			t.Errorf("UnaccountedMoveChangesMessage() = %q; want %q", got, want)
		}
		if got := fabriccore.UnaccountedMoveChangesMessage("beam", "/w", rerun, nil); got != "" {
			t.Errorf("UnaccountedMoveChangesMessage(no paths) = %q; want empty", got)
		}
	})

	t.Run("MoveRecord", func(t *testing.T) {
		t.Parallel()
		record := fabriclayout.MoveRecord{A: "a", B: "b", Kind: fabriclayout.MoveKindMove, PID: 42}
		tests := []struct {
			name                 string
			lockHeld, holderLive bool
			want                 string
		}{
			{"LockFree", false, false, "a change of the anchor of beam from a to b was interrupted; run `lym fabric anchor beam --set b` to finish it"},
			{"LockHeldByALiveHolder", true, true, "a change of the anchor of beam from a to b is in progress in process 42; wait for it to end, then run `lym fabric anchor beam --set b`"},
			{"LockHeldOverAStaleRecord", true, false, "a change of the anchor of beam is starting in another process; wait for it to end, then run the verb again"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.MoveRecordWayForward("beam", record, tt.lockHeld, tt.holderLive); got != tt.want {
					t.Errorf("MoveRecordWayForward(held %v, live %v) = %q; want %q", tt.lockHeld, tt.holderLive, got, tt.want)
				}
			})
		}
		want := "a change of the anchor of beam is starting in another process; wait for it to end"
		if got := fabriccore.StartingMoveStop("beam"); got != want {
			t.Errorf("StartingMoveStop() = %q; want %q", got, want)
		}
	})
}
