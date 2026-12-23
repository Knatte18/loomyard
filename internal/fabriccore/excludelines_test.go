// excludelines_test.go tests which exclude lines fabric writes, appends and strips.

package fabriccore_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestExcludeLines(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("OfAnAnchor", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			anchorRel, wantPattern, wantWarpLine, wantRelDir, wantEntry string
		}{
			{".", "/_lym", "/.heddle", "_x", "/_x/"},
			{"backend", "/backend/_lym", "/backend/.heddle", "backend/_x", "/backend/_x/"},
		}
		for _, tt := range tests {
			if got := fabriccore.ExcludePattern(tt.anchorRel, "_lym"); got != tt.wantPattern {
				t.Errorf("ExcludePattern(%q, _lym) = %q; want %q", tt.anchorRel, got, tt.wantPattern)
			}
			if got := fabriccore.WarpExcludeLines(tt.anchorRel, []string{".heddle"}); !slices.Equal(got, []string{tt.wantWarpLine}) {
				t.Errorf("WarpExcludeLines(%q, .heddle) = %q; want %q alone", tt.anchorRel, got, tt.wantWarpLine)
			}
			if relDir, entry := fabriccore.AnchoredDirExclude(tt.anchorRel, "_x"); relDir != tt.wantRelDir || entry != tt.wantEntry {
				t.Errorf("AnchoredDirExclude(%q, _x) = %q, %q; want %q, %q", tt.anchorRel, relDir, entry, tt.wantRelDir, tt.wantEntry)
			}
		}
	})

	t.Run("Append", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name, content string
			lines         []string
			want          string
		}{
			{"PresentLineIsNotRepeated", "  /_lym  \nother\n", []string{"/_lym"}, "  /_lym  \nother\n"},
			{"OnlyTheMissingLine", "/_lym", []string{"/_lym", "/.lym", "/.lym"}, "/_lym\n/.lym\n"},
		}
		for _, tt := range tests {
			if got := fabriccore.WithExcludeLines(tt.content, tt.lines); got != tt.want {
				t.Errorf("%s: WithExcludeLines(%q, %q) = %q; want %q", tt.name, tt.content, tt.lines, got, tt.want)
			}
		}
	})

	t.Run("Strip", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name, anchorRel string
			// sameAnchor is the names whose line a sibling still needs at the same anchored path.
			sameAnchor    map[string]bool
			content, want string
		}{
			{"SiblingAtTheSameAnchorKeepsTheLine", "sub", map[string]bool{"_lym": true}, "/sub/_lym\n", "/sub/_lym\n"},
			{"LineOfAnotherAnchorStays", "sub", nil, "/_lym\n/sub/_lym\n", "/_lym\n"},
			{"OtherLinesKeepOrderAndSpacing", "sub", nil, "# header\n /sub/_lym \n\n  other  \n/sub/_extra\n", "# header\n\n  other  \n/sub/_extra\n"},
		}
		for _, tt := range tests {
			strip := fabriccore.ExcludeLinesToStrip(tt.anchorRel, []string{"_lym"}, tt.sameAnchor)
			if got := fabriccore.WithoutExcludeLines(tt.content, strip); got != tt.want {
				t.Errorf("%s: WithoutExcludeLines(%q, %v) = %q; want %q", tt.name, tt.content, strip, got, tt.want)
			}
		}
	})

	t.Run("SiblingCensus", func(t *testing.T) {
		t.Parallel()
		linked := func(anchorRel string, names ...string) fabriccore.SiblingFacts {
			sibling := fabriccore.SiblingFacts{AnchorRel: anchorRel, Needed: map[string]bool{}}
			for _, name := range names {
				sibling.Needed[name] = true
			}
			return sibling
		}
		all := map[string]bool{"_lym": true, ".lym": true}
		tests := []struct {
			name   string
			census fabriccore.SiblingCensus
			want   map[string]bool
		}{
			{"SiblingAtTheSameAnchorKeepsItsNames", fabriccore.SiblingCensus{Siblings: []fabriccore.SiblingFacts{linked("sub", "_lym")}},
				map[string]bool{"_lym": true, ".lym": false}},
			{"SiblingAtAnotherAnchorKeepsNothing", fabriccore.SiblingCensus{Siblings: []fabriccore.SiblingFacts{linked(".", "_lym", ".lym")}},
				map[string]bool{"_lym": false, ".lym": false}},
			{"UnlistedWorktreesKeepEveryName", fabriccore.SiblingCensus{ListFailed: true}, all},
			{"UnreadSiblingAnchorKeepsEveryName", fabriccore.SiblingCensus{Siblings: []fabriccore.SiblingFacts{
				linked("sub"), {AnchorError: "unreadable"},
			}}, all},
		}
		for _, tt := range tests {
			got := fabriccore.NamesWiredInSiblings(tt.census, "sub", []string{"_lym", ".lym"})
			if !maps.Equal(got, tt.want) {
				t.Errorf("%s: NamesWiredInSiblings() = %v; want %v", tt.name, got, tt.want)
			}
		}

		scratch := []struct {
			name   string
			census fabriccore.SiblingCensus
			want   bool
		}{
			{"NoSiblingEntryDropsTheLine", fabriccore.SiblingCensus{Siblings: []fabriccore.SiblingFacts{{}}}, false},
			{"SiblingEntryHoldsTheLine", fabriccore.SiblingCensus{Siblings: []fabriccore.SiblingFacts{{}, {ScratchPresent: true}}}, true},
			{"UninspectedSiblingEntryHoldsTheLine", fabriccore.SiblingCensus{Siblings: []fabriccore.SiblingFacts{{ScratchError: "denied"}}}, true},
			{"UnlistedWorktreesHoldTheLine", fabriccore.SiblingCensus{ListFailed: true}, true},
		}
		for _, tt := range scratch {
			if got := fabriccore.ScratchHeldBySibling(tt.census); got != tt.want {
				t.Errorf("%s: ScratchHeldBySibling() = %v; want %v", tt.name, got, tt.want)
			}
		}
	})
}
