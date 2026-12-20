// reworkrules_test.go tables which committed PR-rework round is the live generation's.

package loomshed

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLiveRound covers which committed round is the live generation's.
func TestLiveRound(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	round := func(number, firstCard int, class string) committedRound {
		return committedRound{number: number, record: roundRecord{FirstCard: firstCard, Class: class}}
	}
	for _, tt := range []struct {
		name      string
		rounds    []committedRound
		firstCard int
		wantClass string
		wantFound bool
	}{
		{"the highest matching round wins over a lower one", []committedRound{round(2, 3, "upper"), round(1, 3, "lower")}, 3, "upper", true},
		{"a higher round of another first card is passed over", []committedRound{round(1, 3, "match"), round(2, 5, "other")}, 3, "match", true},
		{"no round matches", []committedRound{round(1, 3, "other")}, 4, "", false},
		{"a zero first card matches a round recorded with one", []committedRound{round(1, 1, "match")}, 0, "match", true},
	} {
		got, found := liveRound(tt.rounds, tt.firstCard)
		if got.Class != tt.wantClass || found != tt.wantFound {
			t.Errorf("%s: liveRound() = class %q, %v; want %q, %v", tt.name, got.Class, found, tt.wantClass, tt.wantFound)
		}
	}
}
