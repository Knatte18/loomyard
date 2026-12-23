// farmfault.go renders and finds the line a call closes with when the farm's own state kept its runs from a verdict.

package gateslot

import "fmt"

// farmFaultPrefix opens the line FarmFaultLine renders.
const farmFaultPrefix = "lym gate test: farm fault: "

// FarmFaultLine renders the line closing a gate call that got no verdict because of the farm's own state.
// The farm then failed a run and its one rerun without judging the code, or no farm took the run.
// The call prints it only when no failed run of it judged the code.
// runs names each such run, and holds no semicolon.
// A site therefore reads the line as a call that judged no code.
func FarmFaultLine(runs string) string {
	return fmt.Sprintf("%s%s; the farm gave no verdict for the farm's own state, and no failed run judged the code; "+
		"way forward: wait until `lym gate status` shows that the farm takes runs, then re-run the same command", farmFaultPrefix, runs)
}

// FindFarmFault returns the runs the first farm fault line in log names, and false when log holds none.
func FindFarmFault(log string) (runs string, ok bool) {
	return findClosingRuns(log, farmFaultPrefix)
}
