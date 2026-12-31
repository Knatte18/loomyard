// reading.go holds the one read of a board that answers whether something can start:
// its entries, owners, waits, goals and parks, all from one load of the board file.

package boardengine

// Reading is one state of a board: its entries and what they, its owners and its record of other hubs' entries answer.
// Every answer comes from the same state, and a wait on another hub's entry is always judged by that record.
type Reading struct {
	// Tasks are the board's entries, in store order.
	Tasks []Task
	// Owners are the board's owner records, the zero value for a reading made from entries in memory.
	Owners Owners
	// foreign is the record that judges each dependency on another hub's entry.
	foreign ForeignRecord
}

// Read returns the reading of the local board file under boardDir, and writes nothing.
// An absent board file gives a reading with no entry.
func Read(boardDir string) (Reading, error) {
	store := NewStore(boardDir)
	if err := store.Load(); err != nil {
		return Reading{}, err
	}
	reading := NewReading(store.ListTasksFull(), store.foreign.withUnread(readForeignMarks(boardDir).Unread))
	reading.Owners = ownersOf(store.primeOwner, store.tasks)
	reading.Owners.Registry, reading.Owners.Holds = store.machines, store.holds
	reading.Owners = reading.Owners.withOpenHolds()
	return reading, nil
}

// NewReading returns the reading of entries, with foreign as the record of the other hubs' entries they wait on.
// An empty record counts every such wait open.
func NewReading(entries []Task, foreign ForeignRecord) Reading {
	return Reading{Tasks: entries, foreign: foreign}
}

// Waits returns the judge of the dependencies among the entries and on other hubs' entries.
func (r Reading) Waits() Dependencies {
	return newDependencies(r.Tasks).withForeign(r.foreign)
}

// Goals returns the approved goals the entries stand under.
func (r Reading) Goals() Goals {
	return newGoals(r.Tasks).withForeign(r.foreign)
}

// Parks returns the parks the entries stand under.
func (r Reading) Parks() Parks {
	return NewParks(r.Tasks)
}
