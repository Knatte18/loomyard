// storedrecord.go decides whether the first start of a run may go on without a stored decision record.

package loomcore

import "fmt"

// storedRecordWayForward ends each refusal the operator clears by fixing the cause the refusal names.
const storedRecordWayForward = "way forward: fix the cause it names, then run the verb again"

// StoredRecordFacts is what the start gate of a run learned about its status file, its recipe and its board entry.
// A field the gate did not need to read stays at its zero value; ReadsBoard says whether the board read is needed.
type StoredRecordFacts struct {
	// StatusExists is true when the run's status file is on disk, so the run is not on its first start.
	StatusExists bool
	// StatusProbeErr is the failure of the status file probe when it failed for a reason other than absence.
	StatusProbeErr error
	// NeedsRecord is true when the run's recipe builds only from a stored decision record.
	NeedsRecord bool
	// NeedsRecordErr is the failure of telling whether the recipe needs the record, such as an unknown recipe.
	NeedsRecordErr error
	// BoardOpenErr is the failure of opening the hub's board.
	BoardOpenErr error
	// RecordReadErr is the failure of reading the entry's stored decision record.
	RecordReadErr error
	// RecordFound is true when the board entry holds a stored decision record.
	RecordFound bool
	// NoRecordRefusal is the rendered refusal for an entry that holds no record, with its ways forward.
	NoRecordRefusal error
}

// ReadsBoard reports whether the gate needs the board read to decide:
// a run on its first start whose recipe needs a stored record.
func (f StoredRecordFacts) ReadsBoard() bool {
	return f.StatusProbeErr == nil && !f.StatusExists && f.NeedsRecordErr == nil && f.NeedsRecord
}

// StoredRecordStartRefusal returns the refusal of the first start of a run, or nil when the start may go on.
// A run with a status file passes, since its Record-Seed row guards an entry that lost its record later.
// A recipe that writes a record of its own passes too.
// Otherwise the entry must hold a stored record: a board that cannot be read refuses with the cause and a way forward,
// and an entry with no record refuses with f.NoRecordRefusal.
func StoredRecordStartRefusal(f StoredRecordFacts) error {
	switch {
	case f.StatusProbeErr != nil:
		return fmt.Errorf("loom: probe the run's status file: %w; %s", f.StatusProbeErr, storedRecordWayForward)
	case f.StatusExists:
		return nil
	case f.NeedsRecordErr != nil:
		return f.NeedsRecordErr
	case !f.NeedsRecord:
		return nil
	case f.BoardOpenErr != nil:
		return fmt.Errorf("loom: open the board to read the entry's stored decision record: %w; %s", f.BoardOpenErr, storedRecordWayForward)
	case f.RecordReadErr != nil:
		return fmt.Errorf("loom: read the entry's stored decision record: %w; %s", f.RecordReadErr, storedRecordWayForward)
	case f.RecordFound:
		return nil
	}
	return f.NoRecordRefusal
}
