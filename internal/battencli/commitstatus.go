// commitstatus.go implements batten's CommitStatus hook, which commits prime's own batten status.json
// onto prime's own fabric pair after each transition and writes the board status of the rows before Run-Shed.

package battencli

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/statuscommit"
)

// commitStatusDeps holds the operations behind a run's commits, pushes and board status writes.
type commitStatusDeps struct {
	// MergeActive reports whether the status file's fabric sibling worktree is mid-merge at the git level.
	MergeActive func() (bool, error)
	// Commit commits batten's own status file with msg and reports whether it made a commit.
	Commit func(msg string) (committed bool, err error)
	// StartPush starts the pusher of the prime and reports whether a pusher started.
	// It logs its own failure.
	// A status commit and a commit of the run's records require it.
	StartPush func() bool
	// Push pushes the fabric sibling worktree's unpushed commits and waits for the result.
	// A nil Push pushes nothing.
	Push func() error
	// SetBoardStatus writes status onto the run's board entry, leaving an absent or already done entry untouched.
	// A status at the claim row also leaves a draft task untouched.
	// A nil SetBoardStatus writes nothing.
	SetBoardStatus func(status string) error
}

// push runs Push, and a nil Push pushes nothing.
func (d commitStatusDeps) push() error {
	if d.Push == nil {
		return nil
	}
	return d.Push()
}

// pushRecordsOrOwe pushes the run's records of slug over deps and returns the push's failure.
// A push that is owed is logged and returns nil: the run goes on, and its next push carries the commit.
func pushRecordsOrOwe(deps commitStatusDeps, slug string) error {
	err := deps.push()
	if err != nil && fabricengine.IsPushOwed(err) {
		logger.Warn("battencli: the push of the run records is owed; the next push carries them", "slug", slug, "error", err)
		return nil
	}
	return err
}

// spawnStatusPush starts the detached push of the status records at a location, held under a gate slug.
var spawnStatusPush = fabricengine.SpawnStatusPush

// battenRunCommitPaths returns the anchor-relative paths a commit of the run's records stages.
// It always stages the run's status file.
// It stages the seed, dobby's notice marker, settle records, stop record, child-recipe record and review record.
// Each of those is staged when it is on disk.
// It stages the driver's drive-reports, tackler and arbiter directories whenever each holds a file.
func battenRunCommitPaths(location *lymcwd.Location, runID string) []string {
	// Stage only the run's own paths:
	// the Fabric Git Invariant forbids a fabric-commit caller from staging every change in its repo.
	// The status and the seed belong on the pair, since a run directory is durable, fabric-synced state.
	paths := []string{shedrun.StatusRel(location, runID)}
	// Add an optional path only when it is present, since a pathspec matching no file is a hard git error.
	// Without its seed, a committed status lets a resumed machine read how far the run came but not what it is running,
	// and batten's own auto-seed would then re-seed the run from flag defaults.
	// The seed goes in on every transition rather than once at seeding time:
	// committing an already-clean tracked path is a no-op,
	// so a seed written by an invocation that crashed before any commit lands on the next one.
	if _, err := os.Stat(shedrun.SeedFile(location, runID)); err == nil {
		paths = append(paths, shedrun.SeedRel(location, runID))
	}
	if _, err := os.Stat(shedrun.NoticeEpisodeFile(location, runID)); err == nil {
		paths = append(paths, shedrun.NoticeEpisodeRel(location, runID))
	}
	if _, err := os.Stat(shedrun.SettleRecords(location, runID)); err == nil {
		paths = append(paths, shedrun.SettleRecordsRel(location, runID))
	}
	if _, err := os.Stat(shedrun.StopRecordFile(location, runID)); err == nil {
		paths = append(paths, shedrun.StopRecordRel(location, runID))
	}
	if _, err := os.Stat(shedrun.ChildRecipeFile(location, runID)); err == nil {
		paths = append(paths, shedrun.ChildRecipeRel(location, runID))
	}
	if _, err := os.Stat(shedrun.ReviewRecordFile(location, runID)); err == nil {
		paths = append(paths, shedrun.ReviewRecordRel(location, runID))
	}
	return append(paths, shedrun.DriverRecordsRel(location, runID)...)
}

// commitRunRecords commits the run's records outside a status transition and starts the pusher when it made a commit.
// A merge in progress on the pair commits nothing, and the next commit of the run's records carries them.
func commitRunRecords(deps commitStatusDeps, slug string) error {
	active, err := deps.MergeActive()
	if err != nil {
		return fmt.Errorf("battencli: read the pair's merge state: %w", err)
	}
	if active {
		logger.Info("battencli: a merge is in progress on the pair; the run records stay uncommitted", "slug", slug)
		return nil
	}
	committed, err := deps.Commit("batten: run records for " + slug)
	if err != nil || !committed {
		return err
	}
	deps.StartPush()
	return nil
}

