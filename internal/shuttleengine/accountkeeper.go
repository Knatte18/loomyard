// accountkeeper.go declares AccountKeeper, the optional engine capability that keeps each worktree's account.

package shuttleengine

import "time"

// AccountKeeper is the optional capability of an engine that spreads its sessions over several accounts.
type AccountKeeper interface {
	// CheckAccount checks that the told worktree's account setting resolves to an account this machine can run a session on,
	// one that this machine registers and that holds a login.
	// It is for a worktree that is being made on this machine, or that this machine takes over.
	// It writes nothing, since each fresh session picks its account at its own launch.
	CheckAccount() error
	// ReserveAccount admits and reserves one session of kind and model for a run's first launch in the told worktree.
	// It reserves on the account the worktree's setting resolves to:
	// under the value that lets the engine pick, the first account of the pick's order that admits the session;
	// under a fixed value, that account.
	// The admission and the reservation are one atomic step,
	// so reservers in every hub of the machine see each other's.
	// A refusal writes nothing and reports why.
	// An empty kind or model leaves the rate to the account's own measurements until the launch names its own.
	ReserveAccount(kind, model string) (AccountReservation, error)
	// HeldAccount returns the account the told worktree holds on this machine.
	// It writes no row.
	// It may write only the engine's one-time machine-local seed of state it reads, such as an account registry.
	// held is false for a worktree that holds none, and for an engine told no worktree.
	HeldAccount() (account HeldAccount, held bool, err error)
	// AccountEnv returns the variables that put a process on the account the told worktree's sessions run on.
	// Each maps to its value, and an empty value unsets the variable.
	// The account is the one the worktree holds while this machine registers it and it holds a login.
	// Otherwise it is the one the worktree's next launch would take, a pin included.
	// It writes no worktree's account and records no pick.
	// With no usable held account it may first take stale usage readings anew.
	// That sends requests and writes machine-local usage records.
	// settled is false for an engine told no worktree, and on a machine that registers no account.
	AccountEnv() (env map[string]string, settled bool, err error)
	// AccountLetterOf returns the hub letter of the account that a process with the environment env runs on.
	// env holds NAME=value entries, of which the last one of a name counts.
	// The letter is empty when env leads to no account this machine registers, or to one no hub letter maps to.
	AccountLetterOf(env []string) (string, error)
	// DropAccount removes the account the told worktree holds, when the worktree is removed from this machine.
	// It writes only machine-local state, and a worktree that holds none is left as it is.
	DropAccount() error
	// SetAccount pins the told task worktree to value, in the engine's own terms.
	// A value that lets the engine pick clears the pin instead.
	// It takes effect at the worktree's next fresh launch the engine builds, and a running strand keeps its account.
	SetAccount(value string) error
	// CheckAccountValue checks that an account setting value is in a form the engine takes and is one the hub lists.
	// With requireRegistered set it also checks that this machine registers the value's account.
	CheckAccountValue(value string, requireRegistered bool) error
	// ResolveAccount resolves an account setting value to the letter and account number it runs under on this machine.
	// The value must name one account, not let the engine pick.
	// It writes no worktree's account.
	ResolveAccount(value string) (AccountPick, error)
	// RenewLaunchedAccount moves runDir's record of its launched account onto the account the setting names now.
	// A resume of the run then runs on that account, carrying the session's transcript there.
	// Unless always is set, it first checks the launched account against the setting and moves nothing when the check passes:
	// under a letter, the launched number must be the letter's number on this machine;
	// under the value that lets the engine pick, the launched account must be usable.
	// A usable account is one the hub's letters map to that is registered, holds a login and is blocked by no usage limit.
	// A run that recorded no account, or one an older build named otherwise, fails the check.
	// A move that no launch followed is made again without that check.
	// It stays owed until a launch follows it or the setting names the account before it.
	// A fresh resolution that names the account the run launched under moves nothing either.
	// A failure moves nothing.
	RenewLaunchedAccount(runDir string, always bool) (AccountRenewal, error)
	// HubLetters returns the letters the hub names its accounts by, in order.
	// listed reports that the hub sets its own list; without one the letters are those whose accounts this machine registers.
	HubLetters() (letters []string, listed bool, err error)
	// RegisterAccount registers the account number on this machine, for every hub.
	// It creates the account's directory when it is absent, sharing the default login's settings with it.
	RegisterAccount(number int) error
	// UnregisterAccount removes the account number from this machine's registry.
	// It leaves the account's directory and login as they are, and a number not registered is left unregistered.
	UnregisterAccount(number int) error
	// RegisteredAccounts returns the accounts registered on this machine, in ascending number.
	RegisteredAccounts() ([]RegisteredAccount, error)
	// InstalledPlugins returns the plugins installed for every project, in the default login and in each registered account.
	InstalledPlugins() (InstalledPlugins, error)
	// OperatorLaunch returns the launch of the operator's own interactive session on the registered account number.
	// The session runs in the operator's terminal, and args go to the provider's executable as they are.
	OperatorLaunch(number int, requireLogin bool, args []string) (OperatorLaunch, error)
	// ShowAccounts returns a readable report of the told worktree's account, its setting and each account's usage.
	// It covers every account registered on this machine, and names which of them the hub's letters map to.
	ShowAccounts() (string, error)
	// RecordStatusLine records, machine-wide, the usage that a status line call's payload reports for the account it names.
	// A reading older than the engine's own reading of the account is left out.
	// A call naming its launch also stamps the launch in the machine's session ledger and samples the account's use.
	// It returns one short line for the status line to show.
	RecordStatusLine(call StatusLineCall) (string, error)
	// AccountOverview returns the hub's accounts on this machine, their latest usage and each window's forecast.
	// It also returns when each one's login runs out.
	// While the hub lists its own letters they are the registered accounts those letters map to;
	// otherwise they are every registered account.
	// It writes nothing but the registry's one-time seed on a machine that has no registry yet.
	AccountOverview() (AccountOverview, error)
	// ExplainPicks returns a readable report of the latest account picks on this machine, newest first.
	// Each pick shows the accounts it weighed with the scores that decided it.
	ExplainPicks() (string, error)
}

