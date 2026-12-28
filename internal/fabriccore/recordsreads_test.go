// recordsreads_test.go tests the rules of set-aside paths and tag names, and of first-parent positions.

package fabriccore_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRecordsReadRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("ChangedPathsBecomeThePathsSetAside", func(t *testing.T) {
		t.Parallel()
		changed := []string{"new.txt", "gone.txt", "_lym/record.md", "_lym", "_lymother"}
		got := fabriccore.UncommittedPaths(changed, "weft", []string{"_lym/"})
		want := []fabriccore.UncommittedPath{
			{Rel: "new.txt", TreePath: "weft/new.txt"},
			{Rel: "gone.txt", TreePath: "weft/gone.txt"},
			{Rel: "_lymother", TreePath: "weft/_lymother"},
		}
		if !slices.Equal(got, want) {
			t.Errorf("UncommittedPaths() = %+v; want %+v", got, want)
		}
	})

	t.Run("SetAsideTagCarriesTheShortSHA", func(t *testing.T) {
		t.Parallel()
		want := "set-aside/neve/0123456789ab"
		if got := fabriccore.SetAsideTagName("set-aside/", "neve", "0123456789abcdef0123"); got != want {
			t.Errorf("SetAsideTagName() = %q; want %q", got, want)
		}
	})

	t.Run("PositionsCountFromTheRoot", func(t *testing.T) {
		t.Parallel()
		want := map[string]int{"third": 2, "second": 1, "root": 0}
		if got := fabriccore.FirstParentPositions([]string{"third", "second", "root"}); !maps.Equal(got, want) {
			t.Errorf("FirstParentPositions() = %v; want %v", got, want)
		}
	})
}
