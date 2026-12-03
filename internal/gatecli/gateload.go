// gateload.go resolves the hub or worktree a gate call runs for and loads its gate config.
// It holds the refusals for a directory in no worktree and for a config that is absent or does not load.

package gatecli

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/preflight"
)

// configDirs returns the directories a hub-wide module loads its config from for location.
// Inside a hub these are the hub's, with this machine's override; outside every hub they are the worktree's own.
func configDirs(location *lymcwd.Location, inHub bool) configengine.Dirs {
	if inHub {
		return fabricengine.ConfigDirs(location)
	}
	return configengine.Dirs{Anchor: location.AnchorPath()}
}

// loadGate resolves the worktree that contains dir and loads its gate config.
// Inside a hub the config is the hub's, with this machine's override; outside every hub it is the worktree's own.
// A plain git worktree of a hub's repository, made outside the hub, takes the hub's config.
// In that case location is the hub's worktree that holds the repository's main worktree.
// plainRoot is then the plain worktree's root, and it is empty for every other dir.
// A refusal is returned as its message, with the other results unset.
// loadErr is the load's error when a gate config is present and does not load, and nil otherwise.
func loadGate(dir string) (location *lymcwd.Location, inHub bool, plainRoot string, cfg gateslot.Config, refusal string, loadErr error) {
	location, inHub, err := resolveHub(dir)
	if err != nil {
		refusal, loadErr = gateLoadRefusal(loadStepResolveHub, dir, err)
		return nil, false, "", gateslot.Config{}, refusal, loadErr
	}
	if !inHub {
		location, err = lymcwd.ResolveWorktree(dir)
		if err != nil {
			refusal, loadErr = gateLoadRefusal(loadStepResolveWorktree, dir, err)
			return nil, false, "", gateslot.Config{}, refusal, loadErr
		}
		hubLocation, found := hubOfRepository(dir)
		if !found {
			cfg, err = gateslot.LoadConfig(configDirs(location, false))
			if err != nil {
				refusal, loadErr = gateLoadRefusal(loadStepWorktreeConfig, dir, err)
				return nil, false, "", gateslot.Config{}, refusal, loadErr
			}
			return location, false, "", cfg, "", nil
		}
		location, plainRoot = hubLocation, location.WorktreePath()
	}
	cfg, err = gateslot.LoadConfig(configDirs(location, true))
	if err != nil {
		refusal, loadErr = gateLoadRefusal(loadStepHubConfig, dir, err)
		return nil, false, "", gateslot.Config{}, refusal, loadErr
	}
	return location, true, plainRoot, cfg, "", nil
}

// resolveHub returns the location of the hub worktree that contains dir, and whether dir is inside a hub at all.
// A dir in a records worktree resolves to the code worktree it pairs with, since every gate verb acts on code.
// A dir outside every git worktree, or in a worktree whose hub carries no board, is outside every hub.
func resolveHub(dir string) (*lymcwd.Location, bool, error) {
	location, err := lymcwd.ResolveWorktree(dir)
	if errors.Is(err, lymcwd.ErrNotAGitRepo) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("resolve the worktree of %s: %w", dir, err)
	}
	if location, err = fabricengine.CodeLocation(location); err != nil {
		return nil, false, fmt.Errorf("resolve the code worktree of %s: %w", dir, err)
	}
	if !preflight.BoardLymPresent(location) {
		return nil, false, nil
	}
	return location, true, nil
}

// hubOfRepository returns the hub location of the repository that holds dir, a directory in no hub.
// It also reports whether that repository's main worktree is a worktree of a hub.
func hubOfRepository(dir string) (*lymcwd.Location, bool) {
	mainRoot, err := lymcwd.MainWorktreeRoot(dir)
	if err != nil {
		return nil, false
	}
	location, inHub, err := resolveHub(mainRoot)
	if err != nil || !inHub {
		return nil, false
	}
	return location, true
}

// gateLoadStep names the step of loading a gate config that failed.
type gateLoadStep int

const (
	// loadStepResolveHub is the lookup of the hub that holds the directory.
	loadStepResolveHub gateLoadStep = iota
	// loadStepResolveWorktree is the lookup of the git worktree of a directory outside every hub.
	loadStepResolveWorktree
	// loadStepWorktreeConfig is the load of the gate config of a worktree outside every hub.
	loadStepWorktreeConfig
	// loadStepHubConfig is the load of the gate config of a hub.
	loadStepHubConfig
)

// gateLoadRefusal returns the refusal for err, which failed step while loading the gate config for dir.
// loadErr is err when a gate config is present and does not load, and nil for any other failure.
func gateLoadRefusal(step gateLoadStep, dir string, err error) (refusal string, loadErr error) {
	switch step {
	case loadStepResolveHub:
		return fmt.Sprintf("gate test: %v; way forward: re-run the same command", err), nil
	case loadStepResolveWorktree:
		if errors.Is(err, lymcwd.ErrNotAGitRepo) {
			return fmt.Sprintf("gate test: %s is in no git worktree, so no gate.yaml applies; way forward: run \"lym config gate\" in a git worktree to write its own gate.yaml, then run the same command from there%s", dir, roleClause), nil
		}
		return fmt.Sprintf("gate test: resolve the worktree of %s: %v; way forward: re-run the same command", dir, err), nil
	case loadStepWorktreeConfig:
		refusal = fmt.Sprintf("gate test: cannot read the worktree's gate config: %v; way forward: take the step it names, then re-run the same command", err)
		if errors.Is(err, gateslot.ErrConfigAbsent) {
			return refusal, nil
		}
		return refusal, err
	}
	if errors.Is(err, gateslot.ErrConfigAbsent) {
		return fmt.Sprintf("gate test: the hub has no gate config: %v; way forward: run \"lym fabric reconcile\", then re-run the same command; a session lym refuses the verb from reports status: FAILED and the orch runs it", err), nil
	}
	return fmt.Sprintf("gate test: cannot read the hub's gate config: %v; way forward: take the step it names, then re-run the same command", err), err
}
