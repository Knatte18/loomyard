// hub.go wires a runner and the prime's dobby's action step to the board, the locks and the prime of a real hub.

package actioncli

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/actionconfig"
	"github.com/Knatte18/loomyard/internal/actionengine"
	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fronttask"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/tendercli"
)

// DobbyActions returns what the dobby of prime starts, settles and gathers the reports of the hub's actions with.
// It must be called as the dobby's process starts, since the binary installed then is taken as the one that process runs.
// The post of a failed action is left for the caller to set.
func DobbyActions(prime *lymcwd.Location) dobbyengine.ActionDeps {
	keeper := hubKeeper(prime, func(slug, runID string) error { return launchRunner(prime, slug, runID) })
	return dobbyengine.ActionDeps{
		SettleRunning: func(now time.Time, reexecFailed bool) (dobbyengine.ActionStep, error) {
			step, err := keeper.SettleRunning(now, reexecFailed)
			return dobbyengine.ActionStep(step), err
		},
		StartNext: func(now time.Time) (dobbyengine.ActionStep, error) {
			step, err := keeper.StartNext(now)
			return dobbyengine.ActionStep(step), err
		},
		Reports: func(told func(slug, key string) bool) ([]dobbyengine.ActionReport, error) {
			reports, err := keeper.Reports(told)
			converted := make([]dobbyengine.ActionReport, len(reports))
			for i, report := range reports {
				converted[i] = dobbyengine.ActionReport(report)
			}
			return converted, err
		},
	}
}

// hubKeeper returns the keeper of the actions of prime's hub, which starts each runner through launch.
func hubKeeper(prime *lymcwd.Location, launch func(slug, runID string) error) *actionengine.Keeper {
	binary := selfexec.New()
	return &actionengine.Keeper{
		HubDir:    prime.HubPath,
		RunsDir:   runsDir(prime),
		Read:      func() (actionengine.Reading, error) { return readBoard(prime) },
		OpenBoard: func() (*boardengine.Board, error) { return boardengine.OpenHub(prime.HubPath) },
		Launch:    launch,
		Settings: func(name string) (actionconfig.Script, error) {
			script, _, err := scriptSettings(prime, name)
			return script, err
		},
		RunsInstalled: binary.RunsInstalled,
		CanReexec:     binary.CanReexec,
	}
}

// jobName returns the name of the job that ties the processes of the run runID of the action slug together on Windows.
func jobName(slug, runID string) string {
	return scopeUnitPrefix + slug + "-" + runID
}

// runsDir returns the directory of all the runs of prime's hub.
func runsDir(prime *lymcwd.Location) string {
	return fabriclayout.ActionRunsDir(prime.HubPath)
}

// readBoard reads what the start and the settling of an action rest on.
func readBoard(prime *lymcwd.Location) (actionengine.Reading, error) {
	boardDir := fabriclayout.BoardDir(prime.HubPath)
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		return actionengine.Reading{}, fmt.Errorf("read the board: %w", err)
	}
	owners, err := boardengine.ReadOwners(boardDir)
	if err != nil {
		return actionengine.Reading{}, err
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return actionengine.Reading{}, err
	}
	_, frontOpen := fronttask.OpenFront(tasks, "")
	return actionengine.Reading{
		Tasks: tasks, Dependencies: boardengine.DependenciesAt(boardDir, tasks), FrontOpen: frontOpen,
		// Every adopt hold holds every slug but an adopt's fix task, which is never an action.
		AdoptHolds: len(owners.Holds) > 0,
		Machine:    here.Name,
		IsHere:     func(machine string) bool { return !boardengine.OwnedElsewhere(machine, owners.Registry, here) },
	}, nil
}