// AccountReservation is the outcome of reserving one session on an account for a run's first launch.
type AccountReservation struct {
	// ID is the reservation's id, which the run's first launch takes as its launch id; empty when not admitted.
	ID string
	// Admitted reports that an account admitted the session and it is reserved.
	Admitted bool
	// Account is the account reserved; with none admitting, the account the order would take first.
	Account AccountPick
	// Reason says why no account admits the session; empty when admitted.
	Reason string
	// Forecast is the account's window forecasts with the session, such as `5h 82%, 7d 60%`.
	Forecast string
}

// AccountRenewal is the outcome of renewing the account a run launched under.
type AccountRenewal struct {
	// Moved reports that the run's record now names another account, which a resume of the run takes.
	Moved bool
	// Reason says why the launched account failed the check; empty when it passed or no check ran.
	Reason string
	// Account is the account the record was moved to; zero when nothing moved.
	Account AccountPick
	// Restore puts the run's record and the worktree's account back as they were before the move; nil when nothing moved.
	// It is for a resume of the run that never replaced the session still running on the old account.
	Restore func() error
}

// RunAccountRenewal is the renewal of the account one run launched under, with what a resume of the run names.
type RunAccountRenewal struct {
	AccountRenewal
	// RunDir is the run's directory, whose record names the account a resume of the run takes.
	RunDir string
	// SessionID is the session a resume of the run continues, which may differ from the one the run's record holds.
	SessionID string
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
	Number int
	// Dir is the account's config directory.
	Dir string
	// LoggedIn reports whether the directory holds a login.
	LoggedIn bool
	// Letters are the hub letters that map to the account on this machine, in order.
	Letters []string
}

// InstalledPlugins are the plugins a machine's sessions can load in any project, each by its `<name>@<marketplace>` id.
type InstalledPlugins struct {
	// Default are the plugins of the default login, which registering an account shares with it.
	Default []string
	// ByAccount maps each registered account's number to the plugins its sessions find.
	ByAccount map[int][]string
}

// AccountPick is the account a worktree runs under, as the hub letter it was reached by and its number here.
type AccountPick struct {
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

// AccountOverview is the accounts an engine keeps for a hub on one machine.
type AccountOverview struct {
	// Accounts holds each of the hub's registered accounts, in the engine's order.
	Accounts []AccountUsage
	// Next names the account a fresh session that lets the engine pick would run under now, empty when none would.
	Next string
	// NextReason says why Next is the pick, or why no account would be; empty when no account is registered.
	NextReason string
	// Warnings each name a fault in the accounts' setup and its way forward.
	Warnings []string
	// Waits holds each fresh launch in a task worktree of the hub that waits on this machine for account room.
	// The longest waiting comes first.
	Waits []LaunchWait
}

// LaunchWait is one fresh launch in a task worktree that waits for account room.
type LaunchWait struct {
	// Worktree is the name of the worktree the launch is for.
	Worktree string
	// Kind is the kind of the launch's session, such as its row name.
	Kind string
	// Account is the account the pick would take first, which refuses the session.
	Account AccountPick
	// Forecast is that account's window forecasts with the session, such as `5h 97%, 7d 60%`.
	Forecast string
	// Reason says why that account admits no session.
	Reason string
	// Since is when the launch began to wait.
	Since time.Time
}

// AccountUsage is one account, its latest stored usage and the forecast of each window.
type AccountUsage struct {
	// Name is the account's display name: its hub letters and its number.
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
	// LoginEndsAt is when the account's login runs out, so the operator must log it in again before then.
	// It is the zero time when that is not known.
	LoginEndsAt time.Time
	// LoginStep is the operator's step that logs the account in again, such as a command in a code span.
	LoginStep string
}

// UsageWindow is one usage window of an account.
type UsageWindow struct {
	// Label names the window briefly.
	Label string
	// Read reports that a reading of the window is stored; without one the reading's fields are zero.
	Read bool
	// Absent reports that the account's stored reading holds other windows but not this one, so its plan has no such window.
	Absent bool
	// Stale reports that the reading is older than the window's length.
	Stale bool
	// UsedPercentage is the share of the window's allowance used at the reading.
	UsedPercentage float64
	ResetsAt       time.Time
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
