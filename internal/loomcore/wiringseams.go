// wiringseams.go decides from a recipe's rows whether a finished run makes its board entry a Sketch.

package loomcore

// FinishesAsSketch reports whether a finished run makes its board entry a Sketch,
// a note that leaves the run lock and waits for triage.
// A recipe with neither a Finalize row nor a Raddle-File row lands nothing, so its entry becomes one.
// With a Finalize row, the landing marks the entry done,
// and a Raddle-File row ends the entry done itself.
func FinishesAsSketch(hasFinalize, hasRaddleFile bool) bool {
	return !hasFinalize && !hasRaddleFile
}
