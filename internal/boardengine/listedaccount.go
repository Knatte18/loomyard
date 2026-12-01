// listedaccount.go holds the account cell of the `list --text` listing.
// The caller resolves the cell's value, and the cell prints it.

package boardengine

// ListedAccount is the account one listed entry runs under, as the listing's account cell shows it.
type ListedAccount struct {
	// Value is the account the entry resolves: default, auto or an account number.
	Value string
	// Inherited reports that a place above the entry, or the template, sets Value.
	Inherited bool
	// UnresolvedBeam is the slug of the beam whose worktree is not on this machine, which stops the resolution.
	// When set, the cell names it and Value is ignored.
	UnresolvedBeam string
	// Unread reports that the account did not read.
	Unread bool
	// RowAccount is the account the entry's worktree runs under on this machine, empty when the cell has none to show.
	RowAccount string
}

// Text returns the account cell, "account <value>".
// The cell is marked "(inherited)" when a place above sets the value.
// It ends in ", runs on <number>" when RowAccount is set.
// A beam stop reads "account unresolved (beam <slug> not on this machine)", and a failed read "account not read".
func (a ListedAccount) Text() string {
	switch {
	case a.Unread:
		return "account " + unreadText
	case a.UnresolvedBeam != "":
		return "account unresolved (beam " + a.UnresolvedBeam + " not on this machine)"
	}
	text := "account " + a.Value
	if a.Inherited {
		text += " (inherited)"
	}
	if a.RowAccount != "" {
		text += ", runs on " + a.RowAccount
	}
	return text
}
