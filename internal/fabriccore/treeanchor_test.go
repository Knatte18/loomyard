// treeanchor_test.go tests the rules that settle a committed tree's anchor and move paths between anchors.

package fabriccore_test

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBlankMarker(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		content string
		want    bool
	}{
		{"Empty", "", true},
		{"WhiteSpaceOnly", " \n\t", true},
		{"HoldsAnAnchor", "sub\n", false},
		{"HoldsTheRoot", ".", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.BlankMarker(tt.content); got != tt.want {
				t.Errorf("BlankMarker(%q) = %v; want %v", tt.content, got, tt.want)
			}
		})
	}
}

func TestTreeAnchor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	unusable := errors.New("unusable")
	names := []string{"_lym", ".lym"}
	tests := []struct {
		name    string
		facts   fabriccore.TreeAnchorFacts
		want    string
		wantErr error
	}{
		{"MarkerWins", fabriccore.TreeAnchorFacts{MarkerFound: true, Marker: "sub", MarkerAnchor: "sub", Dirs: []string{"_lym"}, Names: names}, "sub", nil},
		{"BlankMarkerCountsAsNone", fabriccore.TreeAnchorFacts{MarkerFound: true, Marker: "", Dirs: []string{"sub", "sub/_lym"}, Names: names}, "sub", nil},
		{"UnusableMarkerIsAnError", fabriccore.TreeAnchorFacts{MarkerFound: true, Marker: "../out", MarkerErr: unusable, Dirs: []string{"_lym"}, Names: names}, "", unusable},
		{"NoMarkerTakesTheShallowestHolder", fabriccore.TreeAnchorFacts{Dirs: []string{"a/b/_lym", "d/.lym"}, Names: names}, "d", nil},
		{"RootHolderIsDot", fabriccore.TreeAnchorFacts{Dirs: []string{"a", "_lym"}, Names: names, Fallback: "fb"}, ".", nil},
		{"NoWiredNameAnswersTheFallback", fabriccore.TreeAnchorFacts{Dirs: []string{"docs"}, Names: names, Fallback: "the-fallback"}, "the-fallback", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := fabriccore.TreeAnchor(tt.facts)
			if !errors.Is(err, tt.wantErr) || got != tt.want {
				t.Errorf("TreeAnchor(%+v) = (%q, %v); want (%q, %v)", tt.facts, got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestAnchorJoin(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		anchor string
		want   string
	}{
		{"RootAnchor", ".", "_lym"},
		{"NestedAnchor", "a/b", "a/b/_lym"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.AnchorJoin(tt.anchor, "_lym"); got != tt.want {
				t.Errorf("AnchorJoin(%q, _lym) = %q; want %q", tt.anchor, got, tt.want)
			}
		})
	}
}

func TestMoveUnderAnchor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	names := []string{"_lym", ".lym"}
	tests := []struct {
		name     string
		filePath string
		from, to string
		want     string
	}{
		{"UnderAWiredName", "a/_lym/one.txt", "a", "b", "b/_lym/one.txt"},
		{"SecondWiredName", "a/.lym/x/y", "a", "b/c", "b/c/.lym/x/y"},
		{"FromTheRoot", "_lym/one.txt", ".", "b", "b/_lym/one.txt"},
		{"ToTheRoot", "a/_lym/one.txt", "a", ".", "_lym/one.txt"},
		{"SameAnchorIsUnmoved", "a/_lym/one.txt", "a", "a", "a/_lym/one.txt"},
		{"MarkerIsUnmoved", ".lym-anchor", "a", "b", ".lym-anchor"},
		{"OutsideEveryWiredNameIsUnmoved", "a/src/main.go", "a", "b", "a/src/main.go"},
		{"WiredNameAtAnotherAnchorIsUnmoved", "z/_lym/one.txt", "a", "b", "z/_lym/one.txt"},
		{"WiredNameItselfIsUnmoved", "a/_lym", "a", "b", "a/_lym"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.MoveUnderAnchor(tt.filePath, tt.from, tt.to, names, ".lym-anchor"); got != tt.want {
				t.Errorf("MoveUnderAnchor(%q, %q, %q) = %q; want %q", tt.filePath, tt.from, tt.to, got, tt.want)
			}
		})
	}
}
