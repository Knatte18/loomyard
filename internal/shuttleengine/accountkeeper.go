// accountkeeper.go declares AccountKeeper, the optional engine capability that keeps each worktree's account.

package shuttleengine

import "time"

// AccountKeeper is the optional capability of an engine that spreads its sessions over several accounts.
// A caller reaches it through the engine registry and never names the engine.
type AccountKeeper interface {
	// PickAccount is for a worktree that is being made on this machine, or that this machine takes over.
	// It resolves the told worktree's account setting and writes the account its sessions run under.
	// With keepEntry set, a worktree that already holds an account keeps it.
	// It writes only machine-local state.
	// A non-nil error names why no account resolves, such as an account the hub does not register, and the way forward.
	PickAccount(keepEntry bool) error
	// HeldAccount returns the account the told worktree holds on this machine, without writing.
	// held is false for a worktree that holds none, and for an engine told no worktree.
	HeldAccount() (account HeldAccount, held bool, err error)
	// DropAccount removes the account the told worktree holds, when the worktree is removed from this machine.
	// It writes only machine-local state, and a worktree that holds none is left as it is.
	DropAccount() error
	// SetAccount sets the told worktree's account setting to value, in the engine's own terms.
	// It takes effect at the worktree's next launch the engine builds, and a running strand keeps its account.
	// A non-nil error refuses the change, naming the way forward.
	SetAccount(value string) error
	// CheckAccountNumber refuses an account number the hub does not register on this machine, naming the way forward.
	CheckAccountNumber(number int) error
	// ShowAccounts returns a readable report of the told worktree's account, its setting and each account's usage.
	ShowAccounts() (string, error)
	// RecordStatusLine records the usage the provider's status line payload input reports for the account name names.
	// It returns one short line for the status line to show.
	// A non-nil error refuses a name the engine knows no account by, and nothing is recorded.
	RecordStatusLine(name string, input []byte) (string, error)
	// AccountOverview returns the accounts registered for the hub on this machine and their latest usage, without writing.
	AccountOverview() (AccountOverview, error)
}

// AccountOverview is the accounts an engine keeps for a hub on one machine, as a view outside the engine shows them.
type AccountOverview struct {
	// Accounts holds each registered account, in the engine's order.
	Accounts []AccountUsage
	// Next names the account a new worktree that lets the engine pick would run under now, empty when none would.
	Next string
	// NextReason says why Next is the pick, or why no account would be; empty when no account is registered.
	NextReason string
	// Warnings each name a fault in the accounts' setup and its way forward.
	Warnings []string
}

// AccountUsage is one account and the usage its sessions last reported.
type AccountUsage struct {
	// Name is the account as views name it.
	Name string
	// Windows holds each usage window the engine knows, in its order, whether or not the account reported it.
	Windows []UsageWindow
}

// UsageWindow is one usage window of an account.
type UsageWindow struct {
	// Label names the window briefly.
	Label string
	// Read reports that a reading of the window is stored; without one the other fields are zero.
	Read bool
	// UsedPercentage is the share of the window's allowance used at the reading.
	UsedPercentage float64
	// ResetsAt is when the window resets.
	ResetsAt time.Time
	// ReadAt is when the reading was taken, the zero time when that is not known.
	ReadAt time.Time
}

// HeldAccount is the account a worktree's sessions run under on one machine, and the setting it was resolved from.
type HeldAccount struct {
	// Value is the account setting the account was resolved from, in the engine's own terms.
	Value string
	// Account is the account the worktree runs under.
	// It differs from Value only when Value lets the engine pick.
	Account string
}
