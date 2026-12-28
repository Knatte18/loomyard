// worktree.go declares Worktree, the geometry a launching engine is told about the worktree its sessions run in.

package shuttleengine

// WorktreeKind names the role a worktree plays in its hub.
type WorktreeKind string

const (
	// WorktreeTask is a task worktree: a pair that is neither the hub's prime nor a beam.
	WorktreeTask WorktreeKind = "task"
	// WorktreePrime is the hub's prime worktree.
	WorktreePrime WorktreeKind = "prime"
	// WorktreeBeam is a beam's worktree.
	WorktreeBeam WorktreeKind = "beam"
)

// Worktree is what a launching engine is told about the worktree its sessions run in.
// It is told geometry: an engine must derive none of it, and must not import the package that resolves a worktree.
// The zero value is "told no worktree": a launch outside any hub worktree.
type Worktree struct {
	// Name is the worktree's name in its hub.
	Name string
	// Kind is whether the worktree is the prime, a beam or a task worktree.
	Kind WorktreeKind
	// AccountDir is the absolute path of the hub's machine-local directory for an engine's account file.
	// It also holds the per-hub usage records an older build wrote.
	AccountDir string
	// Account resolves the worktree's account setting when called, reading the hub's settings at that moment.
	// pin is the account a task worktree is pinned to on this machine, in the engine's own terms, "" for none;
	// a pin decides a task's setting over every place of the hub.
	// It is nil when the worktree is told none.
	Account func(pin string) (WorktreeAccount, error)
	// AccountMoved is called when the worktree's sessions get another account number on this machine, or their first.
	// The change is written by then, and no lock is held.
	// It returns without waiting on what it starts and handles its own failures.
	// It is nil when nothing follows the account.
	AccountMoved func()
}

// WorktreeAccount is a worktree's account setting as the hub resolves it.
type WorktreeAccount struct {
	// Value is `auto`, a hub letter, or an older build's account number 1 to 26 in decimal.
	// Such a number reads as the letter at that position.
	// An older build's `default` reads as `auto`.
	Value string
	// Place names where Value was set: the pin, a setting file's path, a board entry, or the template's name.
	Place string
}
