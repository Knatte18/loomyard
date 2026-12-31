// land.go wires the Land row's seams.
// They are the prime pull, the landing config, the push of the landed tip, the deploy command and the board prune.
// They also hand the run's friction notes on to the hub friction directory.
// Every seam resolves what it touches when it runs, never at wiring time.

package battencli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/selfreportconfig"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/verifyrun"
)

// pauseRequested returns the seam that reads the pause_requested flag of batten's own status file.
// `lym batten pause` writes that file.
// An absent status file reads as not paused.
func pauseRequested(location *lymcwd.Location, slug string) func() (bool, error) {
	return func() (bool, error) {
		status, found, err := state.ReadJSON[shedengine.Status](StatusFile(location, slug), StatusLock(location, slug))
		if err != nil || !found {
			return false, err
		}
		return status.PauseRequested, nil
	}
}

// landDeps returns the Land row's seams over the prime location and the task worktree locator.
// The prime pull goes out under the context network returns at the call.
func landDeps(location *lymcwd.Location, slug string, locateTask func() (*lymcwd.Location, error), network func() context.Context) battenshed.LandDeps {
	return battenshed.LandDeps{
		ChildLanded: func() (bool, error) {
			taskLocation, err := locateTask()
			if err != nil {
				return false, err
			}
			return childFinalized(taskLocation)
		},
		ParentBranch: func() (string, error) {
			taskLocation, err := locateTask()
			if err != nil {
				return "", err
			}
			origin, found, err := fabricengine.ReadOrigin(taskLocation)
			if err != nil {
				return "", err
			}
			if !found {
				return "", fmt.Errorf("the task worktree has no origin record to read its parent branch from")
			}
			return origin.ParentBranch, nil
		},
		PrimeBranch: func() (string, error) { return PrimeBranch(location) },
		PrimeDirty:  func() ([]string, error) { return PrimeDirty(location) },
		Pull: func(context.Context) (string, error) {
			recordsStop, err := PullPrime(network(), location, slug)
			var merging *fabricengine.ErrMergeInProgress
			if errors.As(err, &merging) {
				err = fmt.Errorf("%w: %w", battenshed.ErrPrimeMerging, err)
			}
			return recordsStop, err
		},
		Landing: func() (battenshed.LandingSettings, error) {
			cfg, err := landingshed.LoadConfig(fabricengine.ConfigDirs(location), "landing")
			if err != nil {
				return battenshed.LandingSettings{}, err
			}
			return battenshed.LandingSettings{Deploy: cfg.Deploy, DeployBranches: cfg.DeployBranches}, nil
		},
		RunDeploy: func(ctx context.Context, command, logPath string, timeout time.Duration) (battenshed.DeployResult, error) {
			return RunDeploy(ctx, location.WorktreePath(), command, logPath, timeout)
		},
		LandedOnOrigin: func(parent string) (bool, error) { return PrimeTipOnOrigin(location, parent) },
		PushLanded:     func() error { return PushPrimeTip(location) },
		PruneBoard: func() error {
			board, err := boardengine.OpenHub(location.HubPath)
			if err != nil {
				return err
			}
			pruned, err := board.Prune(true)
			logger.Info("battencli: land board prune", "slug", slug, "removed", pruned.Removed, "raddle_stores", pruned.RaddleStores, "dossier_reports", pruned.DossierReports)
			return err
		},
		LandLock:        HubLock(LandLock(location)),
		FrictionHandOff: frictionHandOff(location, slug, locateTask),
		PauseRequested:  pauseRequested(location, slug),
		Notices:         landNotices(location, slug),
	}
}

// landNotices returns the Land row's notice seams.
// Its one notice asks for work after the landing, so it outlives the teardown that follows the row.
func landNotices(location *lymcwd.Location, slug string) battenshed.RowNoticeDeps {
	notices := rowNotices(location, slug)
	notices.Notify = func(_ context.Context, line string) (bool, error) {
		return notifyLandedRunParent(location, slug, line)
	}
	return notices
}

