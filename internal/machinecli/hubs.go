// hubs.go finds the hubs the machine verbs reach.
// They are the live hubs of the records of hubs and one hub by its shortname.
// A machine-name sweep also reaches the hub of the working directory.

package machinecli

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// recordDir returns the per-user state directory that holds the records of hubs.
func recordDir() (string, error) {
	dir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("the per-user state directory of the records of hubs does not resolve: %w", err)
	}
	return dir, nil
}

// liveHubEntries returns the hubs the records of hubs under the state directory dir list as live, with their shortnames.
// An unreadable record is an error naming the hub directory.
func liveHubEntries(dir string) ([]hubregistry.Entry, error) {
	records, err := hubregistry.Open(dir)
	if err != nil {
		return nil, err
	}
	entries, err := records.Live()
	if err != nil {
		return nil, fmt.Errorf("read the records of hubs in %s: %w", hubregistry.HubDir(dir), err)
	}
	return entries, nil
}

// liveHubs returns the paths of the hubs the records of hubs in dir list as live.
func liveHubs(dir string) ([]string, error) {
	entries, err := liveHubEntries(dir)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		paths = append(paths, entry.HubPath)
	}
	return paths, nil
}

// lookupHub returns the path of the one hub the records of hubs hold under shortname.
// A shortname that names no hub, or several, is refused with its way forward.
func lookupHub(shortname string) (string, error) {
	dir, err := recordDir()
	if err != nil {
		return "", err
	}
	records, err := hubregistry.Open(dir)
	if err != nil {
		return "", err
	}
	return records.Lookup(shortname)
}

// hubOfDir returns the hub dir lies in.
// A hub worktree and its subdirectories count, and so does the hub's container directory.
// A directory outside any hub has none.
func hubOfDir(dir string) (string, bool) {
	if location, err := lymcwd.ResolveWorktree(dir); err == nil && preflight.BoardLymPresent(location) {
		return location.HubPath, true
	}
	if _, found := fabricengine.ReadShortname(fabriclayout.BoltDir(dir)); found {
		return dir, true
	}
	return "", false
}

// hubsToSweep returns the live hubs of the records of hubs plus the hub of cwd, each once.
// The record's order stands, with the hub of cwd last when the record lacks it.
// A record that does not read refuses before any write.
func hubsToSweep(d deps, cwd string) ([]string, error) {
	recorded, err := d.hubs()
	if err != nil {
		return nil, err
	}
	var hubs []string
	for _, hub := range recorded {
		if !slices.Contains(hubs, hub) {
			hubs = append(hubs, hub)
		}
	}
	if hub, found := d.cwdHub(cwd); found && !slices.Contains(hubs, hub) {
		hubs = append(hubs, hub)
	}
	return hubs, nil
}
