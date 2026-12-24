// discussionwrite.go implements the DiscussionWrite commit decorator, a shedengine.ShedProducer that wraps another.

package loomshed

import (
	"context"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// discussionWrite is a producer that commits the output of inner and returns inner's verdict.
// It does not check the context itself: inner owns the whole cancellation obligation.
type discussionWrite struct {
	name   string
	inner  shedengine.ShedProducer
	commit func() error
}

var _ shedengine.ShedProducer = (*discussionWrite)(nil)

// NewDiscussionWrite returns a producer named name that delegates to inner.
// It invokes commit whenever inner returns a nil error with a non-empty output pointer.
func NewDiscussionWrite(name string, inner shedengine.ShedProducer, commit func() error) shedengine.ShedProducer {
	return &discussionWrite{name: name, inner: inner, commit: commit}
}

// Call implements shedengine.ShedProducer.
// It runs the wrapped producer once and commits its outputs.
// The commit fires for a non-empty output pointer, whether the verdict is Done or a gate-failed Stuck.
// Committing a gate-failed Stuck keeps the invalid artifact diagnosable for the human the run halted for.
// Without that commit it would sit uncommitted in a dirty working tree.
func (p *discussionWrite) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return runAndCommit(ctx, p.name, p.inner, p.commit)
}
