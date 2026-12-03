// accountrename_test.go covers the rename of an older build's value in a board entry's account field.

package dobbyengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRenameEntryAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		account  string
		letters  AccountLetterList
		hold     bool
		want     string
		wantLine string
		wantHeld bool
	}{
		{"default becomes auto", "default", AccountLetterList{"A"}, false, "auto", "beam.account: default is retired; it now reads auto, which keeps what it meant", false},
		{"a legacy number becomes its letter with no list", "2", nil, false, "B", "beam.account: 2 is retired; it now reads B, which keeps what it meant", false},
		{"a legacy number becomes its letter the list holds", "2", AccountLetterList{"B"}, false, "B", "beam.account: 2 is retired; it now reads B, which keeps what it meant", false},
		{"a legacy number whose letter the list lacks is held", "2", AccountLetterList{"A"}, false, "2", "", true},
		{"a caller holding numbers keeps one its list holds", "2", AccountLetterList{"B"}, true, "2", "", true},
		{"a number above 26 stays", "27", nil, false, "27", "", false},
		{"a letter stays", "C", nil, false, "C", "", false},
		{"auto stays", "auto", nil, false, "auto", "", false},
		{"an unset field stays", "", nil, false, "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, line, held := RenameEntryAccount(tt.account, tt.letters, tt.hold)
			if got != tt.want || line != tt.wantLine || held != tt.wantHeld {
				t.Errorf("RenameEntryAccount(%q, %q, %v) = %q, %q, %v; want %q, %q, %v", tt.account, tt.letters, tt.hold, got, line, held, tt.want, tt.wantLine, tt.wantHeld)
			}
		})
	}
}
