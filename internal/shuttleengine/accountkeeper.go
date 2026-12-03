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
	// A non-nil error names why no account resolves, such as an account this machine does not register, and the way forward.
	PickAccount(keepEntry bool) error
	// HeldAccount returns the account the told worktree holds on this machine.
	// It writes no row.
	// It may write only the engine's one-time machine-local seed of state it reads, such as an account registry.
	// held is false for a worktree that holds none, and for an engine told no worktree.
	HeldAccount() (account HeldAccount, held bool, err error)
	// DropAccount removes the account the told worktree holds, when the worktree is removed from this machine.
	// It writes only machine-local state, and a worktree that holds none is left as it is.
	DropAccount() error
	// SetAccount pins the told task worktree to value, in the engine's own terms.
	// A value that lets the engine pick clears the pin instead.
	// It takes effect at the worktree's next launch the engine builds, and a running strand keeps its account.
	// A non-nil error refuses the change, naming the way forward.
	SetAccount(value string) error
	// CheckAccountValue refuses an account setting value in no form the engine takes, or one the hub does not list.
	// With requireRegistered set it also refuses a value whose account this machine does not register.
	// A refusal names the way forward.
	CheckAccountValue(value string, requireRegistered bool) error
	// ResolveAccount resolves an account setting value to the letter and account number it runs under on this machine.
	// A value that lets the engine pick resolves to the account a new worktree would take now.
	// It writes no worktree's account, and a non-nil error names why the value resolves to none and the way forward.
	ResolveAccount(value string) (AccountPick, error)
	// HubLetters returns the letters the hub names its accounts by, in order.
	// listed reports that the hub sets its own list; without one the letters are those whose accounts this machine registers.
	HubLetters() (letters []string, listed bool, err error)
	// RegisterAccount registers the account number on this machine, for every hub.
	// It creates the account's directory when it is absent, sharing the default login's settings with it.
	// A non-nil error refuses the number, naming the way forward, and registers nothing.
	RegisterAccount(number int) error
	// UnregisterAccount removes the account number from this machine's registry.
	// It leaves the account's directory and login as they are, and a number not registered is left unregistered.
	UnregisterAccount(number int) error
	// RegisteredAccounts returns the accounts registered on this machine, in ascending number.
	RegisteredAccounts() ([]RegisteredAccount, error)
	// OperatorLaunch returns the launch of the operator's own interactive session on the registered account number.
	// The session runs in the operator's terminal, and args go to the provider's executable as they are.
	// With requireLogin set it refuses an account that holds no login.
	// A non-nil error refuses the launch, naming the way forward.
	OperatorLaunch(number int, requireLogin bool, args []string) (OperatorLaunch, error)
	// ShowAccounts returns a readable report of the told worktree's account, its setting and each account's usage.
	ShowAccounts() (string, error)
	// RecordStatusLine records, machine-wide, the usage that a status line call's payload reports for the account it names.
	// A call naming its launch also stamps the launch in the machine's session ledger and samples the account's use.
	// It returns one short line for the status line to show.
	// A non-nil error refuses an account the engine knows by no name, and nothing is recorded.
	RecordStatusLine(call StatusLineCall) (string, error)
	// AccountOverview returns the accounts registered on this machine, their latest usage and each window's forecast.
	// It writes nothing but the registry's one-time seed on a machine that has no registry yet.
	AccountOverview() (AccountOverview, error)
	// AdmitAccount reports whether the account number admits one more session of kind and model now, by its forecast.
	// It writes nothing, and a non-nil error names why the account cannot be judged and the way forward.
	AdmitAccount(number int, kind, model string) (AccountAdmission, error)
	// AccountOrder returns the accounts the hub's letters map to, in the order an auto pick takes them now.
	// The pick is for a session of kind and model.
	// It writes nothing.
	AccountOrder(kind, model string) ([]AccountCandidate, error)
	// ExplainPicks returns a readable report of the latest account picks on this machine, newest first.
	// Each pick shows the accounts it weighed with the scores that decided it.
	ExplainPicks() (string, error)
}

// AccountAdmission is whether an account admits one more session.
type AccountAdmission struct {
	// Number is the account's number.
	Number int
	// Admitted reports that the account admits the session.
	Admitted bool
	// Reason says why the account admits no session; empty when it admits one.
	Reason string
}

