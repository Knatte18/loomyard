// correspondence_test.go tests the rules of which warp and weft commits belong together.

package fabriccore_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCorrespondenceRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("ScannedTrailers", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			scanned []fabriccore.ScannedTrailer
			seqs    map[string]int
			want    []fabriccore.CorrespondenceEntry
			// line is a warp commit and its first-parent ancestors, and wantNamed the weft commit it leads to, empty for none.
			line      []string
			wantNamed string
		}{
			{
				"AWarpSHARecordedTwiceKeepsTheNewestCommit",
				[]fabriccore.ScannedTrailer{{WeftSHA: "f2", WarpSHA: "w1"}, {WeftSHA: "f1", WarpSHA: "w1"}},
				map[string]int{"w1": 1},
				[]fabriccore.CorrespondenceEntry{{WarpSHA: "w1", WeftSHA: "f2", WarpSeq: 1}},
				[]string{"w1"}, "f2",
			},
			{
				"AMissingSequenceIsZeroAndSortsFirst",
				[]fabriccore.ScannedTrailer{{WeftSHA: "f2", WarpSHA: "gone"}, {WeftSHA: "f1", WarpSHA: "w1"}},
				map[string]int{"w1": 5},
				[]fabriccore.CorrespondenceEntry{{WarpSHA: "gone", WeftSHA: "f2", WarpSeq: 0}, {WarpSHA: "w1", WeftSHA: "f1", WarpSeq: 5}},
				[]string{"w0"}, "",
			},
			{
				"AnUnnamedWarpCommitTakesItsNearestNamedAncestor",
				[]fabriccore.ScannedTrailer{{WeftSHA: "f3", WarpSHA: "side"}, {WeftSHA: "f2", WarpSHA: "w2"}, {WeftSHA: "f1", WarpSHA: "w1"}},
				map[string]int{"w1": 1, "w2": 2, "side": 3},
				[]fabriccore.CorrespondenceEntry{
					{WarpSHA: "w1", WeftSHA: "f1", WarpSeq: 1}, {WarpSHA: "w2", WeftSHA: "f2", WarpSeq: 2}, {WarpSHA: "side", WeftSHA: "f3", WarpSeq: 3},
				},
				[]string{"w4", "w3", "w2", "w1"}, "f2",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.OrderedCorrespondence(tt.scanned, tt.seqs); !reflect.DeepEqual(got, tt.want) {
					t.Errorf("OrderedCorrespondence(%+v) = %+v; want %+v", tt.scanned, got, tt.want)
				}
				if got, found := fabriccore.NamedWeftCommit(tt.line, tt.scanned); got != tt.wantNamed || found != (tt.wantNamed != "") {
					t.Errorf("NamedWeftCommit(%q, %+v) = %q, %v; want %q", tt.line, tt.scanned, got, found, tt.wantNamed)
				}
			})
		}
	})

	t.Run("ReachableAnchor", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("boom")
		entries := []fabriccore.CorrespondenceEntry{
			{WarpSHA: "w1", WeftSHA: "f1", WarpSeq: 1},
			{WarpSHA: "w2", WeftSHA: "f2", WarpSeq: 2},
			{WarpSHA: "w3", WeftSHA: "f3", WarpSeq: 3},
		}
		tests := []struct {
			name      string
			reachable []string
			failOn    string
			want      fabriccore.CorrespondenceEntry
			wantAsked []string
			wantErr   error
		}{
			{"TheNewestReachableAnswers", []string{"w1", "w2"}, "", entries[1], []string{"w3", "w2"}, nil},
			{"NoneIsReachable", nil, "", fabriccore.CorrespondenceEntry{}, []string{"w3", "w2", "w1"}, nil},
			{"AnErrorStopsTheWalk", []string{"w1"}, "w2", fabriccore.CorrespondenceEntry{}, []string{"w3", "w2"}, boom},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				var asked []string
				got, found, err := fabriccore.ReachableAnchor(entries, func(warpSHA string) (bool, error) {
					asked = append(asked, warpSHA)
					if warpSHA == tt.failOn {
						return false, boom
					}
					return slices.Contains(tt.reachable, warpSHA), nil
				})
				wantFound := tt.want != fabriccore.CorrespondenceEntry{}
				if got != tt.want || found != wantFound || !errors.Is(err, tt.wantErr) {
					t.Errorf("ReachableAnchor() = (%+v, %v, %v); want (%+v, %v, %v)", got, found, err, tt.want, wantFound, tt.wantErr)
				}
				if !slices.Equal(asked, tt.wantAsked) {
					t.Errorf("ReachableAnchor() asked about %q; want %q", asked, tt.wantAsked)
				}
			})
		}
	})
}
