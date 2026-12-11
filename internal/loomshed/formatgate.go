// formatgate.go runs the format step where a row ends:
// before a verify gate at each arrival, and after a build row's own producer reports Done.

package loomshed

import (
	"context"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// formatArrival is the format step of one site, run each time the site is reached.
type formatArrival struct {
	siteLabel string
	mergeBase func() (string, error)
	format    func(base string) ([]string, error)
	notify    func(line string) error
	// told is the last notes line posted, so a site reached again posts only notes that changed.
	told string
}

// run formats the branch's changes since the merge base and posts the step's notes; an empty base formats nothing.
// Only a failed merge base read is returned: a failed step or post is logged.
func (a *formatArrival) run() error {
	base, err := a.mergeBase()
	if err != nil {
		return err
	}
	if base == "" {
		return nil
	}
	notes, err := a.format(base)
	if err != nil {
		logger.Warn("loomshed: the format step failed; the row goes on without it", "site", a.siteLabel, "error", err)
	}
	a.tell(notes)
	return nil
}

// tell posts notes as one line, unless there are none, no poster, or the line was the last one posted.
func (a *formatArrival) tell(notes []string) {
	if len(notes) == 0 || a.notify == nil {
		return
	}
	// A note can quote a program's multi-line output, and the post takes one line.
	line := a.siteLabel + ": the format step left files unformatted: " + strings.Join(strings.Fields(strings.Join(notes, "; ")), " ")
	if line == a.told {
		return
	}
	if err := a.notify(line); err != nil {
		logger.Warn("loomshed: the format step's notes were not posted", "site", a.siteLabel, "error", err)
		return
	}
	a.told = line
}

// WithFormatStep returns gate preceded, at each arrival, by format over the branch's changes since the merge base.
// So a row's own gate tests, and its writer hands off, the formatted tree.
// mergeBase reads that base; its error is the arrival's returned error, and an empty base formats nothing.
// format returns one note per language or file it left unformatted, which notify posts; a nil notify posts nothing.
// format's error is logged and never fails the arrival:
// the arrival goes on to gate, whose clean-tree check fails a tree the step left dirty.
// siteLabel names the gate in the log and the notes.
func WithFormatStep(gate shuttleengine.Gate, siteLabel string, mergeBase func() (string, error), format func(base string) ([]string, error), notify func(line string) error) shuttleengine.Gate {
	arrival := &formatArrival{siteLabel: siteLabel, mergeBase: mergeBase, format: format, notify: notify}
	return func() (shuttleengine.GateResult, error) {
		if err := arrival.run(); err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: read the merge base for the format step: %w", err)
		}
		return gate()
	}
}

// formatOnDone is a row's producer whose Done verdict is preceded by the format step.
type formatOnDone struct {
	inner   shedengine.ShedProducer
	arrival *formatArrival
}

var _ shedengine.ShedProducer = formatOnDone{}

// WithFormatStepOnDone returns producer with format run over the branch's changes since the merge base once it is Done.
// So the rows after it read the formatted tree.
// format returns one note per language or file it left unformatted, which notify posts; a nil notify posts nothing.
// No failure of the step changes the verdict: each is logged.
// siteLabel names the row in the log and the notes.
func WithFormatStepOnDone(producer shedengine.ShedProducer, siteLabel string, mergeBase func() (string, error), format func(base string) ([]string, error), notify func(line string) error) shedengine.ShedProducer {
	return formatOnDone{inner: producer, arrival: &formatArrival{siteLabel: siteLabel, mergeBase: mergeBase, format: format, notify: notify}}
}

// Call implements shedengine.ShedProducer.
func (p formatOnDone) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	outcome, pointer, err := p.inner.Call(ctx)
	if err != nil || outcome != shedengine.Done {
		return outcome, pointer, err
	}
	if formatErr := p.arrival.run(); formatErr != nil {
		logger.Warn("loomshed: could not read the merge base, so the row ends unformatted", "site", p.arrival.siteLabel, "error", formatErr)
	}
	return outcome, pointer, nil
}
