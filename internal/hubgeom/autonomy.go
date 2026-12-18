// autonomy.go is the one reader of `beam.autonomy` for a run or an orch.
// It also places the hub's prime from the git files, with no git process.

package hubgeom

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// autonomyFailures keeps one episode per worktree whose autonomy read failed, so a failure that repeats warns once.
var autonomyFailures logger.EpisodeSet

// cellFailures keeps one episode per worktree whose cell overrides hold a refused entry or an unread place.
var cellFailures logger.EpisodeSet

// Autonomy returns the beam.autonomy level of the worktree slug, read at the moment of the call.
// A run's reader passes the run's own pair slug.
// An orch's reader passes its own worktree's name, so the lookup starts at its own worktree and never at its parent's.
// The prime's own name reads the prime's chain, the same as an empty slug.
// location is any worktree of the hub and only locates it.
// The prime is resolved from the hub's git files, so the reader spawns no git.
// Any failure reads AutonomyHalts and warns once per episode.
// A failure is a prime that does not resolve, a chain that does not read, or a stack that does not load.
// A value the key does not take is one of these failures.
// Halts is what an unread level answers: the halts cell of each row.
func Autonomy(location *lymcwd.Location, slug string) dobbyengine.AutonomyLevel {
	reading, _ := AutonomyWithRefusal(location, slug)
	return reading.Level
}

// AutonomyWithRefusal returns the reading of the worktree slug.
// It holds the level Autonomy returns, read and warned the same way, and whether it read.
// It also holds the cell overrides, read over the same chain.
// An override a row does not allow, and a place that may hold overrides but did not read, warn once per episode.
// A level that did not read reads halts with Read false, and holds no override.
// When the read fails on a value the key does not take, it also returns that refusal.
// The refusal names the file that set the value, the values the key takes and the way forward.
// Every other failure comes back with a nil refusal.
func AutonomyWithRefusal(location *lymcwd.Location, slug string) (reading stopclass.Reading, refusal error) {
	return autonomyWithRefusal(location, slug, TaskSettingChain, autonomyReadFailed)
}

// AutonomyQuietly returns the level Autonomy returns, and whether the read succeeded.
// A failed read is logged at Debug alone.
// It serves a caller for which a failed read is no warning:
// one that only displays the level, or one that does nothing on a level it could not read.
func AutonomyQuietly(location *lymcwd.Location, slug string) (level dobbyengine.AutonomyLevel, read bool) {
	reading, _ := autonomyWithRefusal(location, slug, TaskSettingChain, func(name string, cause error) dobbyengine.AutonomyLevel {
		logger.Debug("hubgeom: read autonomy failed, reading halts", "worktree", name, "cause", cause)
		return dobbyengine.AutonomyHalts
	})
	return reading.Level, reading.Read
}

// AutonomyWithRefusalFromBoard returns what AutonomyWithRefusal returns, with the board's entries from readTasks.
// It serves a caller that keeps one reading of the board across many reads.
// readTasks is called only for a worktree that is not the prime, and its failure reads as a failed read.
func AutonomyWithRefusalFromBoard(location *lymcwd.Location, slug string, readTasks func() ([]boardengine.Task, error)) (reading stopclass.Reading, refusal error) {
	return autonomyWithRefusal(location, slug, func(prime *lymcwd.Location, slug string) (dobbyengine.TaskSettingChain, error) {
		if slug == "" {
			return primeOnlyChain(prime), nil
		}
		tasks, err := readTasks()
		if err != nil {
			return dobbyengine.TaskSettingChain{}, err
		}
		return TaskSettingChainFromBoard(prime, tasks, slug)
	}, autonomyReadFailed)
}

// autonomyWithRefusal reads the reading of slug through the chain chainOf builds, as AutonomyWithRefusal describes.
// A failed read is handed to failed, which logs it and answers the level it reads as.
func autonomyWithRefusal(location *lymcwd.Location, slug string, chainOf func(*lymcwd.Location, string) (dobbyengine.TaskSettingChain, error), failed func(name string, cause error) dobbyengine.AutonomyLevel) (reading stopclass.Reading, refusal error) {
	name := slug
	if name == "" {
		name = location.WorktreeName
	}
	prime, err := PrimeWithoutGit(location)
	if err != nil {
		return stopclass.Reading{Level: failed(name, err)}, nil
	}
	if slug == prime.WorktreeName {
		slug = ""
	}
	if slug == "" {
		name = prime.WorktreeName
	}
	chain, err := chainOf(prime, slug)
	if err != nil {
		return stopclass.Reading{Level: failed(name, err)}, nil
	}
	level, err := dobbyengine.LookupAutonomy(chain)
	if err != nil {
		if errors.Is(err, configengine.ErrInvalid) {
			refusal = err
		}
		return stopclass.Reading{Level: failed(name, err)}, refusal
	}
	autonomyFailures.Recover(name, "hubgeom: read autonomy recovered", "worktree", name)
	reading = dobbyengine.LookupAutonomyCells(chain).Reading(level, true)
	warnOfCellFailures(name, reading)
	return reading, nil
}

// autonomyReadFailed warns of a failed read of the worktree name's autonomy, once per episode.
// It answers the AutonomyHalts that a failed read reads as.
func autonomyReadFailed(name string, cause error) dobbyengine.AutonomyLevel {
	autonomyFailures.Fail(name, "hubgeom: read autonomy failed, reading halts", "worktree", name, "cause", cause)
	return dobbyengine.AutonomyHalts
}

// warnOfCellFailures warns of each override reading refused and each place unread.
// It warns once per episode of the worktree name.
// Each is named with its way forward.
// A reading with neither ends the episode.
func warnOfCellFailures(name string, reading stopclass.Reading) {
	var problems []string
	for _, refused := range reading.Refused {
		problems = append(problems, fmt.Sprintf("the override %s of %s is read as unset: %s", refused.Name, refused.Source, refused.WayForward))
	}
	for _, unread := range reading.Unread {
		problems = append(problems, fmt.Sprintf("%s did not read, so its overrides narrow every cell: %s", unread.Place, unread.WayForward))
	}
	if len(problems) == 0 {
		cellFailures.Recover(name, "hubgeom: read autonomy cells recovered", "worktree", name)
		return
	}
	cellFailures.Fail(name, "hubgeom: autonomy cells did not read cleanly", "worktree", name, "problems", strings.Join(problems, "; "))
}

// PrimeWithoutGit returns the Location of the hub's main worktree, the prime, from the hub's git files.
// It spawns no git, so a caller that must start no process can place the prime.
// location is any worktree of the hub.
func PrimeWithoutGit(location *lymcwd.Location) (*lymcwd.Location, error) {
	worktrees, err := dotgit.ListWorktrees(location.WorktreePath())
	if err != nil {
		return nil, fmt.Errorf("hubgeom: list the worktrees of the hub: %w", err)
	}
	prime, err := lymcwd.ResolveWorktree(worktrees[0].Path)
	if err != nil {
		return nil, fmt.Errorf("hubgeom: resolve the prime worktree: %w", err)
	}
	return prime, nil
}
