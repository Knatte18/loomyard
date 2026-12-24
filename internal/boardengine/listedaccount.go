// listedaccount.go holds a running task's account cell.

package boardengine

import "strconv"

// ListedAccount is the account a running task's sessions run on, as its account cell shows it.
type ListedAccount struct {
	// Number is the account number the task's worktree runs on.
	Number int
	// Letter is the hub letter that maps to Number now, empty when none does.
	Letter string
	Unread bool
}

// Cell returns the account as `<letter> [<number>]`, or as `[<number>]` when no hub letter maps to the number.
// An unread account reads "not read".
func (a ListedAccount) Cell() string {
	if a.Unread {
		return unreadText
	}
	number := "[" + strconv.Itoa(a.Number) + "]"
	if a.Letter == "" {
		return number
	}
	return a.Letter + " " + number
}

// Text returns the account cell with "account " in front of it.
func (a ListedAccount) Text() string {
	return "account " + a.Cell()
}
