// export_test.go exposes to the external test package a dobby's pass harness over a run halted on an operator's step.

package dobbyengine

import (
	"context"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// OperatorHalt drives a dobby's ticks over the run "task", whose child is blocked on a step only the operator can take.
type OperatorHalt struct {
	h       *passHarness
	notices *noticeFake
	posts   *knockOffFake
	nudges  int
}

// NewOperatorHalt returns the harness with the child blocked at haltKey on stepError, and the nudge and piecer wired.
// Each line the dobby has for its orch goes to orch, and each halt it has held goes to hold.
func NewOperatorHalt(t *testing.T, haltKey, stepError string, orch func(ctx context.Context, slug, line string) error,
	hold func(ctx context.Context, slug, haltKey, errorText string) error) *OperatorHalt {
	t.Helper()
	h, notices, posts := newKnockOffHarness(t)
	wirePiecer(t, h)
	halt := &OperatorHalt{h: h, notices: notices, posts: posts}
	haltAt(h, notices, haltKey, "operator")
	notices.child.Halt.Class, notices.child.Halt.HaltsAtRow = "operator-step", 1
	notices.child.Error = stepError
	h.d.deps.KnockOff.Orch = orch
	h.d.deps.KnockOff.HoldOperatorStep = hold
	h.d.deps.KnockOff.Nudge = func(context.Context, string, string, string) (int64, error) {
		halt.nudges++
		return 1, nil
	}
	return halt
}

// Cover puts the run under a pause-record hold, as the dobby's ticks then read it.
func (o *OperatorHalt) Cover() {
	o.notices.pause = pauserecord.Coverage{Covered: true}
	o.h.fake.runs[0].Covered, o.h.fake.runs[0].PauseHold = true, true
}

// Probe moves the dobby's clock by d and runs one probe tick.
func (o *OperatorHalt) Probe(d time.Duration) { o.h.probeAfter(d) }

// SlackPosts returns the lines the dobby left for Slack.
func (o *OperatorHalt) SlackPosts() []string { return o.posts.slack }

// Nudges returns how many nudges the dobby sent.
func (o *OperatorHalt) Nudges() int { return o.nudges }

// Piecers returns how many piecers the dobby has in flight.
func (o *OperatorHalt) Piecers() int { return len(piecers(o.h)) }
