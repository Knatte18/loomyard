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
// For a run, slug is the run's own pair slug.
// For an orch, it is the orch's own worktree name,
// so the lookup starts at that worktree and never at its parent's.
// The prime's own name reads the prime's chain, the same as an empty slug.
// location is any worktree of the hub and only locates it.
// The call spawns no git.
// A failed read reads AutonomyOff, which answers as the off cell of each row, and warns once per episode.
func Autonomy(location *lymcwd.Location, slug string) dobbyengine.AutonomyLevel {
	reading, _ := AutonomyWithRefusal(location, slug)
	return reading.Level
}

// AutonomyWithRefusal returns the reading of the worktree slug:
// the level Autonomy returns, read and warned the same way, whether it read, and the cell overrides.
// An override a row does not allow, and a place that may hold overrides but did not read, warn once per episode.
// A level that did not read reads off with Read false, and holds no override.
// The refusal is non-nil only when the read fails on a value the key does not take.
// It names the file that set the value, the values the key takes and the way forward.
func AutonomyWithRefusal(location *lymcwd.Location, slug string) (reading stopclass.Reading, refusal error) {
	state, refusal := ReadAutonomyState(location, slug)
	return state.Reading, refusal
}

// AutonomyState is the autonomy reading of one worktree, with the place its level comes from.
type AutonomyState struct {
	Reading stopclass.Reading
	// Worktree names the worktree that was read.
	Worktree string
	// From names the place that decides the level: the worktree itself, or the nearest place above it that sets one.
	// It is the prime when no place sets a level, and empty when the level did not read.
	From string
	// IsPrime reports whether the worktree is the hub's prime, which has nothing to inherit from.
	IsPrime bool
}

// Inherited reports whether the level read and comes from a place above the worktree.
func (s AutonomyState) Inherited() bool {
	return s.From != "" && s.From != s.Worktree
}

// ReadAutonomyState returns the reading AutonomyWithRefusal returns for the worktree slug.
// It also tells where the level comes from.
// The refusal is that of AutonomyWithRefusal.
func ReadAutonomyState(location *lymcwd.Location, slug string) (state AutonomyState, refusal error) {
	return readAutonomyState(location, slug, TaskSettingChain, autonomyReadFailed)
}

// AutonomyQuietly returns the state ReadAutonomyState returns.
// A failed read is no warning: it is logged at Debug alone.
func AutonomyQuietly(location *lymcwd.Location, slug string) AutonomyState {
	state, _ := readAutonomyState(location, slug, TaskSettingChain, func(name string, cause error) dobbyengine.AutonomyLevel {
		logger.Debug("hubgeom: read autonomy failed, reading off", "worktree", name, "cause", cause)
		return dobbyengine.AutonomyOff
	})
	return state
}

// AutonomyWithRefusalFromBoard returns what AutonomyWithRefusal returns, with the board's entries from readTasks.
// readTasks is called only for a worktree that is not the prime, and its failure reads as a failed read.
func AutonomyWithRefusalFromBoard(location *lymcwd.Location, slug string, readTasks func() ([]boardengine.Task, error)) (reading stopclass.Reading, refusal error) {
	state, refusal := readAutonomyState(location, slug, func(prime *lymcwd.Location, slug string) (dobbyengine.TaskSettingChain, error) {
		if slug == "" {
			return primeOnlyChain(prime), nil
		}
		tasks, err := readTasks()
		if err != nil {
			return dobbyengine.TaskSettingChain{}, err
		}
		return TaskSettingChainFromBoard(prime, tasks, slug)
	}, autonomyReadFailed)
	return state.Reading, refusal
}

// readAutonomyState reads the state of slug through the chain chainOf builds, as ReadAutonomyState describes.
// A failed read is handed to failed, which logs it and answers the level it reads as.
func readAutonomyState(location *lymcwd.Location, slug string, chainOf func(*lymcwd.Location, string) (dobbyengine.TaskSettingChain, error), failed func(name string, cause error) dobbyengine.AutonomyLevel) (state AutonomyState, refusal error) {
	state.Worktree = slug
	if slug == "" {
		state.Worktree = location.WorktreeName
	}
	unread := func(cause error) AutonomyState {
		state.Reading = stopclass.Reading{Level: failed(state.Worktree, cause)}
		return state
	}
	prime, err := PrimeWithoutGit(location)
	if err != nil {
		return unread(err), nil
	}
	if slug == prime.WorktreeName {
		slug = ""
	}
	if slug == "" {
		state.Worktree = prime.WorktreeName
		state.IsPrime = true
	}
	chain, err := chainOf(prime, slug)
	if err != nil {
		return unread(err), nil
	}
	level, source, err := dobbyengine.LookupWithSource(chain, dobbyengine.AutonomyKey)
	if err != nil {
		if errors.Is(err, configengine.ErrInvalid) {
			refusal = err
		}
		return unread(err), refusal
	}
	autonomyFailures.Recover(state.Worktree, "hubgeom: read autonomy recovered", "worktree", state.Worktree)
	state.From = prime.WorktreeName
	if source != dobbyengine.TemplateSource && chain.Places[source].Name != "" {
		state.From = chain.Places[source].Name
	}
	state.Reading = dobbyengine.LookupAutonomyCells(chain).Reading(dobbyengine.AutonomyLevel(level), true)
	warnOfCellFailures(state.Worktree, state.Reading)
	return state, nil
}

// autonomyReadFailed warns of a failed read of the worktree name's autonomy, once per episode.
// It answers the AutonomyOff that a failed read reads as.
func autonomyReadFailed(name string, cause error) dobbyengine.AutonomyLevel {
	autonomyFailures.Fail(name, "hubgeom: read autonomy failed, reading off", "worktree", name, "cause", cause)
	return dobbyengine.AutonomyOff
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
// It starts no process, not even git.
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
