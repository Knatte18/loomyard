// waitrules.go holds the decision on what a gone loop's log and the boot ids say about its exit.

package shedverbs

import "strings"

// exitFacts is what is known of how a gone loop ended.
type exitFacts struct {
	// marks are the lines lym wrote about the loop's processes in its log.
	marks []string
	// reconciledPrefix opens the marks about the steps the loop reconciled at its start.
	reconciledPrefix string
	// started is whether the log holds the loop's starting mark.
	started bool
	// bootRead is whether the three boot fields have been read.
	bootRead bool
	// recordedBootID is the id of the boot the loop started in, empty when unknown.
	recordedBootID string
	// currentBootID is the machine's boot id now, meaningful when bootKnown.
	currentBootID string
	bootKnown     bool
}

// exitEvidenceKind is what a gone loop's exit can be said to be.
type exitEvidenceKind int

// The kinds of evidence of a loop's exit.
const (
	// exitRecorded means a process marked the loop's exit.
	exitRecorded exitEvidenceKind = iota
	// exitNoStartMark means nothing is recorded and the log holds no starting mark of the loop.
	exitNoStartMark
	// exitReadBootID asks for the boot fields to be read, and the facts judged again.
	exitReadBootID
	// exitBootedSince means no exit mark,
	// and the machine has booted since the loop started.
	exitBootedSince
	// exitNotBootedSince means no exit mark,
	// and the machine has not booted since the loop started.
	exitNotBootedSince
	// exitBootUnknown means no exit mark,
	// and either boot id is unknown.
	exitBootUnknown
)

// decideExitEvidence judges how a gone loop ended.
// It also returns the reconciliation marks set apart from the rest, since such a mark records no exit.
func decideExitEvidence(facts exitFacts) (exitEvidenceKind, []string) {
	var reconciled []string
	recorded := false
	for _, mark := range facts.marks {
		if strings.HasPrefix(mark, facts.reconciledPrefix) {
			reconciled = append(reconciled, mark)
		} else {
			recorded = true
		}
	}
	switch {
	case recorded:
		return exitRecorded, reconciled
	case !facts.started:
		return exitNoStartMark, reconciled
	case !facts.bootRead:
		return exitReadBootID, reconciled
	case !facts.bootKnown || facts.recordedBootID == "":
		return exitBootUnknown, reconciled
	case facts.currentBootID != facts.recordedBootID:
		return exitBootedSince, reconciled
	}
	return exitNotBootedSince, reconciled
}
