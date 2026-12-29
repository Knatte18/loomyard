// hubslots.go counts the slots of the hub's shared run limit that the runs of its other worktrees take:
// it reads the facts of each run, its board entry, state, owner and locks, that the slot rule asks for.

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
// Its board entry is read from the local board at geom.BoardDir.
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
	reader := &slotFactReader{
		prime: prime, parents: parents, entries: entries, entryOf: entryOf, owners: owners, here: here,
		dependencies: boardengine.DependenciesAt(geom.BoardDir, entries),
		listing:      pairteardown.NewRunListing(prime, parents.Of, entryOf),
	}
	others := 0
	for _, run := range runs {
		if reader.takesSlot(run) {
			others++
		}
	}
	return dobbyengine.HubSlots{MaxRuns: cfg.HubMaxRuns, OtherRuns: others}, nil
}

// slotFactReader reads the slot facts of the runs of other dobbies, over one reading of the board.
type slotFactReader struct {
	prime        *lymcwd.Location
	parents      *DobbyParents
	entries      []boardengine.Task
	entryOf      map[string]boardengine.Task
	owners       boardengine.Owners
	here         machinename.Identity
	dependencies boardengine.Dependencies
	listing      *pairteardown.RunListing
}

// takesSlot reports whether run takes a slot, reading no more of it than the slot rule asks for.
func (r *slotFactReader) takesSlot(run dobbyRun) bool {
	entry, onBoard := r.entryOf[run.slug]
	facts := dobbyengine.SlotFacts{
		State:         string(run.status.State),
		EntryEnded:    entryEnded(entry, onBoard),
		Review:        entry.OriginBranch != "",
		WaitsOnOthers: waitsOnOthers(r.entries, entry),
	}
	for {
		takes, next := dobbyengine.TakesSlot(facts)
		switch next {
		case dobbyengine.SlotReadNone:
			return takes
		case dobbyengine.SlotReadOwner:
			facts.OwnedElsewhere = r.readOwnedElsewhere(run.slug)
		case dobbyengine.SlotReadParked:
			facts.Parked, facts.DependencyPending = r.readParked(run, entry)
		case dobbyengine.SlotReadDriverLock:
			facts.DriverLockHeld = r.readDriverLock(run)
		case dobbyengine.SlotReadChildDriverLock:
			facts.ChildDriverLockHeld = r.readChildDriverLock(run.slug)
		default:
			panic(fmt.Sprintf("battencli: the slot rule asks for the unknown read %d", next))
		}
	}
}

// readOwnedElsewhere reads whether another machine owns the run of slug, with one Warn per episode of failed reads.
func (r *slotFactReader) readOwnedElsewhere(slug string) dobbyengine.SlotFact {
	ownership, err := r.owners.OwnershipOf(slug, r.here, r.parents.Of)
	if err != nil {
		unreadableSlotOwner.Fail(slug, "battencli: a run's owner is unreadable and the run counts in the hub count", "slug", slug, "error", err)
		return dobbyengine.SlotFactUnread
	}
	unreadableSlotOwner.Recover(slug, "battencli: a run's owner reads again", "slug", slug)
	return dobbyengine.SlotFactOf(ownership.Elsewhere)
}

// readParked reads whether run is parked, and whether a dependency of its entry is pending.
func (r *slotFactReader) readParked(run dobbyRun, entry boardengine.Task) (parked dobbyengine.SlotFact, pending bool) {
	if run.unreadable != nil {
		// The listing warned of the status already.
		return dobbyengine.SlotFactUnread, false
	}
	records, inputs, err := r.listing.Read(run.slug)
	if err != nil {
		warnParkedUnread(run.slug, err)
		return dobbyengine.SlotFactUnread, false
	}
	reading, _ := runfsm.Judge(records, inputs, runfsm.Aside{})
	return dobbyengine.SlotFactOf(reading.State == runfsm.Parked), len(r.dependencies.Pending(entry)) > 0
}

// readDriverLock reads whether the driver lock of run is held, with a Warn that says what a failed read means for it.
func (r *slotFactReader) readDriverLock(run dobbyRun) dobbyengine.SlotFact {
	held, err := lock.Held(shedrun.DriverLock(r.prime, run.slug))
	switch {
	case err == nil:
		return dobbyengine.SlotFactOf(held)
	case run.status.State == shedengine.StateDone:
		logger.Warn("battencli: a done run's driver lock is unreadable and the run is left out of the hub count", "slug", run.slug, "error", err)
	default:
		warnParkedUnread(run.slug, err)
	}
	return dobbyengine.SlotFactUnread
}

// readChildDriverLock reads whether the driver lock of the child in the pair of slug's run is held.
func (r *slotFactReader) readChildDriverLock(slug string) dobbyengine.SlotFact {
	pair, err := lymcwd.NamedWorktree(r.prime.HubPath, slug)
	if err != nil {
		warnParkedUnread(slug, err)
		return dobbyengine.SlotFactUnread
	}
	held, err := lock.Held(shedrun.DriverLock(pair, shedrun.SelfRunID))
	if err != nil {
		warnParkedUnread(slug, err)
		return dobbyengine.SlotFactUnread
	}
	return dobbyengine.SlotFactOf(held)
}

// warnParkedUnread logs that err keeps the run of slug from being judged parked, so that it counts.
func warnParkedUnread(slug string, err error) {
	logger.Warn("battencli: whether a run is parked is unreadable and the run counts in the hub count", "slug", slug, "error", err)
}

// unreadableSlotOwner keeps one failure episode per run whose owner does not read, which the hub count counts.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableSlotOwner logger.EpisodeSet
