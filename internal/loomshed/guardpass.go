// guardpass.go runs a build row's guard pass once the row's own producer reports Done.

package loomshed

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// guardPassOnDone is a row's producer whose Done verdict is followed by the guard pass.
type guardPassOnDone struct {
	inner     shedengine.ShedProducer
	siteLabel string
	pass      shuttleengine.Gate
	left      func() bool
	notify    func(line string) error
}

var _ shedengine.ShedProducer = guardPassOnDone{}

// WithGuardPassOnDone returns producer with pass run once it reports Done,
// so the rows after it read the tree the guard pass's fixer left.
// pass runs the guard tests, hands a failure to a cold fixer and judges the fixer's tree.
// It returns once no fixer is left to run.
// left reports whether the guard tests still failed on their last run; notify then posts one line naming siteLabel.
// A nil notify posts nothing, and a failed post is logged.
// The verdict stays Done whatever the pass leaves, since the gate of the landing row runs the same tests.
// An error of pass is the call's error, so the row's next call runs the pass again.
func WithGuardPassOnDone(producer shedengine.ShedProducer, siteLabel string, pass shuttleengine.Gate, left func() bool, notify func(line string) error) shedengine.ShedProducer {
	return guardPassOnDone{inner: producer, siteLabel: siteLabel, pass: pass, left: left, notify: notify}
}

// Call implements shedengine.ShedProducer.
func (p guardPassOnDone) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	outcome, pointer, err := p.inner.Call(ctx)
	if err != nil || outcome != shedengine.Done {
		return outcome, pointer, err
	}
	if _, err := p.pass(); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: guard pass: %w", p.siteLabel, err)
	}
	if p.left() && p.notify != nil {
		line := p.siteLabel + ": the guard tests still fail after the guard pass's cold fixer; the row goes on, and Finalize's gate runs them again"
		if err := p.notify(line); err != nil {
			logger.Warn("loomshed: the guard pass's notice was not posted", "site", p.siteLabel, "error", err)
		}
	}
	return outcome, pointer, nil
}
