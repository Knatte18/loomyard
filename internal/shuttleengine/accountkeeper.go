// accountkeeper.go declares AccountKeeper, the optional engine capability that keeps each worktree's account.

package shuttleengine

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
}

// HeldAccount is the account a worktree's sessions run under on one machine, and the setting it was resolved from.
type HeldAccount struct {
	// Value is the account setting the account was resolved from, in the engine's own terms.
	Value string
	// Account is the account the worktree runs under.
	// It differs from Value only when Value lets the engine pick.
	Account string
}
