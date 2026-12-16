// hubs.go reads every hub on the machine as the hub view shows it, and checks a hub path handed to the server.

package viewcli

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// listHubs returns every hub of the machine.
// The hubs of the machine record under stateDir come first.
// Each handed path follows when the record does not hold it and it passes the check of a handed path.
// A recorded hub with no prime carries its cause.
// A machine record that cannot be read gives one last entry with neither shortname nor path, whose cause names it.
// Each hub reads its costs through costs; a nil cache gives hubs whose costs are not read.
func listHubs(stateDir string, handed []string, costs *costCache) []hubview.Hub {
	var entries []hubregistry.Entry
	records, err := hubregistry.Open(stateDir)
	if err == nil {
		entries, err = records.Live()
	}

	var hubs []hubview.Hub
	listed := map[string]bool{}
	for _, entry := range entries {
		hubs = append(hubs, readHub(entry.HubPath, entry.Shortname, stateDir, costs))
		listed[entry.HubPath] = true
	}
	for _, handedPath := range handed {
		path, prime, shortname, refusal := resolveHandedHub(handedPath)
		if refusal != nil || listed[path] {
			continue
		}
		hubs = append(hubs, hubview.Hub{
			Shortname: shortname, Path: path, Handed: true, ConfigDirs: fabricengine.ConfigDirs(prime), ReadRuns: runsOf(prime),
			Prime: prime.AnchorPath(), WorktreeOf: worktreesOf(prime), ReadRecords: recordsOf(prime),
			ReadHeader: headerOf(prime), SetAutonomy: autonomySetter(prime), ReadFarm: farmOf(prime, stateDir),
			ReadPeerRuns: peerRunsOf(stateDir), OpenBoard: boardOf(prime), ReadCosts: costs.of(prime),
		})
		listed[path] = true
	}
	if err != nil {
		hubs = append(hubs, hubview.Hub{Cause: oneLine(fmt.Errorf("the machine record of hubs cannot be read: %w", err))})
	}
	return hubs
}

// readHub returns the hub at path under shortname, with the config directories and readers of its prime,
// or the cause it has none.
// stateDir is the per-user lym state directory, which holds the records of the farm machines, the peers and their runs.
// The hub reads its costs through costs, and none when costs is nil.
func readHub(path, shortname, stateDir string, costs *costCache) hubview.Hub {
	hub := hubview.Hub{Shortname: shortname, Path: path}
	prime, err := hubgeom.PrimeOfHub(path)
	if err != nil {
		hub.Cause = oneLine(fmt.Errorf("%w, then reload the page", refuseWithoutPrime(err)))
		return hub
	}
	hub.ConfigDirs, hub.ReadRuns = fabricengine.ConfigDirs(prime), runsOf(prime)
	hub.Prime, hub.WorktreeOf, hub.ReadRecords = prime.AnchorPath(), worktreesOf(prime), recordsOf(prime)
	hub.ReadHeader, hub.SetAutonomy = headerOf(prime), autonomySetter(prime)
	hub.ReadFarm, hub.OpenBoard = farmOf(prime, stateDir), boardOf(prime)
	hub.ReadCosts, hub.ReadPeerRuns = costs.of(prime), peerRunsOf(stateDir)
	return hub
}

// worktreesOf returns the lookup of the anchor path of a run's task worktree, over the hub whose prime is prime.
func worktreesOf(prime *lymcwd.Location) func(slug string) (string, bool) {
	return func(slug string) (string, bool) {
		pair := pairOf(prime, slug)
		if pair == nil {
			return "", false
		}
		return pair.AnchorPath(), true
	}
}

// checkHandedHub returns the absolute form of a handed hub path.
// It refuses a path with no prime worktree or no recorded shortname, naming the way forward.
func checkHandedHub(path string) (string, error) {
	absolute, _, _, err := resolveHandedHub(path)
	return absolute, err
}

// resolveHandedHub returns the absolute form of a handed hub path, the location of its prime worktree and its shortname.
// It refuses a path with no prime worktree or no recorded shortname, naming the way forward.
func resolveHandedHub(path string) (string, *lymcwd.Location, string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", nil, "", fmt.Errorf("make the hub path %s absolute: %w", path, err)
	}
	prime, err := hubgeom.PrimeOfHub(absolute)
	if err != nil {
		return "", nil, "", refuseWithoutPrime(err)
	}
	boltDir := fabriclayout.BoltDir(absolute)
	shortname, found := fabricengine.ReadShortname(boltDir)
	if !found {
		return "", nil, "", fmt.Errorf("the hub %s has no shortname in %s; way forward: record one with `lym fabric shortname <name>` from a worktree of the hub",
			absolute, filepath.Join(boltDir, fabriclayout.ShortnameFileName))
	}
	return absolute, prime, shortname, nil
}

// refuseWithoutPrime adds the way forward to the cause of a hub whose prime worktree does not resolve.
func refuseWithoutPrime(err error) error {
	return fmt.Errorf("%w; way forward: check that the hub's prime worktree exists and resolves, "+
		"or remove the extra clone if it is not used", err)
}

// oneLine returns the text of err with its line breaks replaced by spaces.
func oneLine(err error) string {
	return strings.ReplaceAll(err.Error(), "\n", " ")
}
