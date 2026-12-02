// listedaccount.go holds an entry's account cell, which the README, board.html and the `list --text` listing show.
// The caller resolves the cell's value, and the cell prints it.

package boardengine

import "github.com/Knatte18/loomyard/internal/beamsetting"

// ListedAccount is the account one listed entry runs under, as its account cell shows it.
type ListedAccount struct {
	// Value is the account setting the entry resolves: auto or a letter.
	Value string
	// Inherited reports that a place above the entry, or the template, sets Value.
	Inherited bool
	// UnresolvedBeam is the slug of the beam whose worktree is not on this machine, which stops the resolution.
	// When set, the cell names it and Value is ignored.
	UnresolvedBeam string
	// Unread reports that the account did not read.
	Unread bool
	// RowLetter is the letter of the account the latest session of the entry's worktree took on this machine.
	// It is empty when the worktree holds no row here.
	RowLetter string
}

// accountArrow joins an auto setting to the letter its latest session took.
const accountArrow = " → "

// Cell returns the account the entry uses: Value, or for an auto Value with a row, `auto → <letter>`.
// A beam stop reads "unresolved (beam <slug> not on this machine)", and a failed read "not read".
func (a ListedAccount) Cell() string {
	switch {
	case a.Unread:
		return unreadText
	case a.UnresolvedBeam != "":
		return "unresolved (beam " + a.UnresolvedBeam + " not on this machine)"
	case a.Value == beamsetting.AccountAuto && a.RowLetter != "":
		return a.Value + accountArrow + a.RowLetter
	}
	return a.Value
}

// resolved reports whether the cell names an account rather than why none was read.
func (a ListedAccount) resolved() bool {
	return !a.Unread && a.UnresolvedBeam == ""
}

// Text returns the listing's account cell, "account " and Cell.
// The cell is marked "(inherited)" when a place above sets the value.
func (a ListedAccount) Text() string {
	text := "account " + a.Cell()
	if a.resolved() && a.Inherited {
		text += " (inherited)"
	}
	return text
}
