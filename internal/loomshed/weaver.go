// weaver.go holds the lazy Weaver producer, which reads the run state and resolves its batchifier inside Call.

package loomshed

import (
	"context"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// weaverProducer is the lazy Weaver producer.
// On every Call it reads the run state and resolves the batchifier weaver.yaml names.
// It then delegates to shedadapters.WeaverProducer.
type weaverProducer struct {
	name  string
	dirs  configengine.Dirs
	run   shedadapters.WeaverRunner
	deps  weaverengine.RunDeps
	state weaverengine.StateDeps
}

var _ shedengine.ShedProducer = (*weaverProducer)(nil)

// NewWeaverProducer returns a producer identified as name.
// On every Call it reads the run state over state, and a state file that cannot be read stops the run.
// It also resolves from dirs the batchifier of the profile deps.Config names.
// It then drives run with a copy of deps that carries the resolved batchifier; the caller leaves deps.Batcher nil.
// Weaver commits its run record itself, so the producer takes no commit seam.
// The result is typed as shedengine.ShedProducer.
// A registry in another package can call this constructor while the concrete type stays unexported.
func NewWeaverProducer(name string, dirs configengine.Dirs, run shedadapters.WeaverRunner, deps weaverengine.RunDeps, state weaverengine.StateDeps) shedengine.ShedProducer {
	return &weaverProducer{name: name, dirs: dirs, run: run, deps: deps, state: state}
}

// Call implements shedengine.ShedProducer.
// An unreadable state file and a batcher.yaml fault each map to Stuck with their way forward, spawning nothing,
// so the run blocks for a human instead of failing.
func (w *weaverProducer) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, w.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	if _, err := weaverengine.RunState(w.state); err != nil {
		if cerr := cancelErr(ctx, w.name); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		return shedengine.Stuck, shedengine.OutputPointer{Reason: err.Error()}, nil
	}

	resolved, stuckReason, err := resolveBatchifier(ctx, w.name, w.dirs, w.deps.Config.BatchProfile, weaverengine.BatchProfileKeyName())
	if err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if stuckReason != "" {
		return shedengine.Stuck, shedengine.OutputPointer{Reason: stuckReason}, nil
	}

	deps := w.deps
	deps.Batcher = resolved
	return shedadapters.NewWeaverProducer(w.name, w.run, deps).Call(ctx)
}

// batchifierReasonPrefix opens the Stuck reason of a batchifier that did not resolve; the error text follows.
const batchifierReasonPrefix = "batchifier did not resolve: "

// batchifierWayForward closes the Stuck reason with the next step for the operator.
// The fault sits in the configured profile choice or in batcher.yaml, so the step names both.
func batchifierWayForward(chooser string) string {
	return "; way forward: fix " + chooser + " or the batcher.yaml profile it names, then re-step"
}

// resolveBatchifier resolves batcher.Named(dirs, profile, chooser) for the row named name.
// chooser is the full name of the config key that named profile.
// A batcher.Named error maps to a non-empty stuckReason, never to a returned error, so the run blocks for a human.
// Stuck with an empty OnStuck persists the run as blocked and returns RunBlocked;
// a human resumes the run after fixing the config.
// Returning the error would instead persist the run as failed and abort it.
// The only returned error is a cancellation, which replaces the verdict.
func resolveBatchifier(ctx context.Context, name string, dirs configengine.Dirs, profile, chooser string) (batcher.Batcher, string, error) {
	resolved, err := batcher.Named(dirs, profile, chooser)
	if err == nil {
		return resolved, "", nil
	}
	if cerr := cancelErr(ctx, name); cerr != nil {
		return nil, "", cerr
	}
	// The fault is surfaced rather than discarded.
	// The Weaver row carries no OnStuck, so its Stuck halts the run for a human.
	// The fault reaches the row only when the config changed after an earlier check passed,
	// and an operator would not guess that without being told.
	// The cause is returned as the row's reason, which reaches the persisted error and activity.wait, and also logged.
	logger.Warn("loomshed: batchifier did not resolve", "producer", name, "anchorPath", dirs.Anchor, "profile", profile, "cause", err)
	return nil, batchifierReasonPrefix + err.Error() + batchifierWayForward(chooser), nil
}
