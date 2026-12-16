// formatstep.go runs the format step where a row ends, once no agent of the row will edit the files again:
// after a row's own producer reports Done, or after a fix row hands on a finished fix.

package loomshed

import (
	"context"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// formatAfter is a row's producer whose ended verdict is followed by the format step.
type formatAfter struct {
	inner     shedengine.ShedProducer
	siteLabel string
	mergeBase func() (string, error)
	format    func(ctx context.Context, base string) ([]string, error)
	notify    func(line string) error
	// ended reports whether a verdict ends the row with its gates passed and its agents gone.
	ended func(outcome shedengine.Outcome, pointer shedengine.OutputPointer) bool
	// told is the last notes line posted, so a row reached again posts only notes that changed.
	told string
}

var _ shedengine.ShedProducer = (*formatAfter)(nil)

// WithFormatStepOnDone returns producer with format run over the branch's changes since the merge base once it is Done.
// A row is Done once its gates passed, so a failed gate leaves the files as the row's agent wrote them,
// and the rows after it read the formatted tree.
// mergeBase reads that base, and an empty base formats nothing.
// format returns one note per thing it left undone, which notify posts; a nil notify posts nothing.
// No failure of the step changes the verdict: each is logged.
// siteLabel names the row in the log and the notes.
func WithFormatStepOnDone(producer shedengine.ShedProducer, siteLabel string, mergeBase func() (string, error), format func(ctx context.Context, base string) ([]string, error), notify func(line string) error) shedengine.ShedProducer {
	ended := func(outcome shedengine.Outcome, _ shedengine.OutputPointer) bool { return outcome == shedengine.Done }
	return &formatAfter{inner: producer, siteLabel: siteLabel, mergeBase: mergeBase, format: format, notify: notify, ended: ended}
}

// WithFormatStepOnFix returns a fix row's producer with format run once the row hands on a finished fix.
// Such a row never reports Done: it hands a finished fix on for judgement as a budget-exempt Stuck.
// A fix whose gates failed is a counted Stuck, which formats nothing.
// The other parameters and the step's failures are those of a row formatted once it is Done.
func WithFormatStepOnFix(producer shedengine.ShedProducer, siteLabel string, mergeBase func() (string, error), format func(ctx context.Context, base string) ([]string, error), notify func(line string) error) shedengine.ShedProducer {
	ended := func(outcome shedengine.Outcome, pointer shedengine.OutputPointer) bool {
		return outcome == shedengine.Stuck && pointer.BudgetExempt
	}
	return &formatAfter{inner: producer, siteLabel: siteLabel, mergeBase: mergeBase, format: format, notify: notify, ended: ended}
}

// Call implements shedengine.ShedProducer.
func (p *formatAfter) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	outcome, pointer, err := p.inner.Call(ctx)
	if err == nil && p.ended(outcome, pointer) {
		p.run(ctx)
	}
	return outcome, pointer, err
}

// run formats the branch's changes since the merge base and posts the step's notes.
// Every failure is logged and ends the step alone.
func (p *formatAfter) run(ctx context.Context) {
	base, err := p.mergeBase()
	if err != nil {
		logger.Warn("loomshed: could not read the merge base, so the row ends unformatted", "site", p.siteLabel, "error", err)
		return
	}
	if base == "" {
		return
	}
	notes, err := p.format(ctx, base)
	if err != nil {
		logger.Warn("loomshed: the format step failed; the row goes on without it", "site", p.siteLabel, "error", err)
	}
	p.tell(notes)
}

// tell posts notes as one line, unless there are none, no poster, or the line was the last one posted.
func (p *formatAfter) tell(notes []string) {
	if len(notes) == 0 || p.notify == nil {
		return
	}
	// A note can quote a program's multi-line output, and the post takes one line.
	line := p.siteLabel + ": the format step left work undone: " + strings.Join(strings.Fields(strings.Join(notes, "; ")), " ")
	if line == p.told {
		return
	}
	if err := p.notify(line); err != nil {
		logger.Warn("loomshed: the format step's notes were not posted", "site", p.siteLabel, "error", err)
		return
	}
	p.told = line
}
