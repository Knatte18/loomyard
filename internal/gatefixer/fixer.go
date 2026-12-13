// fixer.go declares the spawn-and-wait seam a caller drives one cold fixer through.
// It also holds the production implementation of that seam over reed strands.

package gatefixer

import (
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Fixer is the seam a caller spawns, waits on and stops one cold fixer through.
// It lets a test drive the caller over a scripted fixer.
type Fixer interface {
	// SpawnOrAttach attaches to the live record store holds.
	// Without one, it spawns a strand under spec and records it in store.
	// It reports whether this call spawned the fixer.
	SpawnOrAttach(store Store, spec Spec) (*Record, bool, error)
	// Await blocks for about wait for rec's fixer to reach a terminal classification, bounding its run by timeout.
	// A run of failing polls may carry the wait past wait by a few poll ticks.
	// It ends when a poll succeeds or the failure is returned.
	Await(rec *Record, timeout, wait time.Duration) (*Result, error)
	// Stop ends rec's strand, and is a no-op for one that is already gone.
	Stop(rec *Record) error
}

// strandFixer is the production Fixer over reed strands.
type strandFixer struct {
	deps Deps
}

// NewStrandFixer returns the Fixer that spawns, waits on and stops real fixer strands through deps.
func NewStrandFixer(deps Deps) Fixer {
	return strandFixer{deps: deps}
}

func (f strandFixer) SpawnOrAttach(store Store, spec Spec) (*Record, bool, error) {
	return SpawnOrAttach(f.deps, store, spec)
}

func (f strandFixer) Await(rec *Record, timeout, wait time.Duration) (*Result, error) {
	return Await(f.deps, rec, timeout, wait)
}

func (f strandFixer) Stop(rec *Record) error {
	return shuttleengine.IgnoreStrandNotListed(f.deps.Stopper.StopStrand(rec.StrandGUID))
}
