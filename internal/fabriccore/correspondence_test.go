// correspondence_test.go tests the rules of the correspondence index: its rebuild and the walk to a surviving entry.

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

	t.Run("Rebuild", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			scanned []fabriccore.ScannedTrailer
			seqs    map[string]int
			want    []fabriccore.CorrespondenceEntry
		}{
			{
				"AWarpSHARecordedTwiceKeepsTheNewestCommit",
				[]fabriccore.ScannedTrailer{{WeftSHA: "f2", WarpSHA: "w1"}, {WeftSHA: "f1", WarpSHA: "w1"}},
				map[string]int{"w1": 1},
				[]fabriccore.CorrespondenceEntry{{WarpSHA: "w1", WeftSHA: "f2", WarpSeq: 1}},
			},
			{
				"AMissingSequenceIsZeroAndSortsFirst",
				[]fabriccore.ScannedTrailer{{WeftSHA: "f2", WarpSHA: "gone"}, {WeftSHA: "f1", WarpSHA: "w1"}},
				map[string]int{"w1": 5},
				[]fabriccore.CorrespondenceEntry{{WarpSHA: "gone", WeftSHA: "f2", WarpSeq: 0}, {WarpSHA: "w1", WeftSHA: "f1", WarpSeq: 5}},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.RebuiltCorrespondence(tt.scanned, tt.seqs); !reflect.DeepEqual(got, tt.want) {
					t.Errorf("RebuiltCorrespondence(%+v) = %+v; want %+v", tt.scanned, got, tt.want)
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
