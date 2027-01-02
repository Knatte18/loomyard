// lostchecks.go implements the Lost-Checks producer:
// a Go row that halts a run whose change removes a test or adds a skip that no commit trailer names, with no agent.

package loomshed

import (
	"context"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/lostchecks"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// maxNamedLostChecks is the most lost checks a halt reason spells out.
const maxNamedLostChecks = 20

// lostChecks is the Lost-Checks producer.
type lostChecks struct {
	name string
	// read returns what the task's committed change takes away from the tests.
	read func() (lostchecks.Report, error)
	// trailerKey is the key of the commit trailer that names a loosened check.
	trailerKey string
}

var _ shedengine.ShedProducer = (*lostChecks)(nil)

// NewLostChecks returns the producer of the Lost-Checks row, identified as name.
// read returns what the task's committed change takes away from the tests.
// trailerKey is the key of the commit trailer that names a loosened check.
func NewLostChecks(name string, read func() (lostchecks.Report, error), trailerKey string) shedengine.ShedProducer {
	return &lostChecks{name: name, read: read, trailerKey: trailerKey}
}

// Call implements shedengine.ShedProducer.
// Done means a commit trailer names each test the change removes and each skip it adds.
// Any other change halts the run Stuck, naming the tests and skips no trailer names.
func (p *lostChecks) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	report, err := p.read()
	if cancelled := cancelErr(ctx, p.name); cancelled != nil {
		return "", shedengine.OutputPointer{}, cancelled
	}
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the checks the change takes away: %w; way forward: the fault is transient, re-step the %s row", p.name, err, p.name)
	}
	if reason := LostChecksReason(report, p.trailerKey); reason != "" {
		return shedengine.Stuck, shedengine.OutputPointer{Halt: true, Reason: reason + ", then run \"lym loom resume\""}, nil
	}
	return shedengine.Done, shedengine.OutputPointer{}, nil
}

// LostChecksReason names the removed tests and the new skips of report that no trailer names, and the ways forward.
// It is empty when a trailer names each of them.
// trailerKey is the key of the commit trailer that names a loosened check.
func LostChecksReason(report lostchecks.Report, trailerKey string) string {
	tests, skips := report.Unnamed()
	var lost []string
	for _, test := range tests {
		lost = append(lost, fmt.Sprintf("%q in %s is removed", test.Test, test.Path))
	}
	for _, skip := range skips {
		lost = append(lost, fmt.Sprintf("%q in %s is skipped by `%s`", skip.Test, skip.Path, skip.Skip))
	}
	if len(lost) == 0 {
		return ""
	}
	if more := len(lost) - maxNamedLostChecks; more > 0 {
		lost = append(lost[:maxNamedLostChecks], fmt.Sprintf("and %d more, which \"lym loom lost-checks\" lists", more))
	}
	return fmt.Sprintf("the change takes away checks that no %s trailer names: %s; "+
		"way forward: for each, commit a \"%s: <test> — <what was loosened> — <measured cause>\" trailer, with no change if need be, "+
		"where a file's path in place of the test names every test of that file, or commit the test back or the skip's removal",
		trailerKey, strings.Join(lost, "; "), trailerKey)
}
