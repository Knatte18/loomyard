// hubslots.go counts the slots of the hub's shared run limit that the runs of its other worktrees take:
// it reads each run's board entry, state, owner and locks, and judges from them whether the run holds a slot.

package battencli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// HubSlots returns the prime's beam.hub_max_runs setting and the count of runs the hub's other dobbies drive here.
// A counted run is a batten run of the prime that geom's worktree does not drive and that takes a slot.
// Its entry on the local board at geom.BoardDir is neither done nor gone, and no action holds it at Finalize.
// It is no pawl run without its landing hold, and the board reads no other machine as its owner.
// A run in state done takes a slot only while its driver lock is held, and one in state cancelled takes none.
// A parked run takes none while a dependency of its entry is pending.
// It takes none either once none is pending, while neither its batten nor its child driver lock is held.
// A run whose seed or parent does not read is left out, with one Warn, and so is a done run whose driver lock does not.
// A run whose owner does not read is counted, with one Warn.
// An unreadable parent or owner warns once per episode.
// A run whose status does not read is counted as one that has not ended, with one Warn.
// A run whose records or locks do not read for the parked judgment is counted, with one Warn.
func HubSlots(prime *lymcwd.Location, geom dobbyengine.Geometry, parents *DobbyParents) (dobbyengine.HubSlots, error) {
	cfg, err := dobbyengine.LoadConfig(fabricengine.ConfigDirs(prime))
	if err != nil {
		return dobbyengine.HubSlots{}, fmt.Errorf("load the prime's beam.yaml: %w", err)
	}
	slugs, err := shedrun.List(prime)
	if err != nil {
		return dobbyengine.HubSlots{}, err
	}
	entries, err := boardengine.ReadTasks(geom.BoardDir)
	if err != nil {
		return dobbyengine.HubSlots{}, fmt.Errorf("read the board: %w", err)
	}
	runs, err := battenRunsWhere(prime, parents, &unreadableRunParent, boardengine.RootDrivenBeams(entries), slugs, func(driver string) bool { return driver != geom.Slug })
	if err != nil {
		return dobbyengine.HubSlots{}, err
	}
	entryOf := make(map[string]boardengine.Task, len(entries))
	for _, entry := range entries {
		entryOf[entry.Slug] = entry
	}
	owners, err := boardengine.ReadOwners(geom.BoardDir)
	if err != nil {
		return dobbyengine.HubSlots{}, err
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return dobbyengine.HubSlots{}, err
	}
	dependencies := boardengine.DependenciesAt(geom.BoardDir, entries)
	listing := pairteardown.NewRunListing(prime, parents.Of, entryOf)
	others := 0
	for _, run := range runs {
		entry, onBoard := entryOf[run.slug]
		// Each early exit that does not count a run leaves one countsInHubSlots rejects on the facts read so far,
		// so no later read is made.
		facts := hubSlotFacts{precheck: slotPrecheckOf(entries, entry, onBoard, run.status.State)}
		if facts.precheck == slotPrecheckLeavesOut {
			continue
		}
		if facts.precheck == slotPrecheckNeedsDriverLock {
			held, err := lock.Held(shedrun.DriverLock(prime, run.slug))
			if err != nil {
				logger.Warn("battencli: a done run's driver lock is unreadable and the run is left out of the hub count", "slug", run.slug, "error", err)
				continue
			}
			if !held {
				continue
			}
			facts.driverLockHeld = true
		}
		ownership, err := owners.OwnershipOf(run.slug, here, parents.Of)
		if err != nil {
			// The run passed the precheck and the driver lock, so it counts as one owned here does.
			unreadableSlotOwner.Fail(run.slug, "battencli: a run's owner is unreadable and the run counts in the hub count", "slug", run.slug, "error", err)
			others++
			continue
		}
		unreadableSlotOwner.Recover(run.slug, "battencli: a run's owner reads again", "slug", run.slug)
		if ownership.Elsewhere {
			continue
		}
		facts.ownedHere = true
		// A run whose status does not read was warned of already and cannot be judged parked, so it counts.
		if run.unreadable == nil {
			facts.parkedFree, err = parkedHoldsNoSlot(prime, listing, run.slug, len(dependencies.Pending(entry)) > 0)
			if err != nil {
				logger.Warn("battencli: whether a run is parked is unreadable and the run counts in the hub count", "slug", run.slug, "error", err)
			}
		}
		if countsInHubSlots(facts) {
			others++
		}
	}
	return dobbyengine.HubSlots{MaxRuns: cfg.HubMaxRuns, OtherRuns: others}, nil
}

// parkedHoldsNoSlot reports whether the run of slug is parked and holds no slot, judged from outside its dobby.
// pending says whether a dependency of its entry is pending.
func parkedHoldsNoSlot(prime *lymcwd.Location, listing *pairteardown.RunListing, slug string, pending bool) (bool, error) {
	records, inputs, err := listing.Read(slug)
	if err != nil {
		return false, err
	}
	reading, _ := runfsm.Judge(records, inputs, runfsm.Aside{})
	view := dobbyengine.RunView{Run: reading.State, DependencyPending: pending}
	if view.Run != runfsm.Parked || pending {
		return dobbyengine.ParkedHoldsNoSlot(view), nil
	}
	pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err != nil {
		return false, err
	}
	if view.DriverLockHeld, err = lock.Held(shedrun.DriverLock(prime, slug)); err != nil {
		return false, err
	}
	if view.ChildDriverLockHeld, err = lock.Held(shedrun.DriverLock(pair, shedrun.SelfRunID)); err != nil {
		return false, err
	}
	return dobbyengine.ParkedHoldsNoSlot(view), nil
}

// unreadableSlotOwner keeps one failure episode per run whose owner does not read, which the hub count counts.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableSlotOwner logger.EpisodeSet

// slotPrecheck is what a run's board entry and state alone say about whether it holds a hub slot.
type slotPrecheck int

const (
	// slotPrecheckOpen means the entry and state leave the question to the run's owner and its parked judgment.
	slotPrecheckOpen slotPrecheck = iota
	// slotPrecheckLeavesOut means the run holds no slot.
	slotPrecheckLeavesOut
	// slotPrecheckNeedsDriverLock means the run holds a slot only while its driver lock is held.
	slotPrecheckNeedsDriverLock
)

// slotPrecheckOf judges whether a run holds a hub slot from the board's entries, its own entry and its state alone.
// A run whose entry ended or takes no slot holds none, and neither does a cancelled run.
// A done run holds one only while its driver lock is held.
func slotPrecheckOf(entries []boardengine.Task, entry boardengine.Task, onBoard bool, state shedengine.State) slotPrecheck {
	switch {
	case entryEnded(entry, onBoard), runTakesNoSlot(entries, entry), state == shedengine.StateCancelled:
		return slotPrecheckLeavesOut
	case state == shedengine.StateDone:
		return slotPrecheckNeedsDriverLock
	}
	return slotPrecheckOpen
}
