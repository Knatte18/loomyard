// accountletters_test.go pins the comparison of the hub's account letter list with the letters the hub names.

package hubgeom

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCheckNamedLetters pins that a list lacking a named letter is refused naming the place.
// A covering list passes.
func TestCheckNamedLetters(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const entryPlace = `the account of the board entry "x"`
	tests := []struct {
		name    string
		letters []string
		named   []namedLetter
		// wantPlace is the place the refusal names, empty for a list that passes.
		wantPlace string
	}{
		{"AListLackingANamedLetterIsRefusedNamingItsPlace", []string{"A"}, []namedLetter{{letter: "B", place: entryPlace}}, entryPlace},
		{"AListHoldingEveryNamedLetterPasses", []string{"A", "B"}, []namedLetter{{letter: "B", place: entryPlace}}, ""},
		{"NoNamedLetterPasses", []string{"A"}, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := checkNamedLetters(tt.letters, tt.named)
			if tt.wantPlace == "" {
				if err != nil {
					t.Errorf("checkNamedLetters(%v, %v) = %v; want nil", tt.letters, tt.named, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantPlace) {
				t.Errorf("checkNamedLetters(%v, %v) = %v; want an error naming %q", tt.letters, tt.named, err, tt.wantPlace)
			}
		})
	}
}
