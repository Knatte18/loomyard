// finalize_reads.go shares across one Finalize's steps the git reads several of them ask alike.
// The steps that check a change, judge a merge and narrow the gate each list the paths between two commits.

package landingshed

import (
	"encoding/hex"
	"slices"
	"sync"
)

// The lengths of a full object name in hex, for a SHA-1 and a SHA-256 repository.
const (
	sha1HexLength   = 40
	sha256HexLength = 64
)

// withSharedReads returns deps with its changed-path read answered once per pair of commits, for the life of deps.
func withSharedReads(deps Deps) Deps {
	deps.ChangedPaths = changedPathsOnce(deps.ChangedPaths)
	return deps
}

// changedPathsOnce returns read with each answer kept, keyed by the two commits it was asked about.
// Two full hex object names name fixed trees, so a kept answer never goes stale.
// A pair holding any other revision, such as a branch name, is read afresh each time, and a failed read is not kept.
// Each answer is a copy, so a caller that changes it changes no kept answer.
// A nil read stays nil, so a step that checks the seam for nil still finds it unwired.
func changedPathsOnce(read func(from, to string) ([]string, error)) func(from, to string) ([]string, error) {
	if read == nil {
		return nil
	}
	var mu sync.Mutex
	kept := map[[2]string][]string{}
	return func(from, to string) ([]string, error) {
		if !fullObjectName(from) || !fullObjectName(to) {
			return read(from, to)
		}
		key := [2]string{from, to}
		mu.Lock()
		paths, held := kept[key]
		mu.Unlock()
		if held {
			return slices.Clone(paths), nil
		}
		paths, err := read(from, to)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		kept[key] = paths
		mu.Unlock()
		return slices.Clone(paths), nil
	}
}

// fullObjectName reports whether name is a full hex object name of a SHA-1 or a SHA-256 repository.
func fullObjectName(name string) bool {
	if len(name) != sha1HexLength && len(name) != sha256HexLength {
		return false
	}
	_, err := hex.DecodeString(name)
	return err == nil
}
