// wiringseams.go classifies the read of a run's status file,
// and decides from a recipe's rows whether a finished run makes its board entry a Sketch.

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
// A run directory not yet created counts as an absent status file too, though the read then fails.
func ClassifyStatusRead(failed, missing, found bool) StatusRead {
	switch {
	case failed && !missing:
		return StatusReadFailed
	case failed || !found:
		return StatusReadAbsent
	}
	return StatusReadPresent
}

// FinishesAsSketch reports whether a finished run makes its board entry a Sketch,
// a note that leaves the run lock and waits for triage.
// A recipe with neither a Finalize row nor a Raddle-File row lands nothing, so its entry becomes one.
// With a Finalize row, the landing marks the entry done,
// and a Raddle-File row ends the entry done itself.
func FinishesAsSketch(hasFinalize, hasRaddleFile bool) bool {
	return !hasFinalize && !hasRaddleFile
}
