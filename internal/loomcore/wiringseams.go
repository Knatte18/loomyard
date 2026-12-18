// wiringseams.go decides what the run wiring makes of its status reads and of a recipe's rows.

package loomcore

// StatusRead is how the read of a run's status file came out.
type StatusRead int

const (
	// StatusReadPresent means the status file was read.
	StatusReadPresent StatusRead = iota
	// StatusReadAbsent means there is no status file, whether its run directory is missing or only the file is.
	StatusReadAbsent
	// StatusReadFailed means the read failed for a reason other than absence.
	StatusReadFailed
)

// ClassifyStatusRead returns how a status read came out.
// failed reports a read error and missing that the error says a file or directory does not exist.
// A run directory not yet created fails the lock open with a missing error, which is an absent status file too.
func ClassifyStatusRead(failed, missing, found bool) StatusRead {
	switch {
	case failed && !missing:
		return StatusReadFailed
	case failed || !found:
		return StatusReadAbsent
	}
	return StatusReadPresent
}

// FinishesAsSketch reports whether a finished run makes its board entry a Sketch.
// A recipe with a Finalize row does not, since its landing marks the entry done.
// Neither does one with a Raddle-File row, which ends the entry done itself.
// A recipe with neither lands nothing, so its entry becomes a Sketch.
// A Sketch is a note that leaves the run lock and waits for triage.
func FinishesAsSketch(hasFinalize, hasRaddleFile bool) bool {
	return !hasFinalize && !hasRaddleFile
}
