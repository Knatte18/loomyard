// geometry.go declares the absolute paths and names dobby is given.
// It also declares the exit codes that a `lym batten run` pass returns to dobby.

package dobbyengine

const (
	// PassExitOwnedElsewhere is the exit code of a `lym batten run` pass that refused because another machine owns the run.
	PassExitOwnedElsewhere = 77
	// PassExitCovered is the exit code of a `lym batten run` pass that refused because a pause covers the run.
	PassExitCovered = 78
	// PassExitContinueRefused is the exit code of a continue pass that refused because the run is not one dobby may continue.
	PassExitContinueRefused = 79
	// PassExitOriginWait is the exit code of a `lym batten run` pass whose catch-up could not reach origin.
	// The pass acted on no run, and dobby counts it as no failing pass.
	PassExitOriginWait = 80
	// PassExitCatchUpRefused is the exit code of a `lym batten run` pass whose catch-up did not succeed.
	// It covers a refusal and every failure but an unreachable origin and a deferred board push.
	// Dobby counts it as no failing pass of a run, and reads a first pass that exits with it as a refused start.
	PassExitCatchUpRefused = 81
	// PassExitDriverLive is the exit code of a `lym batten run` pass that a live batten driver of the run refused.
	// That driver settles the run, so dobby counts the refusal as no failing pass.
	PassExitDriverLive = 82
	// PassExitBoardPushDeferred is the exit code of a `lym batten run` pass that wrote to the board before its first step,
	// and a held board lock deferred that write's push past every retry.
	// The pass acted on no run, and dobby counts it as no failing pass and no refused start.
	// Dobby answers a first pass that exits with it with a board sync and a new start of the task.
	PassExitBoardPushDeferred = 83
	// PassExitPanicked is the exit code of an in-process `lym batten run` pass that a panic ended.
	// The panic may come on the pass's own goroutine or on one the pass started.
	// The pass may leave file locks held that only the end of the dobby's process image frees.
	// Dobby therefore halts the run and re-execs once no other pass is in flight.
	PassExitPanicked = 84
	// PassExitOverdue is the code dobby itself gives a pass it gave up because the pass did not end within its limit.
	// No pass exits with it.
	// The pass still runs and may hold file locks, so dobby halts the run and re-execs as for a panicked pass.
	PassExitOverdue = 85
)

const (
	// LockFileName is the daemon's lock file in the worktree's `.lym/beam/` directory.
	LockFileName = "dobby.lock"
	// StateFileName is the State record's file in the worktree's `.lym/beam/` directory.
	StateFileName = "state.json"
	// ListingFileName is the Listing record's file in the worktree's `.lym/beam/` directory.
	ListingFileName = "listing.json"
	// TidyDirName is the directory of the board-tidy reports in the worktree's `.lym/beam/` directory.
	TidyDirName = "tidy"
	// DescribeDirName is the directory of the describer agent's drafts in the worktree's `.lym/beam/` directory.
	DescribeDirName = "describe"
	// PiecerDirName is the directory of the piecers' attempts in the worktree's `.lym/beam/` directory.
	PiecerDirName = "piecer"
	// TriageAgentDirName is the directory of the triage agents' attempts in the worktree's `.lym/beam/` directory.
	TriageAgentDirName = "triage-agent"
)

// Geometry holds every path and name dobby needs, all provided by the caller, each path absolute.
type Geometry struct {
	// HubRoot is the hub directory.
	HubRoot string
	// HubName is the name the hub goes by, without the suffix of its directory.
	HubName string
	// BoardDir is the hub's board directory.
	BoardDir string
	// PrimeAnchor is the prime worktree's anchor.
	PrimeAnchor string
	// WorktreeRoot is the root of the beam's worktree.
	WorktreeRoot string
	// WorktreeName is the beam worktree's directory name.
	WorktreeName string
	// Slug is the beam's slug, empty for the prime, the root beam.
	Slug string
	// LockPath is the daemon's lock file under the worktree's `.lym/beam/` directory.
	LockPath string
	// StatePath is the State record under the worktree's `.lym/beam/` directory.
	StatePath string
	// ListingPath is the Listing record under the worktree's `.lym/beam/` directory.
	ListingPath string
	// ReportMarkPath is the batched report's mark under the worktree's `.lym/beam/` directory; empty sends no report.
	ReportMarkPath string
	// LogPath is the daemon's log file under the worktree's `.lym/beam/` directory.
	LogPath string
	// OutPath is the file under the worktree's `.lym/beam/` directory that the detached dobby's stdout and stderr go to.
	OutPath string
	// PrimeLogPath is the prime's dobby log file, which a beam dobby's worktree-gone line is written to.
	PrimeLogPath string
	// TidyDir is the board-tidy reports directory under the worktree's `.lym/beam/`, each named by its UTC timestamp.
	TidyDir string
	// DescribeDir is the describer agent's drafts directory under the worktree's `.lym/beam/`.
	// Each draft is named by its UTC timestamp.
	DescribeDir string
	// PiecerDir is the piecers' attempts directory under the worktree's `.lym/beam/`, one directory per attempt.
	PiecerDir string
	// TriageRecord is the triage agent's record under the worktree's `.lym/beam/`, which bounds the agent's board writes.
	TriageRecord string
	// TriageAgentDir is the triage agents' attempts directory under the worktree's `.lym/beam/`, one directory per attempt.
	TriageAgentDir string
	// HubFrictionRunsDir is the hub friction directory's runs directory, one directory per run slug of its handed-on notes.
	// Every dobby of the machine shares it; empty runs no friction reflection.
	HubFrictionRunsDir string
	// HubFrictionLock is the hub friction directory's lock, which every writer of the directory holds for its file work.
	HubFrictionLock string
	// FrictionReflectRecord is the covered-notes record of the reflection in flight, beside the runs directory.
	FrictionReflectRecord string
	// FrictionReflectRetry is the reflection's retry state, beside the runs directory.
	FrictionReflectRetry string
	// FrictionReflectDir is the friction reflection attempts directory under the worktree's `.lym/beam/`.
	// It holds one directory per attempt, each named by its UTC timestamp.
	FrictionReflectDir string
	// PrimeRunsDir is the prime's batten runs directory.
	PrimeRunsDir string
	// LymExecutable is the absolute path of the lym binary dobby re-executes and spawns passes with.
	LymExecutable string
	// MoveRecords are the paths of the anchor-move records whose standing keeps this dobby from scheduling.
	// The records sit on this worktree's records worktree and on the prime's; an empty list gates nothing.
	MoveRecords []string
	// IntakeRecord is the intake agent's record under the prime's `.lym/beam/` directory.
	IntakeRecord string
	// IntakeReports is the directory of the intake agent's reports under the prime's `.lym/beam/` directory.
	IntakeReports string
}
