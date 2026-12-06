// heldrecords.go decides which records commit a run's new landing holds back from origin.

package loomcore

// HeldRecordsFacts are the facts the choice of a landing's held records commit reads.
type HeldRecordsFacts struct {
	// Records is the run's current records commit.
	Records string
	// Earlier is the records commit of the run's standing landing, empty when the run has none.
	Earlier string
	// EarlierIsAncestorOfRecords reports whether Records descends from Earlier.
	EarlierIsAncestorOfRecords bool
	// UpstreamTracked reports whether the records branch has an upstream.
	UpstreamTracked bool
	// EarlierOnOrigin reports whether the upstream holds Earlier; it is read only when UpstreamTracked.
	EarlierOnOrigin bool
}

// OldestHeldRecords returns the records commit a new landing of a run holds back.
// A standing landing's commit stays held when origin lacks it and the current records commit descends from it.
// A push stopping short of the current commit alone would send it otherwise.
// Otherwise the current records commit is held.
func OldestHeldRecords(facts HeldRecordsFacts) string {
	if facts.Earlier == "" || !facts.EarlierIsAncestorOfRecords {
		return facts.Records
	}
	if facts.UpstreamTracked && facts.EarlierOnOrigin {
		return facts.Records
	}
	return facts.Earlier
}
