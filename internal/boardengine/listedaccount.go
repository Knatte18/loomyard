// listedaccount.go holds a running task's account cell, which the README, board.html and the `list --text` listing show.
// The caller reads the cell's account, and the cell prints it.

package boardengine

import "strconv"

// ListedAccount is the account a running task's sessions run on, as its account cell shows it.
type ListedAccount struct {
	// Number is the account number the task's worktree runs on, from the row its launch wrote.
	Number int
	// Letter is the hub letter that maps to Number now, empty when none does.
	Letter string
	// Unread reports that the account did not read.
	Unread bool
}

// Cell returns the account as `<letter> [<number>]`, or as `[<number>]` when no hub letter maps to the number.
// A failed read reads "not read".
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

// Text returns the listing's account cell, "account " and Cell.
func (a ListedAccount) Text() string {
	return "account " + a.Cell()
}
