// outputfiles.go answers whether a run's output files are all there, and moves each to its present place.

package shuttleengine

import (
	"os"
	"slices"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/logger"
)

// allOutputFilesExist reports whether files is non-empty and every entry in it exists on disk.
// An empty list is an unawaited run's, which has no file contract to satisfy, so it never reads as finished.
// An agent that an earlier build started writes to that build's places.
// Once every file exists in one place or the other, each such file is moved to its present place.
func allOutputFilesExist(files []string) bool {
	if len(files) == 0 {
		return false
	}
	for _, f := range files {
		if !outputFileExists(f) {
			return false
		}
	}
	for _, f := range files {
		if err := agentdirs.Adopt(agentdirs.Place(f)); err != nil {
			logger.Warn("shuttle: a finished output file could not be moved to its folder", "file", f, "error", err)
			return false
		}
	}
	return true
}

// outputFileExists reports whether the output file named path exists, there or where an earlier build kept it.
func outputFileExists(path string) bool {
	present := agentdirs.Place(path)
	places := []string{path, present}
	if earlier, ok := agentdirs.EarlierPlace(present); ok {
		places = append(places, earlier)
	}
	return slices.ContainsFunc(places, func(place string) bool {
		_, err := os.Stat(place)
		return err == nil
	})
}