// battenCommitStatusDeps returns the commitStatusDeps that drive the fabric pair for location and runID.
// Commit marks every records commit with the run's transition trailer and the code tip it was made at.
// StartPush marks a milestone of the hub for location, the prime, since a transition ends a row or stops the run,
// and starts the prime's pusher.
// Push runs from the prime, so it covers only the prime's records side,
// and a hand-over it triggers removes the local pair.
// Push goes out under network, so a pause holds it at the gate network carries.
// SetBoardStatus writes the hub board's entry runID names, a batten run's id being its task's slug.
// At the claim row, Worktree-Create, it writes as a claim does, so a draft set against the start stands.
func battenCommitStatusDeps(location *lymcwd.Location, runID string, network context.Context) commitStatusDeps {
	return commitStatusDeps{
		MergeActive: func() (bool, error) {
			return fabricengine.MergeStateActive(location)
		},
		Commit: func(msg string) (bool, error) {
			trailers := []fabriclayout.Trailer{{Key: fabriclayout.TransitionTrailerKey, Value: shedrun.ResolveRunID(location, runID)}}
			_, committed, err := fabricengine.CommitAnchoredPathsWithTrailers(fabricengine.NewMutations(""), location, battenRunCommitPaths(location, runID), msg, trailers, fabricengine.EnvSyncOptions())
			return committed, err
		},
		StartPush: func() bool {
			slug := shedrun.ResolveRunID(location, runID)
			target, err := runpusher.TargetOf(location, slug)
			if err != nil {
				logger.Warn("battencli: the pusher did not start; the next commit, tick or resume starts one", "slug", slug, "error", err)
				return false
			}
			started, err := runpusher.StartMilestone(target)
			if err != nil {
				logger.Warn("battencli: the pusher did not start; the next commit, tick or resume starts one", "slug", slug, "error", err)
				return false
			}
			return started
		},
		Push: func() error {
			_, err := pairteardown.PushRun(location, location, runID, pairteardown.RunPush{LockWait: fabriclayout.StatusPushLockWait, Context: network})
			return err
		},
		SetBoardStatus: func(status string) error {
			board, err := boardengine.OpenHub(location.HubPath)
			if err != nil {
				return err
			}
			if producer, _ := boardengine.RunStatusProducer(&status); producer == battenrecipe.NameWorktreeCreate {
				_, err := board.ClaimRunStart(runID, status)
				return err
			}
			return board.SetRunStatus(runID, status)
		},
	}
}

// restartPusher starts the pusher of the worktree l for the run slug through start.
// A failed start logs one warning per episode and never fails the caller.
// The prime's target names no slug, whatever slug is passed.
func restartPusher(l *lymcwd.Location, slug string, start func(runpusher.Target) (bool, error)) {
	runpusher.RestartPusher(func() (bool, error) {
		target, err := runpusher.TargetOf(l, slug)
		if err != nil {
			return false, err
		}
		return start(target)
	}, l.WorktreePath())
}

// commitStatusMarker is the on-disk record of the last (producer, state) pair committed for a run.
// It lives on disk so that skipping a repeated pair survives a fresh `lym batten step` process between calls.
//
// A marker an older binary wrote may carry a `push_pending` key, which reads and is ignored.
type commitStatusMarker struct {
	Producer string `json:"producer"`
	State    string `json:"state"`
}

// newCommitStatusSeam returns the status-commit hook of a shed run over deps.
// The hook commits a transition and starts the pusher after a commit that landed something.
// It commits nothing while a merge is in progress,
// or when the (producer, state) pair matches the one last committed,
// which is kept at markerPath and locked via markerLockPath.
// A row before Run-Shed has its board status written even when nothing is committed.
// Every row is treated alike, the run's start from Seed-Child to Run-Shed included.
// The hook never pushes and waits for no push.
// Another machine that adopts the run meanwhile reads the run at its last pushed row and runs the later rows again.
func newCommitStatusSeam(deps commitStatusDeps, markerPath, markerLockPath string) func(producer, st string) error {
	// A failed marker write only costs one redundant commit on the next call, so it is not returned.
	writeMarker := func(producer, st string) {
		if err := state.WriteJSON(markerPath, markerLockPath, commitStatusMarker{Producer: producer, State: st}); err != nil {
			logger.Warn("battencli: status commit succeeded but the marker write failed; a future call may recommit", "producer", producer, "state", st, "error", err)
		}
	}
	core := statuscommit.New(statuscommit.Deps{
		MergeActive: deps.MergeActive,
		Commit:      deps.Commit,
		StartPush:   deps.StartPush,
	}, "batten", "battencli", writeMarker)
	preRunRows := battenrecipe.RowsBeforeRunShed()
	return func(producer, st string) error {
		// The board reads "<FSM state> · <row>", where the FSM state is starting, halted or paused,
		// never the shed state.
		// The board follows batten from its claim at Worktree-Create until the inner run writes the entry's status itself.
		// A failed board write only warns, since the board is the hub's overview, never the run's own bookkeeping.
		if deps.SetBoardStatus != nil && slices.Contains(preRunRows, producer) {
			display := runfsm.TransitionState(shedengine.State(st), false, false)
			if err := deps.SetBoardStatus(boardengine.RunStatus(string(display), producer)); err != nil {
				logger.Warn("battencli: board status write failed, next transition retries", "producer", producer, "state", st, "error", err)
			}
		}
		// The marker is a cache: a missing or corrupt one costs one redundant commit, never correctness.
		// The skip's cost is that a watched Run-Shed row leaves the status file changed but uncommitted between bounces.
		// Operations that need a clean pair, such as `lym fabric checkout`,
		// refuse hub-wide while a batten run is watching.
		// That is the right trade against one identical commit per bounce.
		marker, found, err := state.ReadJSON[commitStatusMarker](markerPath, markerLockPath)
		if err != nil {
			logger.Warn("battencli: status commit marker unreadable; treating it as absent", "producer", producer, "state", st, "error", err)
			found = false
		}
		if found && marker.Producer == producer && marker.State == st {
			return nil
		}
		return core(producer, st)
	}
}

// battenCommitStatusSeam builds the status-commit hook for a run, backed by the real fabric pair at location.
// Its marker is the run's last-commit marker.
// The seam never pushes.
func battenCommitStatusSeam(location *lymcwd.Location, runID string) func(producer, st string) error {
	markerPath := shedrun.LastCommitMarker(location, runID)
	return newCommitStatusSeam(battenCommitStatusDeps(location, runID, context.Background()), markerPath, markerPath+".lock")
}
