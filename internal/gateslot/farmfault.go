// farmfault.go renders and finds the line a call closes with when the farm's own state kept its runs from a verdict.

package gateslot

import "fmt"

// farmFaultPrefix opens the closing line of a call that got no verdict because of the farm's own state.
const farmFaultPrefix = "lym gate test: farm fault: "

// FarmFaultLine renders the line closing a gate call that got no verdict because of the farm's own state:
// a run and its one rerun failed without judging the code, or no farm took the run.
// The line means the call judged no code, so it is only for a call none of whose failed runs judged the code.
// runs names each run left without a verdict, and holds no semicolon.
func FarmFaultLine(runs string) string {
	return fmt.Sprintf("%s%s; the farm gave no verdict for the farm's own state, and no failed run judged the code; "+
		"way forward: wait until `lym gate status` shows that the farm takes runs, then re-run the same command", farmFaultPrefix, runs)
}

// FindFarmFault returns the runs the first farm fault line in log names, and false when log holds none.
func FindFarmFault(log string) (runs string, ok bool) {
	return findClosingRuns(log, farmFaultPrefix)
}
