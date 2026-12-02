// listedaccount_test.go pins the text of the listing's account cell.

package boardengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestListedAccount_Text pins the account cell for each way an entry's account resolves.
func TestListedAccount_Text(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		account  boardengine.ListedAccount
		wantCell string
		want     string
	}{
		{"OwnValue", boardengine.ListedAccount{Value: "B"}, "B", "account B"},
		{"InheritedValueIsMarked", boardengine.ListedAccount{Value: "B", Inherited: true}, "B", "account B (inherited)"},
		{"AutoRowShowsTheLetterItsLatestSessionTook", boardengine.ListedAccount{Value: "auto", Inherited: true, RowLetter: "B"},
			"auto → B", "account auto → B (inherited)"},
		{"AutoWithNoRowShowsTheSettingAlone", boardengine.ListedAccount{Value: "auto"}, "auto", "account auto"},
		{"LetterShowsTheLetterWhateverItsRow", boardengine.ListedAccount{Value: "C", RowLetter: "A"}, "C", "account C"},
		{"BeamStopNamesTheBeam", boardengine.ListedAccount{UnresolvedBeam: "beam-a", Inherited: true},
			"unresolved (beam beam-a not on this machine)", "account unresolved (beam beam-a not on this machine)"},
		{"FailedRead", boardengine.ListedAccount{Unread: true}, "not read", "account not read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.account.Cell(); got != tt.wantCell {
				t.Errorf("ListedAccount%+v.Cell() = %q; want %q", tt.account, got, tt.wantCell)
			}
			if got := tt.account.Text(); got != tt.want {
				t.Errorf("ListedAccount%+v.Text() = %q; want %q", tt.account, got, tt.want)
			}
		})
	}
}
