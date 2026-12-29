// farmdata.go reads the directories outside the worktree that a tier's farm runs need.
// The hub's committed config lists them.

package gatecli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/lymnet/farmcaller"
)

// dataReads holds what a call has read of one tier's data directories.
type dataReads struct {
	once sync.Once
	data farmcaller.DataDirs
	err  error
}

// dataOf returns the reads of the data directories of tier number, the same ones at every call.
func (r *farmReads) dataOf(number int) *dataReads {
	r.mu.Lock()
	defer r.mu.Unlock()
	reads, found := r.dataByTier[number]
	if !found {
		if r.dataByTier == nil {
			r.dataByTier = map[int]*dataReads{}
		}
		reads = &dataReads{}
		r.dataByTier[number] = reads
	}
	return reads
}

// farmData returns what a farm run of run sends of the directories its tier lists, none for a tier that lists none.
// An error says why the run cannot go to a farm, with the way forward.
// The call reads the directories once for each tier.
func (e *execution) farmData(run tierRun) (farmcaller.DataDirs, error) {
	if len(run.tier.FarmData) == 0 {
		return farmcaller.DataDirs{}, nil
	}
	reads := e.farmReads.dataOf(run.number)
	reads.once.Do(func() {
		reads.data, reads.err = readFarmData(e.location, tierName(run.number), run.tier.FarmData)
	})
	return reads.data, reads.err
}

// readFarmData reads entries, the data directories the loaded config lists for tier, in the hub of location.
// A file with a secret's name stays on this machine.
// Entries that the hub's committed config does not list are an error, and nothing is read.
func readFarmData(location *lymcwd.Location, tier string, entries []string) (farmcaller.DataDirs, error) {
	key := tierKeyName(tier, tierFarmDataLeaf)
	if err := checkCommittedFarmData(location, tier, entries); err != nil {
		return farmcaller.DataDirs{}, fmt.Errorf("%s names directories to send, and only the hub's committed config may: %w%s",
			key, err, roleClause)
	}
	secrets, err := farmSecrets(location)
	if err != nil {
		return farmcaller.DataDirs{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return farmcaller.DataDirs{}, fmt.Errorf("find the home directory %s counts from: %w", key, err)
	}
	staysHome := func(name string) bool {
		_, secret := secrets.MatchUncommitted(name)
		return secret
	}
	data, err := farmcaller.ReadDataDirs(home, gateslot.FarmDataBelowHome(entries), staysHome)
	if err != nil {
		return farmcaller.DataDirs{}, fmt.Errorf("%s: %w; way forward: put the directory right on this machine, "+
			"or take it off %s with \"lym config gate\" from the prime, then re-run the same command%s", key, err, key, roleClause)
	}
	return data, nil
}

// checkCommittedFarmData returns an error unless entries are what the hub of location has committed for tier.
// The hub's gate config at its last commit must list exactly them as the tier's data directories.
// The error ends in its way forward.
func checkCommittedFarmData(location *lymcwd.Location, tier string, entries []string) error {
	const fixCause = "; way forward: fix what this names, then re-run the same command"
	board := fabricengine.ConfigDirs(location).Board
	if board == "" {
		return errors.New("the hub has no Bolt checkout, which holds that config" + fixCause)
	}
	file := filepath.ToSlash(configengine.ConfigFileRel(configModule))
	content, _, err := gitrepo.New(board).FileAt("HEAD", file)
	if err != nil {
		return fmt.Errorf("%w"+fixCause, err)
	}
	committed, err := gateslot.FarmDataIn(content, tier)
	if err != nil {
		return fmt.Errorf("%w"+fixCause, err)
	}
	if slices.Equal(committed, entries) {
		return nil
	}
	path := filepath.Join(board, filepath.FromSlash(file))
	// The loaded entries have their env markers expanded, and the committed text has not.
	if slices.ContainsFunc(committed, func(entry string) bool { return strings.Contains(entry, "${env:") }) {
		return fmt.Errorf("the last commit of %s lists %q, and farm_data takes no env marker; "+
			"way forward: write each directory out in full with \"lym config gate\" from the prime, "+
			"see that the hub's gate config is committed, then re-run the same command",
			path, committed)
	}
	return fmt.Errorf("%s lists %q, and its last commit %q; way forward: commit the hub's gate config, then re-run the same command",
		path, entries, committed)
}
