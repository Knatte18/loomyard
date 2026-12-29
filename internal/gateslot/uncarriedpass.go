// uncarriedpass.go renders and finds the line on which a gate call says that a passing run stands for no later one.

package gateslot

import (
	"fmt"
	"strings"
)

const (
	// uncarriedPassPrefix opens the line about a pass that is not carried.
	uncarriedPassPrefix = "gate test: "
	// uncarriedPassClause follows the cause in that line and opens its way forward.
	uncarriedPassClause = ", so its pass is not carried; way forward: "
)

// UncarriedPassLine renders the line of a passing run whose pass stands for no later run.
// cause opens with the run's label and says what the pass left unproven, and wayForward is the step that proves it.
// Neither holds a line break.
func UncarriedPassLine(cause, wayForward string) string {
	return fmt.Sprintf("%s%s%s%s", uncarriedPassPrefix, cause, uncarriedPassClause, wayForward)
}

// NamesUncarriedPass reports whether a line of log says that a run's pass is not carried.
func NamesUncarriedPass(log string) bool {
	for line := range strings.SplitSeq(log, "\n") {
		if strings.HasPrefix(line, uncarriedPassPrefix) && strings.Contains(line, uncarriedPassClause) {
			return true
		}
	}
	return false
}
