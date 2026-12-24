// stub.go implements stubProducer, a placeholder ShedProducer.

package loomshed

import (
	"context"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// stubProducer is a placeholder ShedProducer.
// It makes a producer list's sequencing, resume, crash recovery, and pause behaviour real from the start.
// It is kept as generic Shed machinery, not tied to any one product.
type stubProducer struct {
	name string
}

var _ shedengine.ShedProducer = (*stubProducer)(nil)

// NewStub returns a stub producer identified as name.
func NewStub(name string) shedengine.ShedProducer {
	return &stubProducer{name: name}
}

// Call implements shedengine.ShedProducer.
// Unless an operator already stopped the run, it reports Done with an empty OutputPointer and a nil error.
func (p *stubProducer) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	return shedengine.Done, shedengine.OutputPointer{}, nil
}
