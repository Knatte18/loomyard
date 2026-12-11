// frictionreflect.go implements frictionReflect, loom's terminal producer:
// a stub that reflects nothing, spawns no agent and reports Done.

package loomshed

import (
	"context"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// frictionReflect is loom's terminal row, placed last so the engine persists state once the row reports done.
// It does no work: the row stays in the recipes because row names are durable on-disk identities,
// so a status that names it, or names Finalize with it next, resumes to the run's end through it.
type frictionReflect struct {
	name string
}

var _ shedengine.ShedProducer = (*frictionReflect)(nil)

// NewFrictionReflect returns the stub producer identified as name.
// The return type is an interface,
// so callers outside the package can use the constructor while the implementation stays unexported.
func NewFrictionReflect(name string) shedengine.ShedProducer {
	return &frictionReflect{name: name}
}

// Call runs the entry check and returns its error if it fails.
// Otherwise it reports Done at once.
func (p *frictionReflect) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	return shedengine.Done, shedengine.OutputPointer{}, nil
}
