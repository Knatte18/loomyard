// slotrule.go is the one rule for which runs take a slot, under beam.max_runs and beam.hub_max_runs alike.
// A reader gathers the facts of a run and never judges them itself.

package dobbyengine

// SlotFact is a fact of a run that takes a read of its records or locks to learn.
// Its zero value is a fact not read yet.
type SlotFact int

const (
	// SlotFactPending is a fact not read yet.
	SlotFactPending SlotFact = iota
	// SlotFactNo is a fact that read as false.
	SlotFactNo
	// SlotFactYes is a fact that read as true.
	SlotFactYes
	// SlotFactUnread is a fact whose read failed.
	SlotFactUnread
)

// SlotFactOf returns the fact that read as holds.
func SlotFactOf(holds bool) SlotFact {
	if holds {
		return SlotFactYes
	}
	return SlotFactNo
}

// SlotFacts is what is known of one run when it is judged whether the run takes a slot.
type SlotFacts struct {
	// State is batten's status state, empty for a status that does not read.
	State string
	// EntryEnded reports whether the run's board entry is done or gone from the board.
	EntryEnded bool
	// Review reports whether the run reviews a branch, and so waits on the operator while the branch stands.
	Review bool
	// WaitsOnOthers reports whether the run stands at a row where it only waits on other entries.
	WaitsOnOthers bool
	// PassInFlight reports whether a pass the judging dobby spawned for the run is in flight.
	// A reader outside that dobby cannot know and leaves it false.
	PassInFlight bool
	// OwnedElsewhere is whether another machine owns the run.
	OwnedElsewhere SlotFact
	// Parked is whether the run is parked, and DependencyPending whether a dependency of its entry is pending.
	// DependencyPending is known once Parked is.
	Parked            SlotFact
	DependencyPending bool
	// DriverLockHeld and ChildDriverLockHeld are whether the driver locks of the run and of its child are held.
	DriverLockHeld      SlotFact
	ChildDriverLockHeld SlotFact
}

// SlotRead names the fact of SlotFacts a judgment still needs.
type SlotRead int

const (
	// SlotReadNone means the facts read so far decide.
	SlotReadNone SlotRead = iota
	// SlotReadOwner asks for OwnedElsewhere.
	SlotReadOwner
	// SlotReadParked asks for Parked, and with it DependencyPending.
	SlotReadParked
	// SlotReadDriverLock asks for DriverLockHeld.
	SlotReadDriverLock
	// SlotReadChildDriverLock asks for ChildDriverLockHeld.
	SlotReadChildDriverLock
)

// TakesSlot reports whether the run of facts takes a slot, or names the one fact to read before it is asked again.
// The answer stands only with SlotReadNone.
// A run whose entry ended, a review and a run that waits on others take none, whatever their state.
// Neither does a cancelled run, or a done one whose driver lock is free, unless a pass of it is in flight.
// A run another machine owns takes none here.
// A parked run takes none while a dependency is pending, nor after that until something resumes it:
// a pass in flight or a held driver lock, its own or its child's.
// Every other run takes a slot.
// A fact that does not read leaves the run its slot, except the driver lock of a done run, which then takes none.
func TakesSlot(facts SlotFacts) (takes bool, next SlotRead) {
	if facts.EntryEnded || facts.Review || facts.WaitsOnOthers {
		return false, SlotReadNone
	}
	if !facts.PassInFlight {
		switch facts.State {
		case runStateCancelled:
			return false, SlotReadNone
		case runStateDone:
			if facts.DriverLockHeld == SlotFactPending {
				return false, SlotReadDriverLock
			}
			if facts.DriverLockHeld != SlotFactYes {
				return false, SlotReadNone
			}
		}
	}
	switch facts.OwnedElsewhere {
	case SlotFactPending:
		return false, SlotReadOwner
	case SlotFactYes:
		return false, SlotReadNone
	case SlotFactUnread:
		return true, SlotReadNone
	}
	switch {
	case facts.Parked == SlotFactPending:
		return false, SlotReadParked
	case facts.Parked != SlotFactYes:
		return true, SlotReadNone
	case facts.DependencyPending:
		return false, SlotReadNone
	case facts.PassInFlight:
		return true, SlotReadNone
	}
	return resumedByLock(facts)
}

// resumedByLock reports whether a held driver lock resumes the parked run of facts, or names the lock to read first.
// A lock that does not read counts as held.
func resumedByLock(facts SlotFacts) (resumed bool, next SlotRead) {
	locks := []struct {
		held SlotFact
		read SlotRead
	}{
		{facts.DriverLockHeld, SlotReadDriverLock},
		{facts.ChildDriverLockHeld, SlotReadChildDriverLock},
	}
	for _, lock := range locks {
		if lock.held == SlotFactPending {
			return false, lock.read
		}
		if lock.held != SlotFactNo {
			return true, SlotReadNone
		}
	}
	return false, SlotReadNone
}

// slotsTaken counts the runs that take a slot, each judged from its RunView and its entry in record.
// inFlight reports whether a pass the dobby spawned for a slug is in flight.
func slotsTaken(runs []RunView, record State, inFlight func(slug string) bool) int {
	count := 0
	for _, run := range runs {
		// No fact of a listed run is pending, so the rule asks for none.
		if takes, _ := TakesSlot(slotFactsOf(run, record.Runs[run.Slug].OwnedElsewhere, inFlight(run.Slug))); takes {
			count++
		}
	}
	return count
}

// slotFactsOf returns the facts of the listed run, none of them left to read.
func slotFactsOf(run RunView, ownedElsewhere, inFlight bool) SlotFacts {
	return SlotFacts{
		State:               run.State,
		EntryEnded:          run.EntryEnded,
		Review:              run.Review,
		WaitsOnOthers:       run.WaitsOnOthers,
		PassInFlight:        inFlight,
		OwnedElsewhere:      SlotFactOf(ownedElsewhere),
		Parked:              SlotFactOf(parked(run)),
		DependencyPending:   run.DependencyPending,
		DriverLockHeld:      lockFact(run.DriverLockHeld, run.DriverLockUnread),
		ChildDriverLockHeld: lockFact(run.ChildDriverLockHeld, run.ChildDriverLockUnread),
	}
}

// lockFact returns the fact of a lock that read as held, or that did not read when unread is set.
func lockFact(held, unread bool) SlotFact {
	if unread {
		return SlotFactUnread
	}
	return SlotFactOf(held)
}
