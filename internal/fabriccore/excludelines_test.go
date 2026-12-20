// excludelines_test.go tests which exclude lines fabric writes, appends and strips.

package fabriccore_test

import (
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestExcludeLines(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Pattern", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name, anchorRel, link, want string
		}{
			{"RootAnchor", ".", "_lym", "/_lym"},
			{"SubpathAnchor", "backend", ".lym", "/backend/.lym"},
			{"OSSeparator", filepath.Join("apps", "backend"), "_lym", "/apps/backend/_lym"},
		}
		for _, tt := range tests {
			if got := fabriccore.ExcludePattern(tt.anchorRel, tt.link); got != tt.want {
				t.Errorf("%s: ExcludePattern(%q, %q) = %q; want %q", tt.name, tt.anchorRel, tt.link, got, tt.want)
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
			{"ToEmpty", "", []string{"/_lym", "/.lym"}, "/_lym\n/.lym\n"},
			{"ToContentLackingANewline", "other", []string{"/_lym"}, "other\n/_lym\n"},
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
			{"SiblingAtTheSameAnchorKeepsTheLine", ".", map[string]bool{"_lym": true}, "/_lym\n", "/_lym\n"},
			{"SiblingAtTheSubAnchorKeepsTheSubLine", "sub", map[string]bool{"_lym": true}, "/sub/_lym\n", "/sub/_lym\n"},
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

	t.Run("WarpLines", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name, anchorRel string
			want            []string
		}{
			{"RootAnchor", ".", []string{"/CLAUDE.local.md", "/.heddle"}},
			{"SubpathAnchor", "backend", []string{"/backend/CLAUDE.local.md", "/backend/.heddle"}},
		}
		for _, tt := range tests {
			got := fabriccore.WarpExcludeLines(tt.anchorRel, []string{"CLAUDE.local.md", ".heddle"})
			if !slices.Equal(got, tt.want) {
				t.Errorf("%s: WarpExcludeLines(%q) = %q; want %q", tt.name, tt.anchorRel, got, tt.want)
			}
		}
	})

	t.Run("AnchoredDir", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name, anchorRel, wantRelDir, wantEntry string
		}{
			{"RootAnchor", ".", "_x", "/_x/"},
			{"SubpathAnchor", "backend", "backend/_x", "/backend/_x/"},
		}
		for _, tt := range tests {
			relDir, entry := fabriccore.AnchoredDirExclude(tt.anchorRel, "_x")
			if relDir != tt.wantRelDir || entry != tt.wantEntry {
				t.Errorf("%s: AnchoredDirExclude(%q, \"_x\") = %q, %q; want %q, %q",
					tt.name, tt.anchorRel, relDir, entry, tt.wantRelDir, tt.wantEntry)
			}
		}
	})
}
