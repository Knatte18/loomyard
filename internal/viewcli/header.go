// header.go reads what a hub's header shows of its prime and local beams, with the level of each, and writes their auto.

package viewcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// headerOf returns the reader of the header facts of the hub whose prime is prime.
func headerOf(prime *lymcwd.Location) func() (hubview.HeaderFacts, error) {
	return func() (hubview.HeaderFacts, error) { return readHeader(prime) }
}

// readHeader reads the dobbies and orchs, the level of each worktree that has them and the accounts of the hub of prime.
// A root-driven beam runs no dobby or orch of its own, so it is counted and has no entry.
func readHeader(prime *lymcwd.Location) (hubview.HeaderFacts, error) {
	start := hubgeom.DobbyStart(prime)
	beams, err := start.Beams()
	if err != nil {
		return hubview.HeaderFacts{}, fmt.Errorf("list the local beams: %w", err)
	}
	facts := hubview.HeaderFacts{Beams: len(beams)}
	worktrees := []string{prime.WorktreeName}
	for _, beam := range beams {
		if !beam.RootDriven {
			worktrees = append(worktrees, beam.Slug)
		}
	}
	for _, worktree := range worktrees {
		daemon, err := readDaemon(prime, start, worktree)
		if err != nil {
			return hubview.HeaderFacts{}, fmt.Errorf("read the dobby and orch of %s: %w", worktree, err)
		}
		facts.Daemons = append(facts.Daemons, daemon)
	}

	overview, kept, err := hubgeom.ReadAccountOverview(prime)
	if err != nil {
		return hubview.HeaderFacts{}, fmt.Errorf("read the accounts: %w", err)
	}
	facts.AccountsKept = kept
	for _, account := range overview.Accounts {
		for _, window := range account.Windows {
			if window.Read {
				facts.Accounts = append(facts.Accounts, hubview.AccountWindow{
					Account: account.Name, Window: window.Label, UsedPercent: window.UsedPercentage, ResetsAt: window.ResetsAt,
					BlockedUntil: account.BlockedUntil,
				})
			}
		}
	}

	return facts, nil
}

// levelOf returns the reader of the level of the hub whose prime is prime.
func levelOf(prime *lymcwd.Location) func() stopclass.BeamLevel {
	return func() stopclass.BeamLevel { return readLevel(prime, "").Level }
}

// readLevel reads the level of the beam slug, or of the prime itself when slug is empty.
// An auto or away that does not read leaves the level empty, unless the other alone decides it.
func readLevel(prime *lymcwd.Location, slug string) hubview.WorktreeLevel {
	var level hubview.WorktreeLevel
	auto := hubgeom.AutonomyQuietly(prime, slug)
	if auto.Reading.Read {
		level.Auto, level.AutoInherited, level.AutoFrom = auto.Reading.Level, auto.Inherited(), auto.From
	}
	away, err := readAway(prime, slug)
	if err != nil {
		level.AwayCause = oneLine(err)
	}
	level.Away, level.AwayInherited = away.On, away.Inherited
	// With auto off, away decides nothing.
	if auto.Reading.Read && (err == nil || !stopclass.RunsModule(auto.Reading)) {
		level.Level = stopclass.BeamLevelOf(auto.Reading, away.On)
	}
	return level
}

// readAway reads whether the operator is away from the orch of the beam slug, or from the prime's when slug is empty.
func readAway(prime *lymcwd.Location, slug string) (slackengine.Away, error) {
	record, orch, err := hubgeom.OrchAway(prime.HubPath, slug)
	if err != nil {
		return slackengine.Away{}, err
	}
	return record.Read(orch)
}

// readDaemon reads whether the dobby and the orch of the worktree named worktree run, and the worktree's level.
func readDaemon(prime *lymcwd.Location, start dobbyengine.StartDeps, worktree string) (hubview.Daemon, error) {
	daemon, location := hubview.Daemon{Name: worktree}, prime
	if worktree == prime.WorktreeName {
		daemon.Name = dobbyengine.PrimeLabel
	} else {
		daemon.Slug = worktree
		var err error
		if location, err = lymcwd.NamedWorktree(prime.HubPath, worktree); err != nil {
			return hubview.Daemon{}, err
		}
	}
	daemon.WorktreeLevel = readLevel(prime, daemon.Slug)
	geom, err := start.Geometry(worktree)
	if err != nil {
		return hubview.Daemon{}, err
	}
	if daemon.DobbyLive, err = dobbyengine.Live(geom); err != nil {
		return hubview.Daemon{}, err
	}
	if daemon.OrchLive, err = orchcli.OrchLive(location); err != nil {
		return hubview.Daemon{}, err
	}
	return daemon, nil
}

// autonomySetter returns the setter of the auto of the prime prime and of each beam of its hub.
// It asks for a refresh of the hub's status bar after each set, a failed one included.
func autonomySetter(prime *lymcwd.Location) func(worktree, setting string, env []string, started func(pid int)) error {
	return func(worktree, setting string, env []string, started func(pid int)) error {
		location := prime
		if worktree != "" {
			var err error
			if location, err = lymcwd.NamedWorktree(prime.HubPath, worktree); err != nil {
				return err
			}
		}
		defer reedengine.RequestBarRefresh(prime.HubPath)
		if setting == hubview.AutonomyInherit {
			_, err := hubgeom.InheritAutonomy(location, hubview.ViewWhy, selfexec.LymBinary, env, started)
			return err
		}
		return hubgeom.SetAutonomy(location, dobbyengine.AutonomyLevel(setting), hubview.ViewWhy, selfexec.LymBinary, env, started)
	}
}
