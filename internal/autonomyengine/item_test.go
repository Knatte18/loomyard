// item_test.go pins each item kind's disposition at each level, unread included.

package autonomyengine_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDisposition_ByKindAndLevel pins what becomes of each item at halts, full and an unread level.
// A mailed item's disposition is the verdict its forward file names.
// An item the module takes itself is named by its row's verdict.
// Under module the module acts, and under the other cells the item reaches the orch or nobody.
func TestDisposition_ByKindAndLevel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	stencilsDir := t.TempDir()
	stencilkit.SeedInto(t, stencilsDir)

	tests := []struct {
		name string
		// item is the mailed item, nil for one the module takes itself.
		item *autonomyengine.Item
		// action is the row of an item the module takes itself.
		action              stopclass.Action
		halts, full, unread string
	}{
		{
			name:  "HaltNotice",
			item:  &autonomyengine.Item{Kind: autonomyengine.KindRunNotice, Slug: "p", Sender: "ly:DOBBY", Line: "p halted at Code-Review"},
			halts: "orch", full: "orch", unread: "orch",
		},
		{
			name:  "Question",
			item:  &autonomyengine.Item{Kind: autonomyengine.KindQuestion, Slug: "p", Sender: "ly:p:darn", ID: 4, Line: "which schema?"},
			halts: "orch", full: "orch", unread: "orch",
		},
		{
			name:  "HandOn",
			item:  &autonomyengine.Item{Kind: autonomyengine.KindQuestion, Slug: "p", Sender: "ly:p:darn", ID: 5, Line: "which index?", HandOn: "the answerer escalated: open"},
			halts: "orch", full: "orch", unread: "orch",
		},
		{
			name:  "RunWatchNotice",
			item:  &autonomyengine.Item{Kind: autonomyengine.KindRunWatch, Slug: "p", Sender: "ly:DOBBY", Line: "[run watch] p: Plan-Write"},
			halts: "info", full: "info", unread: "info",
		},
		{
			name:  "PlainReport",
			item:  &autonomyengine.Item{Kind: autonomyengine.KindReport, Sender: "ly:DOBBY", Line: "[dobby report] 3 events"},
			halts: "info", full: "info", unread: "info",
		},
		{name: "StaleRulingNote", action: stopclass.ActionTidyRemoveNote, halts: "operator", full: "module", unread: "operator"},
		{
			name:  "DraftOffer",
			item:  &autonomyengine.Item{Kind: autonomyengine.KindDraftOffer, Slug: "p", Sender: "ly:AUTONOMY", Line: "draft task p can be released"},
			halts: "operator", full: "orch", unread: "operator",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cases := []struct {
				level stopclass.Level
				read  bool
				want  string
			}{
				{stopclass.LevelHalts, true, tt.halts},
				{stopclass.LevelFull, true, tt.full},
				{stopclass.LevelFull, false, tt.unread},
			}
			for _, c := range cases {
				if got := disposition(t, stencilsDir, tt.item, tt.action, c.level, c.read); got != c.want {
					t.Errorf("disposition at %s (read %v) = %q; want %q", c.level, c.read, got, c.want)
				}
			}
		})
	}
}

// disposition answers what becomes of item, or of the row action when item is nil, at level.
// A mailed item answers the verdict its forward file's first line names; a hand-on's file also quotes its reason.
func disposition(t *testing.T, stencilsDir string, item *autonomyengine.Item, action stopclass.Action, level stopclass.Level, read bool) string {
	t.Helper()
	if item == nil {
		return string(stopclass.Decide(action, stopclass.Reading{Level: level, Read: read}))
	}
	verdict, asksStep := autonomyengine.VerdictOf(item.Kind, stopclass.Reading{Level: level, Read: read})
	path, err := autonomyengine.WriteForward(stencilsDir, autonomyengine.PathsAt(t.TempDir()), *item, autonomyengine.InstructionOf(item.Kind, verdict, asksStep))
	if err != nil {
		t.Fatalf("WriteForward(%s) = _, %v; want nil error", item.Kind, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = _, %v; want nil error", path, err)
	}
	if item.HandOn != "" && !strings.Contains(string(raw), item.HandOn) {
		t.Errorf("the forward of a hand-on lacks its reason %q:\n%s", item.HandOn, raw)
	}
	header, _, _ := strings.Cut(string(raw), "\n")
	_, label, _ := strings.Cut(header, "verdict: ")
	return label
}