// AccountCandidate is one account in the order an auto pick takes them.
type AccountCandidate struct {
	// Number is the account's number.
	Number int
	// Letter is the first hub letter that maps to the account.
	Letter string
	// LoggedIn reports whether the account holds a login; a pick passes over one that holds none.
	LoggedIn bool
	// Admitted reports that the account admits the session.
	Admitted bool
	// Reason says why the account admits no session; empty when it admits one.
	Reason string
	// Total is the account's weighted score; of the accounts that admit, the higher total comes first.
	Total float64
	// BlockedUntil is when a usage limit's block of the account ends, the zero time while none blocks it.
	BlockedUntil time.Time
}

// StatusLineCall is one run of a session's status line.
// It carries the account and launch its command names, and the provider's payload.
type StatusLineCall struct {
	// Account names the account the session runs under, in the engine's own terms.
	Account string
	// Launch is the id of the launch the session belongs to.
	// It is empty for a session an older build launched, whose call records its reading alone.
	Launch string
	// Kind is the kind of session: a run's row name, `orch`, `operator` for the operator's own session, or the role name.
	Kind string
	// Model is the model key the launch resolved.
	Model string
	// Activity is the path of the launch's activity stamp; empty for a launch whose hooks touch none.
	Activity string
	// Hub is the path of the hub the session runs in; empty outside any hub.
	Hub string
	// Input is the provider's status line payload.
	Input []byte
}

// RegisteredAccount is one account registered on a machine.
type RegisteredAccount struct {
	// Number is the account's number.
	Number int
	// Dir is the account's config directory.
	Dir string
	// LoggedIn reports whether the directory holds a login.
	LoggedIn bool
	// Letters are the hub letters that map to the account on this machine, in order.
	Letters []string
}

// AccountPick is the account a worktree runs under, as the hub letter it was reached by and its number here.
type AccountPick struct {
	// Letter is the hub letter.
	Letter string
	// Number is the account number the letter maps to on this machine.
	Number int
}

// OperatorLaunch is the operator's own interactive session on one account, run in the foreground of a terminal.
type OperatorLaunch struct {
	// Binary is the provider's executable, a path or a name looked up on PATH.
	Binary string
	// Args are the arguments that follow the executable.
	Args []string
	// Env maps each environment variable the session needs to its value; an empty value unsets the variable.
	Env map[string]string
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

// AccountUsage is one account, the usage its sessions last reported and the forecast of each window.
type AccountUsage struct {
	// Name is the account as views name it: its hub letters and its number.
	Name string
	// Number is the account's number on this machine.
	Number int
	// Letters are the hub letters that map to the account on this machine, in order.
	Letters []string
	// BlockedUntil is when a usage limit's block of the account ends, the zero time while none blocks it.
	BlockedUntil time.Time
	// Windows holds each usage window the engine knows, in its order, whether or not the account reported it.
	Windows []UsageWindow
	// Active maps each kind of session active on the account to how many are; nil when none is.
	Active map[string]int
}

// UsageWindow is one usage window of an account.
type UsageWindow struct {
	// Label names the window briefly.
	Label string
	// Read reports that a reading of the window is stored; without one the reading's fields are zero.
	Read bool
	// Absent reports that the account reported other windows but never this one, so its plan has no such window.
	Absent bool
	// Stale reports that the reading is older than the window's length.
	Stale bool
	// UsedPercentage is the share of the window's allowance used at the reading.
	UsedPercentage float64
	// ResetsAt is when the window resets.
	ResetsAt time.Time
	// ReadAt is when the reading was taken, the zero time when that is not known.
	ReadAt time.Time
	// Forecast is the percentage the window reaches at its horizon at the account's current burn; 0 for an absent window.
	Forecast float64
}

// HeldAccount is the account a worktree's sessions run under on one machine, and the setting it was resolved from.
type HeldAccount struct {
	// Value is the account setting the account was resolved from, in the engine's own terms.
	Value string
	// Pick is the letter and account number the worktree runs under.
	// Its letter differs from Value only when Value lets the engine pick.
	Pick AccountPick
	// Pinned reports that the worktree is pinned to Value, which then decides its setting over every place of the hub.
	// An account that is not pinned only records the latest pick, for display.
	Pinned bool
	// Letters are the hub letters that map to Pick's account number now, in alphabetical order.
	// They follow the hub's letters and the machine's map as they stand, so they may lack Pick's letter;
	// they are empty when no hub letter maps to the number.
	Letters []string
}
