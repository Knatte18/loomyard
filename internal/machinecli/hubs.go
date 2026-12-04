// hubs.go finds the hubs the machine verbs reach.
// They are the live hubs of the records of hubs and one hub by its shortname.
// A machine-name sweep also reaches the hub of the working directory.

package machinecli

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/areacli"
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

// areaHubError is the refusal of a shortname that resolves to an area hub; it carries its own way forward.
type areaHubError struct{ error }

// openRecords opens the records of hubs in the per-user state directory.
func openRecords() (hubregistry.Records, error) {
	dir, err := recordDir()
	if err != nil {
		return hubregistry.Records{}, err
	}
	return hubregistry.Open(dir)
}

// isAreaHub reports whether the hub at hubPath is an area hub.
func isAreaHub(hubPath string) (bool, error) {
	records, err := openRecords()
	if err != nil {
		return false, err
	}
	return records.IsAreaHub(hubPath)
}

// lookupHub returns the path of the one hub the records of hubs hold under shortname.
// A shortname that names no hub, or several, or an area hub is refused with its way forward.
func lookupHub(shortname string) (string, error) {
	records, err := openRecords()
	if err != nil {
		return "", err
	}
	path, err := records.Lookup(shortname)
	if err != nil {
		return "", err
	}
	area, err := records.IsAreaHub(path)
	if err != nil {
		return "", err
	}
	if area {
		return "", areaHubError{areacli.HubRefusal(path)}
	}
	return path, nil
}

// areaEntry reports whether the hub of entry is an area hub: one the area registry marks, or one isAreaHub reports.
func (d deps) areaEntry(entry hubregistry.Entry) (bool, error) {
	if entry.Area {
		return true, nil
	}
	if d.isAreaHub == nil {
		return false, nil
	}
	return d.isAreaHub(entry.HubPath)
}

// areaHubNotice says that the verb leaves the area hub at hub alone, and the way forward.
func areaHubNotice(hub string) string {
	return fmt.Sprintf("the area hub %s is skipped: %v", hub, areacli.HubRefusal(hub))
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
// An area hub is left out, and skipped holds one notice for each.
// A record that does not read refuses before any write.
func hubsToSweep(d deps, cwd string) (hubs, skipped []string, err error) {
	candidates, err := d.hubs()
	if err != nil {
		return nil, nil, err
	}
	if hub, found := d.cwdHub(cwd); found {
		candidates = append(slices.Clone(candidates), hub)
	}
	var seen []string
	for _, hub := range candidates {
		if slices.Contains(seen, hub) {
			continue
		}
		seen = append(seen, hub)
		area, err := d.areaEntry(hubregistry.Entry{HubPath: hub})
		if err != nil {
			return nil, nil, err
		}
		if area {
			skipped = append(skipped, areaHubNotice(hub))
			continue
		}
		hubs = append(hubs, hub)
	}
	return hubs, skipped, nil
}
