// dobbytidywaits.go reads the waits between tasks that a dobby's board-tidy agent may drop, from the hub's board.

package beamcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubboard"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// hubTidyWaits returns the reader of the waits that may be dropped among the tasks beam drives, the empty beam the prime.
// Each read loads the board config of the hub of prime afresh, and judges a started run by its own paths.
func hubTidyWaits(prime *lymcwd.Location, beam string) func() ([]boardengine.CandidateWait, error) {
	return func() ([]boardengine.CandidateWait, error) {
		cfg, err := hubboard.Config(prime)
		if err != nil {
			return nil, fmt.Errorf("load the board config for the waits between tasks: %w", err)
		}
		cfg.RunPaths = hubboard.RunPathsReader(prime)
		cfg.IsFile = hubboard.PrimeFileReader(prime)
		return boardengine.New(cfg).CandidateWaits(beam)
	}
}
