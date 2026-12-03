// listedaccount_test.go pins the text of the listing's account cell.

package boardengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestListedAccount_Text pins the account cell of a running task, with and without a hub letter for its number.
func TestListedAccount_Text(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		account  boardengine.ListedAccount
		wantCell string
		want     string
	}{
		{"LetterAndNumber", boardengine.ListedAccount{Number: 1, Letter: "A"}, "A [1]", "account A [1]"},
		{"NoHubLetterShowsTheNumberAlone", boardengine.ListedAccount{Number: 3}, "[3]", "account [3]"},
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
