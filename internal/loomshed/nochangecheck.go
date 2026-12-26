// nochangecheck.go implements the No-Change-Check producer:
// a Go row that halts a run whose task branch changes a repository path, with no agent.

package loomshed

import (
	"context"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// noChangeCheck is the No-Change-Check producer.
type noChangeCheck struct {
	name string
	// changedPaths returns the repository paths the task branch changes against its branch point.
	changedPaths func() ([]string, error)
}

var _ shedengine.ShedProducer = (*noChangeCheck)(nil)

// NewNoChangeCheck returns the producer of the No-Change-Check row, identified as name.
// changedPaths returns the repository paths the task branch changes against its branch point.
func NewNoChangeCheck(name string, changedPaths func() ([]string, error)) shedengine.ShedProducer {
	return &noChangeCheck{name: name, changedPaths: changedPaths}
}

// Call implements shedengine.ShedProducer.
// Done means the task branch changes no repository path.
// A branch that changes one halts the run Stuck, naming every changed path.
func (p *noChangeCheck) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	changed, err := p.changedPaths()
	if cancelled := cancelErr(ctx, p.name); cancelled != nil {
		return "", shedengine.OutputPointer{}, cancelled
	}
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the task branch's changes: %w; way forward: the fault is transient, re-step the %s row", p.name, err, p.name)
	}
	if len(changed) > 0 {
		return shedengine.Stuck, shedengine.OutputPointer{Halt: true, Reason: fmt.Sprintf("the task branch changes %s, and this run may change no file of the repository; "+
			"way forward: commit the removal of those changes on the task branch, then run \"lym loom resume\"", strings.Join(changed, ", "))}, nil
	}
	return shedengine.Done, shedengine.OutputPointer{}, nil
}
