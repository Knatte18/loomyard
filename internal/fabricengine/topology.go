// topology.go holds Topology, the entry point for the hub-scoped worktree-topology verbs.

package fabricengine

import (
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// Topology is the high-level facade over hub-scoped worktree-topology operations.
// It holds the configuration needed by all topology methods.
// The unexported fields other than cfg and those a Set method fills are test seams, zero in production.
type Topology struct {
	cfg Config
	// leftover finishes a directory git deregistered but left.
	leftover leftoverSeam
	// inFlight answers which other pairs' sessions are live when a pair is removed; nil answers none.
	inFlight InFlightProbe
	// runOwner answers whether another machine owns a run; nil makes a cleanup list no branch only origin holds.
	runOwner OwnerReader
	// gcAutoThreshold is the loose-object estimate above which a removal's foreground gc packs a store.
	gcAutoThreshold int
	// anchor stands in for the failures of an anchor change's weft move.
	anchor anchorSeams
	// teardownWait bounds how long a mutation of a pair waits for the pair's teardown lock.
	teardownWait time.Duration
	// archiveSleep sleeps between the attempts of an archive-tag push; nil sleeps for real.
	archiveSleep func(time.Duration)
	// beforeWire runs in Add once the weft worktree exists and before the junctions are wired.
	beforeWire func()
	// cleanupAfterEnumerate runs in Cleanup once per orphan right before the slug's teardown lock is taken.
	cleanupAfterEnumerate func()
	// teardownChildEnds makes an in-process teardown record its remote job as pending and drop it unrun.
	// A detached child that ended before its first remote step would do the same.
	teardownChildEnds bool
}

// SetInFlightProbe sets the probe that a removal's store housekeeping consults before it compacts the stores.
// While the probe reports another pair's live session, or fails, housekeeping prunes no object.
func (t *Topology) SetInFlightProbe(probe InFlightProbe) {
	t.inFlight = probe
}

// NewTopology returns a Topology operating with the given config.
func NewTopology(cfg Config) *Topology {
	return &Topology{
		cfg:             cfg,
		teardownWait:    fabriclayout.StatusPushLockWait,
		gcAutoThreshold: defaultGCAutoThreshold,
	}
}
