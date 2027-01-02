// profileswitch.go replaces one run profile's values in a pair's local config by those of another.

package battencli

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fsx"
)

// ProfileSwitch names the run whose local config moves from its profile to another.
type ProfileSwitch struct {
	// Anchor is the worktree anchor that holds the run's local config.
	Anchor string
	// Run is the run's recipe and settings, its Profile the one the run leaves.
	Run battenshed.RunSettings
	// To is the profile the run goes on under.
	To string
	// LastModule is the config module written after all others.
	LastModule string
}

// SwitchRunProfile writes the values of change.To into the run's local config in place of those of the profile it leaves.
// The profiles are read through dirs.
// A value that neither the profile nor the run's own settings gave stays.
// A second call with the same change finishes one that stopped halfway.
func SwitchRunProfile(dirs configengine.Dirs, change ProfileSwitch) error {
	left, err := prepareRunSettings(dirs, change.Run)
	if err != nil {
		return fmt.Errorf("read the run profile %s: %w", change.Run.Profile, err)
	}
	next := change.Run
	next.Profile = change.To
	taken, err := prepareRunSettings(dirs, next)
	if err != nil {
		return fmt.Errorf("read the run profile %s: %w", change.To, err)
	}

	union := maps.Clone(left)
	maps.Copy(union, taken)
	modules := slices.SortedFunc(maps.Keys(union), func(a, b string) int {
		if (a == change.LastModule) != (b == change.LastModule) {
			return map[bool]int{true: 1, false: -1}[a == change.LastModule]
		}
		return cmp.Compare(a, b)
	})
	for _, module := range modules {
		document, _, found, err := layLocalOverride(change.Anchor, module, taken[module], [][]byte{left[module]})
		if err != nil {
			return err
		}
		if !found {
			if len(taken[module]) == 0 {
				continue
			}
			document = taken[module]
		}
		if err := fsx.AtomicWriteBytes(configengine.LocalFile(change.Anchor, module), document); err != nil {
			return err
		}
	}
	return nil
}
