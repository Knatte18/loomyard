// header.go reads what a hub's header shows of its prime, and writes the prime's autonomy level.

package viewcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// headerOf returns the reader of the header facts of the hub whose prime is prime.
func headerOf(prime *lymcwd.Location) func() (hubview.HeaderFacts, error) {
	return func() (hubview.HeaderFacts, error) { return readHeader(prime) }
}

// readHeader reads the dobbies and orchs, the accounts and the two switches' settings of the hub whose prime is prime.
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

	facts.Autonomy, _ = hubgeom.AutonomyQuietly(prime, prime.WorktreeName)
	shuttle, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(prime), shuttleModule)
	if err != nil {
		return hubview.HeaderFacts{}, fmt.Errorf("read the shuttle config: %w", err)
	}
	state := shuttle.TentingState()
	facts.Tenting = state == shuttleengine.TentingOn
	facts.TentingShim = state == shuttleengine.TentingShim
	facts.TentingNotApplicable = state == shuttleengine.TentingNotApplicable
	return facts, nil
}

// readDaemon reads whether the dobby and the orch of the worktree named worktree run.
func readDaemon(prime *lymcwd.Location, start dobbyengine.StartDeps, worktree string) (hubview.Daemon, error) {
	daemon, location := hubview.Daemon{Name: worktree}, prime
	if worktree == prime.WorktreeName {
		daemon.Name = dobbyengine.PrimeLabel
	} else {
		var err error
		if location, err = lymcwd.NamedWorktree(prime.HubPath, worktree); err != nil {
			return hubview.Daemon{}, err
		}
	}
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

// autonomySetter returns the setter of the autonomy level of the hub whose prime is prime.
// It asks for a refresh of the hub's status bar after each set, a failed one included.
func autonomySetter(prime *lymcwd.Location) func(level stopclass.Level, env []string, started func(pid int)) error {
	return func(level stopclass.Level, env []string, started func(pid int)) error {
		err := hubgeom.SetAutonomy(prime, dobbyengine.AutonomyLevel(level), hubview.ViewWhy, selfexec.LymBinary, env, started)
		reedengine.RequestBarRefresh(prime.HubPath)
		return err
	}
}
