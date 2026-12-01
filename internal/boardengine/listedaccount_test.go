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
		name    string
		account boardengine.ListedAccount
		want    string
	}{
		{"OwnValue", boardengine.ListedAccount{Value: "2"}, "account 2"},
		{"InheritedValueIsMarked", boardengine.ListedAccount{Value: "2", Inherited: true}, "account 2 (inherited)"},
		{"AutoRowShowsTheAccountItRunsOn", boardengine.ListedAccount{Value: "auto", Inherited: true, RowAccount: "1"},
			"account auto (inherited), runs on 1"},
		{"FixedEntryChangedAfterItsRowWasWritten", boardengine.ListedAccount{Value: "2", RowAccount: "1"}, "account 2, runs on 1"},
		{"BeamStopNamesTheBeam", boardengine.ListedAccount{UnresolvedBeam: "beam-a"},
			"account unresolved (beam beam-a not on this machine)"},
		{"FailedRead", boardengine.ListedAccount{Unread: true}, "account not read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.account.Text(); got != tt.want {
				t.Errorf("ListedAccount%+v.Text() = %q; want %q", tt.account, got, tt.want)
			}
		})
	}
}
