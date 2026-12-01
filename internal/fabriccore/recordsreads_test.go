// recordsreads_test.go tests the rules of records tags, set-aside paths and tag names, and first-parent positions.

package fabriccore_test

import (
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRecordsReadRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	early := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	late := early.Add(time.Hour)
	local := []fabriclayout.RecordsTag{
		{Name: "d-both", Commit: "c4", CommitterTime: late},
		{Name: "b-local", Commit: "c2", CommitterTime: late},
	}
	origin := map[string]string{"d-both": "c4", "c-origin": "c3", "a-origin": "c1"}

	t.Run("OriginOnlyTagsAreNamedSorted", func(t *testing.T) {
		t.Parallel()
		want := []string{"a-origin", "c-origin"}
		if got := fabriccore.OriginOnlyTags(local, origin); !slices.Equal(got, want) {
			t.Errorf("OriginOnlyTags() = %q; want %q", got, want)
		}
	})

	t.Run("TagsOrderByTimeThenNameWithOriginMarks", func(t *testing.T) {
		t.Parallel()
		got := fabriccore.RecordsTagOrder(local, origin, map[string]time.Time{"a-origin": late, "c-origin": early})
		want := []fabriclayout.RecordsTag{
			{Name: "c-origin", Commit: "c3", OnOrigin: true, OriginOnly: true, CommitterTime: early},
			{Name: "a-origin", Commit: "c1", OnOrigin: true, OriginOnly: true, CommitterTime: late},
			{Name: "b-local", Commit: "c2", CommitterTime: late},
			{Name: "d-both", Commit: "c4", OnOrigin: true, CommitterTime: late},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("RecordsTagOrder() = %+v; want %+v", got, want)
		}
	})

	t.Run("PorcelainListingParsesToThePathsSetAside", func(t *testing.T) {
		t.Parallel()
		porcelain := "R  new.txt\x00old.txt\x00 D gone.txt\x00?? _lym/record.md\x00?? _lym\x00?? _lymother\x00??\x00"
		got := fabriccore.UncommittedPaths(porcelain, "weft", []string{"_lym/"})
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
		tests := []struct {
			name        string
			newestFirst []string
			want        map[string]int
		}{
			{"ThreeCommits", []string{"third", "second", "root"}, map[string]int{"third": 2, "second": 1, "root": 0}},
			{"Empty", nil, map[string]int{}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.FirstParentPositions(tt.newestFirst); !maps.Equal(got, tt.want) {
					t.Errorf("FirstParentPositions(%q) = %v; want %v", tt.newestFirst, got, tt.want)
				}
			})
		}
	})
}
