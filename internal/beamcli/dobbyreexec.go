// dobbyreexec.go tells the dobby whether its lym binary was replaced, for the hold on its passes until the re-exec.

package beamcli

import "github.com/Knatte18/loomyard/internal/selfexec"

// replacedAheadOfReexec returns a check that reports whether this process's lym binary was replaced on disk.
// It returns nil where the process cannot re-exec: a hold on the passes would then wait for nothing.
// The check counts its own sightings, apart from those of any other check of the binary.
func replacedAheadOfReexec() func() bool {
	binary := selfexec.New()
	if !binary.CanReexec() {
		return nil
	}
	return binary.Replaced
}
