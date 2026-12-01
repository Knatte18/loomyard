// codetipread.go holds the rules of reading a run's code tip from origin:
// when a kept reading still answers, and what a transition's tip, the origin branch's tip and ancestry say of it.

package fabriccore

import (
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// CodeTipReadKept reports whether the code-tip reading kept for keptRecordsTip and keptOriginTip still answers.
// A reading is a function of the commits those two tips name, so it holds while both are unchanged.
// An empty originTip means origin's code branch has no remote-tracking ref, and counts as a tip like any other.
func CodeTipReadKept(keptRecordsTip, keptOriginTip, recordsTip, originTip string) bool {
	return keptRecordsTip == recordsTip && keptOriginTip == originTip
}

// CodeTipFromTransition builds the reading of the code tip that a run's last transition names.
// tip is the code tip the transition's commit message records, and committed is that commit's time.
// originTip is the tip of origin's code branch, empty when origin has no such branch.
// A transition that records no tip reads the zero reading, and neither callback is called.
// Otherwise machineOf supplies the machine of the transition's status record, and its error is returned unchanged.
// The tip is missing when originTip is empty.
// Otherwise it is missing when originHolds, which reports whether originTip is or descends from tip, answers false.
// originHolds is not called for an empty originTip, and its error is returned unchanged.
func CodeTipFromTransition(
	tip string,
	committed time.Time,
	originTip string,
	machineOf func() (string, error),
	originHolds func() (bool, error),
) (fabriclayout.CodeTipReading, error) {
	if tip == "" {
		return fabriclayout.CodeTipReading{}, nil
	}
	machine, err := machineOf()
	if err != nil {
		return fabriclayout.CodeTipReading{}, err
	}
	reading := fabriclayout.CodeTipReading{Tip: tip, At: committed, Machine: machine}
	if originTip == "" {
		reading.Missing = true
		return reading, nil
	}
	held, err := originHolds()
	if err != nil {
		return fabriclayout.CodeTipReading{}, err
	}
	reading.Missing = !held
	return reading, nil
}