// hubRunner returns the runner of the run runID of the action slug over prime.
func hubRunner(prime *lymcwd.Location, slug, runID string) actionengine.Runner {
	pauseRecord := hubgeom.PauseGeometryAs(prime, true).RecordPath
	process := proc.SelfRecord()
	return actionengine.Runner{
		Run: runOf(prime, slug, runID),
		Waits: battenshed.PrimeWaits{
			Name: groupName, Slug: slug,
			Dirty:       func() ([]string, error) { return battencli.PrimeDirty(prime) },
			TipOnOrigin: func(branch string) (bool, error) { return battencli.PrimeTipOnOrigin(prime, branch) },
			PushTip:     func() error { return battencli.PushPrimeTip(prime) },
			PauseRequested: func() (bool, error) {
				coverage, err := pauserecord.ReadCoverage(pauseRecord, "", time.Now())
				return coverage.Covered, err
			},
			PausedReason: func(what string) string { return "the hub was paused while the run waited for " + what },
			Retry:        fmt.Sprintf("release the action %s again", slug),
			Sleep:        sleep,
			Now:          time.Now,
		},
		HoldJob: func() error {
			// The job kills its members when its handle closes, this process included, so only the exit closes it.
			_, err := proc.HoldNamedJob(jobName(slug, runID))
			return err
		},
		LandLock:  battencli.HubLock(battencli.LandLock(prime)),
		PrimeLock: battencli.HubLock(battencli.PrimeRunLock(prime)),
		ParentLocks: &parentlock.Store{
			Dir:     parentlock.Dir(fabriclayout.BoltDir(prime.HubPath)),
			Covered: func(slug string) bool { return pauseCovers(pauseRecord, slug) },
		},
		// The owner names no pair path, so a lookup of the lock a run in that pair holds never takes this record for it.
		ParentOwner: parentlock.Owner{Slug: prime.WorktreeName, RunID: groupName + "-" + slug + "-" + runID, PID: process.PID, StartTime: process.StartTime},
		Branch:      func() (string, error) { return battencli.PrimeBranch(prime) },
		Head:        func() (string, error) { return battencli.PrimeHead(prime) },
		Pull:        func(ctx context.Context) (string, error) { return pullPrime(ctx, prime, slug) },
		Standing:    func() (actionengine.Standing, error) { return readStanding(prime, slug, runID) },
		ScriptOf:    func(name string) (actionengine.Script, bool, error) { return configuredScript(prime, name) },
		PrimeDir:    prime.WorktreePath(),
		Env:         battencli.CommandEnv(os.Environ()),
	}
}

// pullPrime pulls the prime for the entry slug, with its network calls under ctx.
// A pause of the hub fails each of those calls at once instead of holding it,
// and the pull's error then matches actionengine.ErrPullPaused.
func pullPrime(ctx context.Context, prime *lymcwd.Location, slug string) (recordsStop string, err error) {
	var held atomic.Bool
	if gate, gated := tendercli.PassGate(prime, ""); gated {
		gate.Sleep = func(context.Context, time.Duration) error {
			held.Store(true)
			return actionengine.ErrPullPaused
		}
		ctx = pauserecord.WithGate(ctx, gate)
	}
	recordsStop, err = battencli.PullPrime(ctx, prime, slug)
	if err != nil && held.Load() {
		err = fmt.Errorf("%w: %w", actionengine.ErrPullPaused, err)
	}
	return recordsStop, err
}

// pauseCovers reports whether the pause record at path covers slug.
// A record that does not read covers nothing, so a broken file never stops the lock queue.
func pauseCovers(path, slug string) bool {
	coverage, err := pauserecord.ReadCoverage(path, slug, time.Now())
	if err != nil {
		logger.Warn("actioncli: the pause record does not read, so the parent lock's queue takes the run as uncovered", "slug", slug, "error", err)
		return false
	}
	return coverage.Covered
}

// readStanding reads whether the run runID of the action slug may start its script.
func readStanding(prime *lymcwd.Location, slug, runID string) (actionengine.Standing, error) {
	boardDir := fabriclayout.BoardDir(prime.HubPath)
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		return actionengine.Standing{}, err
	}
	owners, err := boardengine.ReadOwners(boardDir)
	if err != nil {
		return actionengine.Standing{}, err
	}
	_, moving, err := fabricengine.ReadMoveRecord(fabricengine.RecordsWorktreePath(prime, prime.WorktreeName))
	if err != nil {
		return actionengine.Standing{}, err
	}
	action, running := boardengine.RunningAction(tasks)
	if !running || action.Slug != slug || action.ActionRun != runID {
		return actionengine.Standing{Blocked: "the board no longer names this run"}, nil
	}
	standing := actionengine.Standing{Script: action.Script}
	if front, open := fronttask.OpenFront(tasks, ""); open {
		standing.Blocked = fmt.Sprintf("the front task %s is open in the prime", front.Slug)
	} else if hold, held := owners.HoldOf(slug); held {
		standing.Blocked = fmt.Sprintf("an adopt by the machine %q holds the hub", hold.Machine)
	} else if moving {
		// The pull leaves the code behind under an anchor change,
		// and the change moves the paths the script runs in.
		standing.Blocked = "an anchor change of the prime stands"
	}
	return standing, nil
}

// configuredScript returns the script name as a runner runs it, and false when the hub's config names none such.
func configuredScript(prime *lymcwd.Location, name string) (actionengine.Script, bool, error) {
	script, configured, err := scriptSettings(prime, name)
	return actionengine.Script{Command: script.Command, Timeout: time.Duration(script.TimeoutMin) * time.Minute}, configured, err
}

// scriptSettings returns the settings of the script name in the hub's config, and false when it names none such.
func scriptSettings(prime *lymcwd.Location, name string) (actionconfig.Script, bool, error) {
	config, err := actionconfig.LoadConfig(fabricengine.ConfigDirs(prime))
	if err != nil {
		return actionconfig.Script{}, false, err
	}
	script, configured := config.Scripts[name]
	return script, configured, nil
}

// sleep waits for d, or until ctx ends.
func sleep(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