// frictionHandOff returns the Land row's seams that hand the run's friction notes on to the hub friction directory.
// The notes are those of the task worktree's live friction directory, copied into the hub's subdirectory for slug.
// The hand-off is on when the task worktree's loom.friction.model is set and selfreport.agent_issues is not off.
// With that key off nothing reads the notes there, and they would pile up.
func frictionHandOff(location *lymcwd.Location, slug string, locateTask func() (*lymcwd.Location, error)) battenshed.FrictionHandOff {
	hubFrictionDir := filepath.Join(fabriclayout.HubScratchDir(location.HubPath), lymdirs.HubFrictionDirName)
	lockPath := filepath.Join(hubFrictionDir, lymdirs.HubFrictionLockName)
	return battenshed.FrictionHandOff{
		Enabled: func() (bool, error) {
			taskLocation, err := locateTask()
			if err != nil {
				return false, err
			}
			dirs := fabricengine.ConfigDirs(taskLocation)
			cfg, err := loomengine.LoadConfig(dirs, "loom")
			if err != nil {
				return false, err
			}
			selfreportCfg, err := selfreportconfig.LoadConfig(dirs)
			if err != nil {
				return false, err
			}
			return cfg.Friction.Model != "" && selfreportCfg.AgentIssues != selfreportconfig.ModeOff, nil
		},
		Copy: func(skip []string, handed func(name string)) error {
			taskLocation, err := locateTask()
			if err != nil {
				return err
			}
			runDir := filepath.Join(hubFrictionDir, lymdirs.HubFrictionRunsDirName, slug)
			return friction.CopyNotes(loomengine.LoomFrictionDir(taskLocation), runDir, skip, handed)
		},
		Lock: HubLock(lockPath),
	}
}

// childFinalized reports whether the run in taskLocation finished a Finalize:
// its status history holds a Finalize with outcome Done.
// A run with no status file, or none that finalized, such as a motif run, landed no code.
func childFinalized(taskLocation *lymcwd.Location) (bool, error) {
	status, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(taskLocation, shedrun.SelfRunID), shedrun.StatusLock(taskLocation, shedrun.SelfRunID))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil || !found {
		return false, err
	}
	return slices.ContainsFunc(status.History, func(entry shedengine.HistoryEntry) bool {
		return entry.Producer == loomshed.NameFinalize && entry.Outcome == shedengine.Done
	}), nil
}

// RunDeploy runs command through the platform shell in primeDir with its output in the file logPath.
// It ends the command once timeout elapses.
// A command that outlives the timeout reports TimedOut.
func RunDeploy(ctx context.Context, primeDir, command, logPath string, timeout time.Duration) (battenshed.DeployResult, error) {
	logFile, err := os.Create(logPath)
	if err != nil {
		return battenshed.DeployResult{}, err
	}
	defer logFile.Close()

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	logger.Info("battencli: deploy starting", "dir", primeDir, "command", command, "log", logPath, "timeout", timeout)
	exitCode, err := verifyrun.Run(runCtx, command, primeDir, CommandEnv(os.Environ()), logFile)
	logger.Info("battencli: deploy ended", "dir", primeDir, "exitCode", exitCode, "error", err)
	if err != nil {
		if ctx.Err() == nil && errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return battenshed.DeployResult{TimedOut: true}, nil
		}
		return battenshed.DeployResult{}, err
	}
	return battenshed.DeployResult{ExitCode: exitCode}, nil
}

// runRowCommand runs command through the platform shell in dir with its output in the file logPath.
// It ends the command once timeout elapses.
// A command that outlives the timeout reports TimedOut.
func runRowCommand(ctx context.Context, dir, command, logPath string, timeout time.Duration) (shedadapters.CommandResult, error) {
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return shedadapters.CommandResult{}, err
	}
	logFile, err := os.Create(logPath)
	if err != nil {
		return shedadapters.CommandResult{}, err
	}
	defer logFile.Close()

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	logger.Info("battencli: row command starting", "dir", dir, "command", command, "log", logPath, "timeout", timeout)
	exitCode, err := verifyrun.Run(runCtx, command, dir, CommandEnv(os.Environ()), logFile)
	logger.Info("battencli: row command ended", "dir", dir, "exitCode", exitCode, "error", err)
	if err != nil {
		if ctx.Err() == nil && errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return shedadapters.CommandResult{TimedOut: true}, nil
		}
		return shedadapters.CommandResult{}, err
	}
	return shedadapters.CommandResult{ExitCode: exitCode}, nil
}
